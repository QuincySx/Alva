// INPUT: Private product SQLite, v8 databases and application/workspace settings
// OUTPUT: v9 migration, revision CAS, new-session default tier, approval persistence and listing, override transitions and reopen regressions
// POS: [L7 SQLite adapter] Application intent and approvals survive restarts; approvals never ride in intent
package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestApplicationSettingsMigrationCASAndApprovalsPersist(t *testing.T) {
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := Open(ctx, directory)
	if err != nil {
		t.Fatal(err)
	}
	// Simulate a v8 database: the v9 tables are created on reopen.
	for _, statement := range []string{`DROP TABLE hub_workspace_approvals`, `DROP TABLE hub_app_settings`, `PRAGMA user_version=8`} {
		if _, err = store.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	store.Close()
	if store, err = Open(ctx, directory); err != nil {
		t.Fatal("v8 database did not migrate", err)
	}
	var version int
	if err = store.db.QueryRowContext(ctx, `PRAGMA user_version`).Scan(&version); err != nil || version != 11 {
		t.Fatal("schema not at v11", version, err)
	}
	value, err := store.AppSettings(ctx)
	if err != nil || value.Revision != 1 || !value.Capabilities.Empty() {
		t.Fatal("migration did not seed empty application settings", value, err)
	}
	next := hub.Capabilities{MCP: []hub.MCPServer{{ID: "a", Command: "/bin/echo", Enabled: true}}, SubagentsEnabled: true}
	saved, err := store.SaveAppSettings(ctx, value.Revision, next)
	if err != nil || saved.Revision != 2 {
		t.Fatal(err)
	}
	if _, err = store.SaveAppSettings(ctx, value.Revision, next); !errors.Is(err, hub.ErrAppSettingsConflict) {
		t.Fatal("stale revision accepted", err)
	}
	workspace := t.TempDir()
	approval := hub.WorkspaceApproval{Workspace: workspace, Kind: hub.CapabilityMCP, Item: "a", Fingerprint: saved.Capabilities.Items()[0].Fingerprint}
	if err = store.SaveWorkspaceApproval(ctx, approval); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveWorkspaceApproval(ctx, hub.WorkspaceApproval{Workspace: "relative", Kind: hub.CapabilityMCP, Item: "a", Fingerprint: approval.Fingerprint}); err == nil {
		t.Fatal("relative workspace approval accepted")
	}
	store.Close()
	if store, err = Open(ctx, directory); err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	reopened, err := store.AppSettings(ctx)
	approvals, approvalsErr := store.WorkspaceApprovals(ctx, workspace)
	if err != nil || approvalsErr != nil || reopened.Revision != 2 || !reopened.Capabilities.SubagentsEnabled || len(approvals) != 1 || approvals[0].Fingerprint != approval.Fingerprint {
		t.Fatal("application settings or approvals lost on reopen", err, approvalsErr)
	}
	if err = store.DeleteWorkspaceApproval(ctx, workspace, hub.CapabilityMCP, "a"); err != nil {
		t.Fatal(err)
	}
	if approvals, _ = store.WorkspaceApprovals(ctx, workspace); len(approvals) != 0 {
		t.Fatal("withdrawn approval kept")
	}
}

func TestSessionOverrideTransitions(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	session, err := store.CreateSession(ctx, "override", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReplaceSessionCapabilities(ctx, session.ID, hub.Capabilities{}); err == nil {
		t.Fatal("session edit accepted without an override")
	}
	initial := hub.Capabilities{MCP: []hub.MCPServer{{ID: "a", Command: "/bin/echo", Enabled: true, HostAccessApproved: true}}}
	if err = store.SetCapabilityOverride(ctx, session.ID, true, initial); err != nil {
		t.Fatal(err)
	}
	if err = store.SetCapabilityOverride(ctx, session.ID, true, initial); err == nil {
		t.Fatal("second override replaced the session's own settings")
	}
	if err = store.SetSessionCapabilityEnabled(ctx, session.ID, hub.CapabilityMCP, "a", false); err != nil {
		t.Fatal(err)
	}
	if err = store.SetSessionCapabilityEnabled(ctx, session.ID, hub.CapabilityMCP, "a", true); err != nil {
		t.Fatal(err)
	}
	value, err := store.Settings(ctx, session.ID)
	if err != nil || !value.CapabilityOverride || !value.MCP[0].Enabled || !value.MCP[0].HostAccessApproved {
		t.Fatal("explicit session enable did not approve", value.MCP, err)
	}
	if err = store.SetCapabilityOverride(ctx, session.ID, false, hub.Capabilities{}); err != nil {
		t.Fatal(err)
	}
	if value, err = store.Settings(ctx, session.ID); err != nil || value.OverridesCapabilities() {
		t.Fatal("returning to application settings kept the session copy", value.MCP, err)
	}
}

func TestDefaultPermissionCASKeepsCapabilitiesAndStartsOnlyNewSessions(t *testing.T) {
	ctx := context.Background()
	store, err := Open(ctx, filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	existing, err := store.CreateSession(ctx, "existing", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	value, err := store.AppSettings(ctx)
	if err != nil || value.DefaultPermission.Effective() != hub.PermissionAsk {
		t.Fatal("default tier must start at Ask", value.DefaultPermission, err)
	}
	if _, err = store.SaveDefaultPermission(ctx, value.Revision, "root"); err == nil {
		t.Fatal("unknown tier accepted")
	}
	saved, err := store.SaveDefaultPermission(ctx, value.Revision, hub.PermissionAuto)
	if err != nil || saved.Revision != value.Revision+1 || saved.DefaultPermission != hub.PermissionAuto {
		t.Fatal(err)
	}
	if _, err = store.SaveDefaultPermission(ctx, value.Revision, hub.PermissionFull); !errors.Is(err, hub.ErrAppSettingsConflict) {
		t.Fatal("stale revision accepted", err)
	}
	// A capability save keeps the tier; a tier save keeps the capabilities.
	if saved, err = store.SaveAppSettings(ctx, saved.Revision, hub.Capabilities{SubagentsEnabled: true}); err != nil || saved.DefaultPermission != hub.PermissionAuto {
		t.Fatal("capability save dropped the default tier", saved.DefaultPermission, err)
	}
	if saved, err = store.SaveDefaultPermission(ctx, saved.Revision, hub.PermissionAuto); err != nil || !saved.Capabilities.SubagentsEnabled {
		t.Fatal("tier save dropped capabilities", err)
	}
	created, err := store.CreateSession(ctx, "created", t.TempDir(), target("alva"))
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]hub.PermissionPolicy{existing.ID: hub.PermissionAsk, created.ID: hub.PermissionAuto} {
		settings, err := store.Settings(ctx, id)
		if err != nil || settings.PermissionPolicy.Effective() != want || !settings.DurableWaits {
			t.Fatal("new-session tier wrong or reached an existing session", id, settings.PermissionPolicy, err)
		}
	}
	fingerprint := hub.Capabilities{MCP: []hub.MCPServer{{ID: "a", Command: "/bin/echo"}}}.Items()[0].Fingerprint
	for _, workspace := range []string{t.TempDir(), t.TempDir()} {
		if err = store.SaveWorkspaceApproval(ctx, hub.WorkspaceApproval{Workspace: workspace, Kind: hub.CapabilityMCP, Item: "a", Fingerprint: fingerprint}); err != nil {
			t.Fatal(err)
		}
	}
	all, err := store.AllWorkspaceApprovals(ctx)
	if err != nil || len(all) != 2 || all[0].Workspace == all[1].Workspace {
		t.Fatal("approvals of every workspace must be listed", all, err)
	}
}

// legacyCreateSession creates a session in a pre-v9 fixture database with
// current code, which reads the v9 new-session default. The v9 tables exist
// only for that write, so the real migration still creates them on reopen.
func legacyCreateSession(t *testing.T, store *Store, title string, target hub.Target) (hub.Session, error) {
	t.Helper()
	ctx := t.Context()
	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = appSettingsSchema(ctx, tx); err != nil {
		_ = tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	session, createErr := store.CreateSession(ctx, title, t.TempDir(), target)
	for _, statement := range []string{`DROP TABLE hub_workspace_approvals`, `DROP TABLE hub_app_settings`} {
		if _, err = store.db.ExecContext(ctx, statement); err != nil {
			t.Fatal(err)
		}
	}
	return session, createErr
}
