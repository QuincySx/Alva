// INPUT: Real private product SQLite and native fixtures, companion and fork owners, and SettingsService
// OUTPUT: New-session default tier propagation, Full confirmation, value CAS, companion isolation and workspace approval list/revoke regressions
// POS: [L7 Hub product tests] Changing the default never alters an existing session and never grants host access
package product

import (
	"context"
	"errors"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func storedPolicy(t *testing.T, s *HubService, id string) hub.PermissionPolicy {
	t.Helper()
	settings, err := s.Store.Settings(context.Background(), id)
	if err != nil {
		t.Fatal(err)
	}
	return settings.PermissionPolicy.Effective()
}

func TestDefaultPermissionStartsOnlyNewSessions(t *testing.T) {
	s, requests := fixture(t)
	ctx := context.Background()
	scope := SettingsScope{App: true}
	existing := settingsSession(t, s, "existing")
	view, err := s.Settings.Load(ctx, scope)
	if err != nil || view.DefaultPermission != hub.PermissionAsk {
		t.Fatal("application default must start at Ask", view.DefaultPermission, err)
	}
	if _, err = s.Settings.SaveDefaultPermission(ctx, scope, hub.PermissionAsk, hub.PermissionFull, false); !errors.Is(err, ErrFullPermissionConfirmation) {
		t.Fatal("Full default accepted without the scope confirmation", err)
	}
	if _, err = s.Settings.SaveDefaultPermission(ctx, SettingsScope{SessionID: existing.ID}, hub.PermissionAsk, hub.PermissionAuto, false); err == nil {
		t.Fatal("a session scope wrote the application default")
	}
	if view, err = s.Settings.SaveDefaultPermission(ctx, scope, hub.PermissionAsk, hub.PermissionAuto, false); err != nil || view.DefaultPermission != hub.PermissionAuto {
		t.Fatal("Auto default not committed", view.DefaultPermission, err)
	}
	// A form that still shows Ask must not overwrite the newer value.
	if _, err = s.Settings.SaveDefaultPermission(ctx, scope, hub.PermissionAsk, hub.PermissionFull, true); !errors.Is(err, ErrSettingsConflict) {
		t.Fatal("stale default draft overwrote a newer value", err)
	}
	auto := settingsSession(t, s, "auto")
	if storedPolicy(t, s, auto.ID) != hub.PermissionAuto || storedPolicy(t, s, existing.ID) != hub.PermissionAsk {
		t.Fatal("default reached an existing session or missed a new one")
	}
	if view, err = s.Settings.SaveDefaultPermission(ctx, scope, hub.PermissionAuto, hub.PermissionFull, true); err != nil || view.DefaultPermission != hub.PermissionFull {
		t.Fatal("confirmed Full default not committed", err)
	}
	// Saving an unrelated capability section keeps the default tier.
	saveAppMCP(t, s, scope, hub.MCPServer{ID: "files", Command: "/bin/echo"})
	if view, err = s.Settings.Load(ctx, scope); err != nil || view.DefaultPermission != hub.PermissionFull {
		t.Fatal("a capability save dropped the default tier", view.DefaultPermission, err)
	}
	full := settingsSession(t, s, "full")
	if storedPolicy(t, s, full.ID) != hub.PermissionFull || storedPolicy(t, s, auto.ID) != hub.PermissionAuto || storedPolicy(t, s, existing.ID) != hub.PermissionAsk {
		t.Fatal("only the new session may take the new default")
	}
	// The home draft's first Send creates its session through the same policy.
	workspace, err := s.prepareSessionWorkspace("")
	if err != nil {
		t.Fatal(err)
	}
	draft, err := s.Store.(hub.ComposerDraftStore).SaveComposerDraft(ctx, hub.ComposerDraft{Scope: hub.ComposerDraftScope{Kind: "home", ID: "default"}, Text: "first"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := s.Store.(hub.ComposerDraftAdmissionStore).CreateComposerSession(ctx, draft, "first send", workspace, s.DefaultTarget)
	if err != nil || storedPolicy(t, s, first.ID) != hub.PermissionFull {
		t.Fatal("first Send did not start from the default", err)
	}
	// A session's own choice still wins and the default stays put.
	if err = s.SetPermissionPolicy(ctx, full.ID, hub.PermissionAsk, false); err != nil || storedPolicy(t, s, full.ID) != hub.PermissionAsk {
		t.Fatal("session override failed", err)
	}
	if view, err = s.Settings.Load(ctx, scope); err != nil || view.DefaultPermission != hub.PermissionFull {
		t.Fatal("a session override changed the application default", err)
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("saving the default executed a model")
	}
}

func TestDefaultPermissionReachesForksAsNewSessions(t *testing.T) {
	stub := &stubEngine{caps: engine.Capabilities{Resume: true, Cancel: true}, started: make(chan string, 8), gate: make(chan struct{}, 8)}
	s, c := queueFixture(t, stub)
	ctx := context.Background()
	first := sendOnce(t, stub, s, c.ID, "first")
	if _, err := s.Settings.SaveDefaultPermission(ctx, SettingsScope{App: true}, hub.PermissionAsk, hub.PermissionAuto, false); err != nil {
		t.Fatal(err)
	}
	forked, err := s.Conversations.Fork(ctx, c.ID, first.TurnID)
	if err != nil {
		t.Fatal(err)
	}
	if storedPolicy(t, s, forked.Session.ID) != hub.PermissionAuto || storedPolicy(t, s, c.ID) != hub.PermissionAsk {
		t.Fatal("fork is a new session: it starts from the default and the source keeps its tier")
	}
}

func TestCompanionNeverTakesFullFromTheDefault(t *testing.T) {
	s, requests := companionServiceFixture(t)
	ctx := context.Background()
	if _, err := s.Settings.SaveDefaultPermission(ctx, SettingsScope{App: true}, hub.PermissionAsk, hub.PermissionFull, true); err != nil {
		t.Fatal(err)
	}
	p := saveCompanion(t, s, "helper")
	private, err := s.OpenCompanion(ctx, p.OwnerID, p.ID, true)
	if err != nil {
		t.Fatal(err)
	}
	if storedPolicy(t, s, private.SessionID) == hub.PermissionFull {
		t.Fatal("companion session inherited the Full default")
	}
	if _, err = s.SubmitCompanion(ctx, p.OwnerID, p.ID, "hello", true); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, private.SessionID)
	<-requests
	if storedPolicy(t, s, private.SessionID) != hub.PermissionAsk {
		t.Fatal("companion turn did not rewrite its own tier", storedPolicy(t, s, private.SessionID))
	}
	full := p
	full.PermissionPolicy = hub.PermissionFull
	if _, err = s.SaveCompanionProfile(ctx, full, p.Revision); err == nil {
		t.Fatal("companion accepted Full")
	}
}

func TestWorkspaceApprovalsListAcrossWorkspacesAndRevoke(t *testing.T) {
	s, _ := fixture(t)
	ctx := context.Background()
	first, second := settingsSession(t, s, "first"), settingsSession(t, s, "second")
	saveAppMCP(t, s, appScope(""), hub.MCPServer{ID: "files", Name: "文件", Command: "/bin/echo"})
	if _, err := s.Settings.SetEnabled(ctx, appScope(first.ID), hub.CapabilityMCP, "files", true); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Settings.Approve(ctx, second.ID, hub.CapabilityMCP, "files", true); err != nil {
		t.Fatal(err)
	}
	approvals, err := s.Settings.WorkspaceApprovals(ctx)
	if err != nil || len(approvals) != 2 {
		t.Fatal("approvals of both workspaces must be listed", approvals, err)
	}
	for _, approval := range approvals {
		if !approval.Current || approval.Name != "文件" || approval.Kind != hub.CapabilityMCP || approval.Item != "files" || approval.ApprovedAt == 0 {
			t.Fatalf("approval view lost its identity or validity: %+v", approval)
		}
	}
	if got := effectiveMCP(t, s, second.ID); len(got) != 1 || !got[0].Enabled {
		t.Fatal("fixture approval did not apply", got)
	}
	if err = s.Settings.RevokeWorkspaceApproval(ctx, second.Workspace, hub.CapabilityMCP, "files"); err != nil {
		t.Fatal(err)
	}
	if got := effectiveMCP(t, s, second.ID); len(got) != 1 || got[0].Enabled {
		t.Fatal("revoked approval still runs", got)
	}
	if got := effectiveMCP(t, s, first.ID); len(got) != 1 || !got[0].Enabled {
		t.Fatal("revoke reached another workspace", got)
	}
	// A configuration change leaves the record but marks it no longer valid.
	saveAppMCP(t, s, appScope(""), hub.MCPServer{ID: "files", Name: "文件", Command: "/bin/echo", Args: []string{"changed"}})
	if approvals, err = s.Settings.WorkspaceApprovals(ctx); err != nil || len(approvals) != 1 || approvals[0].Workspace != first.Workspace || approvals[0].Current {
		t.Fatal("changed configuration still reported as approved", approvals, err)
	}
	if err = s.Settings.RevokeWorkspaceApproval(ctx, "", hub.CapabilityMCP, "files"); err == nil {
		t.Fatal("revoke without a workspace accepted")
	}
}
