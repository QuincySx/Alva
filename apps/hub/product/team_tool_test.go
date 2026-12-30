package product

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestTeamToolActualBindingAndFailClosedMutation(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := context.Background()
	p, err := s.Create(ctx, "Lead", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, p.ID, "bind native fixture", nil); err != nil {
		t.Fatal(err)
	}
	<-requests
	waitIdle(t, s, p.ID)
	detail, err := s.Store.Detail(ctx, p.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspacefs.OpenWorkspace(p.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	allowed := false
	approvals := 0
	guard, err := security.NewGuard(p.Workspace, nil, workspace, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
		approvals++
		if r.SessionID != branch.NativeSessionID || r.Effect.Kind != abi.EffectUnknown {
			t.Fatal("wrong actual mutation authority")
		}
		return security.ApprovalDecision{Allowed: allowed, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	tool := &TeamTool{Service: s, ProductID: p.ID, NativeID: branch.NativeSessionID, Guard: guard}
	execution := abi.ToolExecutionContext{SessionID: branch.NativeSessionID, RunID: "actual-fixture", CallID: "list", ActualTool: tool}
	call := wire.ToolCall{ID: "list", Name: tool.Name(), Arguments: []byte(`{"action":"list"}`)}
	for _, kind := range []string{"missing actual tool", "missing call ID", "duplicate action", "case alias"} {
		bad, input := execution, call
		switch kind {
		case "missing actual tool":
			bad.ActualTool = nil
		case "missing call ID":
			bad.CallID, input.ID = "", ""
		case "duplicate action":
			input.Arguments = []byte(`{"action":"list","action":"list"}`)
		case "case alias":
			input.Arguments = []byte(`{"Action":"list"}`)
		}
		if _, err := tool.Execute(ctx, bad, input); err == nil {
			t.Errorf("%s admitted", kind)
		}
	}
	result, err := tool.Execute(ctx, execution, call)
	if err != nil || len(result.Content[0].Text) > 8<<10 || approvals != 0 {
		t.Fatal("small read index failed", err)
	}
	for _, tc := range []struct{ args, field string }{
		{`{"action":"resume","worker_id":"worker-1"}`, "team_id"},
		{`{"action":"stop","team_id":"team-1","worker_id":" "}`, "worker_id"},
		{`{"action":"enqueue","team_id":"team-1","scope":"inspect"}`, "worker_id"},
		{`{"action":"cancel","team_id":"team-1","worker_id":"worker-1"}`, "task_id"},
		{`{"action":"read","team_id":"team-1","worker_id":"worker-1","task_id":"task-1"}`, "sequence"},
		{`{"action":"end"}`, "team_id"},
	} {
		input := call
		input.Arguments = []byte(tc.args)
		_, err := tool.Execute(ctx, execution, input)
		var correctable *abi.ToolFailedError
		if !errors.As(err, &correctable) || !strings.Contains(err.Error(), tc.field) || approvals != 0 {
			t.Fatalf("incomplete target reached approval or lacked %s guidance: approvals=%d err=%v", tc.field, approvals, err)
		}
	}
	execution.CallID = "create"
	call.ID = "create"
	call.Arguments = []byte(`{"action":"create"}`)
	if _, err = tool.Execute(ctx, execution, call); err == nil || approvals != 1 {
		t.Fatal("mutation bypassed explicit approval")
	}
	if _, err = s.Teams.Store.TeamForLead(ctx, p.ID); !errors.Is(err, sql.ErrNoRows) {
		t.Fatal("denied Tool created Team", err)
	}
	allowed = true
	execution.CallID = "create-approved"
	call.ID = execution.CallID
	result, err = tool.Execute(ctx, execution, call)
	if err != nil || !strings.Contains(result.Content[0].Text, "lead_session_id") {
		t.Fatal("approved mutation did not create actual Team", err)
	}
	execution.SessionID = "foreign-native"
	if _, err = tool.Execute(ctx, execution, call); err == nil {
		t.Fatal("foreign native invocation accepted")
	}
}

func TestTeamToolPagesManyDynamicRoutesWithStableAbsoluteIndices(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	var err error
	s.Connections, err = NewConnectionsService(ctx, s.Store.(hub.ConnectionsStore))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Connections.Close(ctx)
	update := hub.ConnectionUpdate{Name: "Explicit many-model fixture", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:12345/v1/chat/completions", Auth: "none", Enabled: true}
	for i := range 64 {
		update.Models = append(update.Models, hub.ConnectionModel{ID: fmt.Sprintf("accurate-model-%02d", i), Enabled: true})
	}
	saved, err := s.Connections.Save(ctx, update)
	if err != nil {
		t.Fatal(err)
	}
	// The five bounded Target identity fields can each expand sixfold in JSON.
	// Even that longest legal identity must fit a page and advance the cursor.
	longest := strings.Repeat("\x01", 256)
	longRoute := hub.Target{EngineID: longest, ModelID: longest, ProviderID: longest, AccountSource: longest, BillingRoute: longest, RequiredCapabilities: []string{strings.Repeat("capability-metadata", 1024)}}
	if err = longRoute.Validate(); err != nil {
		t.Fatal(err)
	}
	s.Targets = append(s.Targets, longRoute)
	expected := s.AvailableTargets()
	lead, err := s.Create(ctx, "Lead", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, lead.ID, "bind native fixture", nil); err != nil {
		t.Fatal(err)
	}
	<-requests
	waitIdle(t, s, lead.ID)
	detail, err := s.Store.Detail(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	initialWorker, err := s.AddWorker(ctx, lead.ID, team.Team.ID, "existing-roster", s.DefaultTarget, true)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspacefs.OpenWorkspace(lead.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	approvals := 0
	var approvedEffect string
	guard, err := security.NewGuard(lead.Workspace, nil, workspace, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, request security.ApprovalRequest) (security.ApprovalDecision, error) {
		approvals++
		approvedEffect = request.Effect.Description
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	tool := &TeamTool{Service: s, ProductID: lead.ID, NativeID: branch.NativeSessionID, Guard: guard}
	callSequence := 0
	invoke := func(arguments map[string]any) (wire.ToolResult, error) {
		callSequence++
		data, e := json.Marshal(arguments)
		if e != nil {
			t.Fatal(e)
		}
		call := wire.ToolCall{ID: fmt.Sprintf("route-call-%d", callSequence), Name: tool.Name(), Arguments: data}
		return tool.Execute(ctx, abi.ToolExecutionContext{SessionID: branch.NativeSessionID, RunID: "actual-route-pages", CallID: call.ID, ActualTool: tool}, call)
	}
	readResult := func(arguments map[string]any) string {
		result, e := invoke(arguments)
		if e != nil {
			t.Fatal(e)
		}
		if len(result.Content) != 1 || len(result.Content[0].Text) > 8<<10 {
			t.Fatal("Team result exceeded the unchanged 8 KiB budget")
		}
		return result.Content[0].Text
	}
	var roster struct {
		Workers    []hub.Worker `json:"workers"`
		RouteCount int          `json:"configured_route_count"`
	}
	if err = json.Unmarshal([]byte(readResult(map[string]any{"action": "list"})), &roster); err != nil || len(roster.Workers) != 1 || roster.Workers[0].ID != initialWorker.ID || roster.RouteCount != len(expected) {
		t.Fatal("many routes obscured the actual roster", err)
	}
	probe := wire.ToolCall{Arguments: []byte(`{"action":"routes"}`)}
	if !tool.IsReadOnly(probe) || tool.DescribeEffect(probe).Kind != abi.EffectRead || !strings.Contains(string(tool.ParametersSchema()), `"routes"`) {
		t.Fatal("routes schema/effect/read-only declarations disagree")
	}
	var all []teamRouteIndex
	for after := 0; ; {
		var page teamRoutePage
		if err = json.Unmarshal([]byte(readResult(map[string]any{"action": "routes", "after": after})), &page); err != nil {
			t.Fatal(err)
		}
		if page.Start != after || page.Total != len(expected) || page.Next != after+len(page.Routes) || page.Next <= after || len(page.Routes) > 4 {
			t.Fatal("route page did not make bounded contiguous progress", page.Start, page.Next)
		}
		for i, route := range page.Routes {
			absolute := after + i
			want := expected[absolute]
			if route.TargetIndex != absolute || route.EngineID != want.EngineID || route.ModelID != want.ModelID || route.ProviderID != want.ProviderID || route.AccountSource != want.AccountSource || route.BillingRoute != want.BillingRoute {
				t.Fatal("route identity or absolute index changed")
			}
		}
		all = append(all, page.Routes...)
		if !page.HasMore {
			break
		}
		after = page.Next
	}
	if len(all) != 66 || approvals != 0 {
		t.Fatal("did not enumerate every real configured route without mutation approval")
	}
	var exhausted teamRoutePage
	if err = json.Unmarshal([]byte(readResult(map[string]any{"action": "routes", "after": len(expected)})), &exhausted); err != nil || exhausted.HasMore || len(exhausted.Routes) != 0 || exhausted.Next != len(expected) {
		t.Fatal("exhausted route cursor was not terminal", err)
	}
	if _, err = invoke(map[string]any{"action": "routes", "after": len(expected) + 1}); err == nil {
		t.Fatal("out-of-bounds route cursor accepted")
	}
	bad := wire.ToolCall{ID: "duplicate-route-fields", Name: tool.Name(), Arguments: []byte(`{"action":"routes","after":0,"after":1}`)}
	if _, err = tool.Execute(ctx, abi.ToolExecutionContext{SessionID: branch.NativeSessionID, CallID: bad.ID, ActualTool: tool}, bad); err == nil {
		t.Fatal("routes bypassed strict duplicate-field validation")
	}
	selected := all[len(all)-1]
	var added hub.Worker
	if err = json.Unmarshal([]byte(readResult(map[string]any{"action": "add", "team_id": team.Team.ID, "name": "absolute-route-worker", "target_index": selected.TargetIndex})), &added); err != nil {
		t.Fatal(err)
	}
	workerDetail, err := s.Store.Detail(ctx, added.SessionID)
	if err != nil {
		t.Fatal(err)
	}
	workerBranch, err := ActiveBranch(workerDetail)
	if err != nil || hub.RouteKey(workerBranch.Target) != hub.RouteKey(expected[selected.TargetIndex]) || approvals != 1 || !strings.Contains(approvedEffect, selected.ModelID) || !strings.Contains(approvedEffect, selected.AccountSource) {
		t.Fatal("Add used a page-relative route or described a different account", err)
	}
	edit := connectionEdit(saved)
	edit.Name = "Revision changed after route selection"
	if saved, err = s.Connections.Save(ctx, edit); err != nil {
		t.Fatal(err)
	}
	var stable teamRoutePage
	if err = json.Unmarshal([]byte(readResult(map[string]any{"action": "routes", "after": selected.TargetIndex})), &stable); err != nil || len(stable.Routes) != 1 || stable.Routes[0] != selected {
		t.Fatal("connection edit reassigned an already described route index", err)
	}
	// A rename keeps the route valid; disabling the connection makes it stale.
	disable := connectionEdit(saved)
	disable.Enabled = false
	if _, err = s.Connections.Save(ctx, disable); err != nil {
		t.Fatal(err)
	}
	if _, err = invoke(map[string]any{"action": "add", "team_id": team.Team.ID, "name": "stale-route-worker", "target_index": selected.TargetIndex}); err == nil {
		t.Fatal("stale configured route bypassed current-route admission")
	}
	actualTeam, err := s.Teams.Store.TeamForLead(ctx, lead.ID)
	if err != nil || len(actualTeam.Workers) != 2 || approvals != 2 {
		t.Fatal("stale route mutation created a Worker or skipped explicit approval", err)
	}
}

func TestTeamToolDigestAndWait(t *testing.T) {
	t.Parallel()
	s, requests := fixture(t)
	ctx := t.Context()
	lead, err := s.Create(ctx, "Digest Lead", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, lead.ID, "bind native", nil); err != nil {
		t.Fatal(err)
	}
	<-requests
	waitIdle(t, s, lead.ID)
	detail, err := s.Store.Detail(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	workspace, err := workspacefs.OpenWorkspace(lead.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer workspace.Close()
	approvals := 0
	guard, err := security.NewGuard(lead.Workspace, nil, workspace, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, _ security.ApprovalRequest) (security.ApprovalDecision, error) {
		approvals++
		return security.ApprovalDecision{Allowed: false, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	team, err := s.Teams.Store.CreateTeam(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	var workers []hub.Worker
	for i := range 16 {
		w, wErr := s.AddWorker(ctx, lead.ID, team.Team.ID, fmt.Sprintf("worker-%02d", i), s.DefaultTarget, true)
		if wErr != nil {
			t.Fatal(wErr)
		}
		if _, wErr = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, w.ID, strings.Repeat("task scope ", 10), nil); wErr != nil {
			t.Fatal(wErr)
		}
		workers = append(workers, w)
	}
	tool := &TeamTool{Service: s, ProductID: lead.ID, NativeID: branch.NativeSessionID, Guard: guard}
	call := func(id string, args map[string]any) string {
		t.Helper()
		raw, _ := json.Marshal(args)
		res, cErr := tool.Execute(ctx, abi.ToolExecutionContext{SessionID: branch.NativeSessionID, CallID: id, ActualTool: tool}, wire.ToolCall{ID: id, Name: tool.Name(), Arguments: raw})
		if cErr != nil {
			t.Fatalf("%s failed: %v", id, cErr)
		}
		if len(res.Content[0].Text) > 8<<10 {
			t.Fatalf("%s exceeded 8 KiB: %d", id, len(res.Content[0].Text))
		}
		return res.Content[0].Text
	}

	// Read-only digest returns all 16 workers in one <8 KiB response without approval.
	var d1 teamDigestPayload
	if err = json.Unmarshal([]byte(call("digest-1", map[string]any{"action": "digest"})), &d1); err != nil {
		t.Fatal(err)
	}
	if approvals != 0 || len(d1.Workers) != 16 || d1.LatestSeq == 0 {
		t.Fatalf("unexpected digest: approvals=%d workers=%d seq=%d", approvals, len(d1.Workers), d1.LatestSeq)
	}

	// Nonblocking wait at current seq returns timeout.
	var w0 struct {
		Status    string `json:"status"`
		LatestSeq uint64 `json:"latest_seq"`
	}
	if err = json.Unmarshal([]byte(call("wait-0", map[string]any{"action": "wait", "after_seq": d1.LatestSeq, "timeout_ms": 0})), &w0); err != nil {
		t.Fatal(err)
	}
	if w0.Status != "timeout" || w0.LatestSeq != d1.LatestSeq {
		t.Fatalf("unexpected nonblocking wait: %+v", w0)
	}

	// Blocking wait detects a newly enqueued task and returns changed.
	done := make(chan string, 1)
	go func() {
		done <- call("wait-1", map[string]any{"action": "wait", "after_seq": d1.LatestSeq, "timeout_ms": 3000})
	}()
	if _, err = s.Teams.Store.EnqueueWorker(ctx, lead.ID, team.Team.ID, workers[0].ID, "second task", nil); err != nil {
		t.Fatal(err)
	}
	var w1 struct {
		Status    string `json:"status"`
		LatestSeq uint64 `json:"latest_seq"`
	}
	if err = json.Unmarshal([]byte(<-done), &w1); err != nil {
		t.Fatal(err)
	}
	if w1.Status != "changed" || w1.LatestSeq <= d1.LatestSeq {
		t.Fatalf("expected wait changed after enqueue, got %+v (prev=%d)", w1, d1.LatestSeq)
	}
}

func TestTeamToolAddWorkerCrossWorkspaceAndCompanionDelegation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	s, requests := companionServiceFixture(t)

	leadDir := t.TempDir()
	approvedRepoDir := t.TempDir()
	unapprovedDir := t.TempDir()

	canonicalRepo, err := canonicalExistingDir(approvedRepoDir)
	if err != nil {
		t.Fatal(err)
	}
	repoStore, ok := s.Store.(hub.DeveloperRepositoryStore)
	if !ok {
		t.Fatal("missing DeveloperRepositoryStore")
	}
	if _, err = repoStore.ImportDeveloperRepository(ctx, hub.DeveloperRepository{
		ID:        "repo-approved-1",
		Name:      "approved-repo",
		Path:      canonicalRepo,
		CommonDir: canonicalRepo + "/.git",
		CreatedAt: 1760000000000,
	}); err != nil {
		t.Fatal(err)
	}

	lead, err := s.Create(ctx, "Lead", leadDir)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.Submit(ctx, lead.ID, "bind native", nil); err != nil {
		t.Fatal(err)
	}
	<-requests
	waitIdle(t, s, lead.ID)
	detail, err := s.Store.Detail(ctx, lead.ID)
	if err != nil {
		t.Fatal(err)
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	ws, err := workspacefs.OpenWorkspace(lead.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	defer ws.Close()
	guard, err := security.NewGuard(lead.Workspace, nil, ws, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, _ security.ApprovalRequest) (security.ApprovalDecision, error) {
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	tool := &TeamTool{Service: s, ProductID: lead.ID, NativeID: branch.NativeSessionID, Guard: guard}
	exec := func(callID string, args map[string]any) (wire.ToolResult, error) {
		raw, _ := json.Marshal(args)
		return tool.Execute(ctx, abi.ToolExecutionContext{
			SessionID:  branch.NativeSessionID,
			RunID:      "run-cross-ws",
			CallID:     callID,
			ActualTool: tool,
		}, wire.ToolCall{ID: callID, Name: tool.Name(), Arguments: raw})
	}

	createdRaw, err := exec("c1", map[string]any{"action": "create"})
	if err != nil {
		t.Fatal(err)
	}
	var created hub.TeamDetail
	if err = json.Unmarshal([]byte(createdRaw.Content[0].Text), &created); err != nil {
		t.Fatal(err)
	}

	// 1) Unapproved arbitrary workspace must be rejected!
	if _, err = exec("a-bad", map[string]any{
		"action":       "add",
		"team_id":      created.Team.ID,
		"name":         "unapproved-worker",
		"target_index": 0,
		"workspace":    unapprovedDir,
	}); err == nil {
		t.Fatal("hub_team(add) accepted unapproved workspace")
	}

	// 2) Registered repository workspace must succeed and bind worker session to canonicalRepo!
	addedRaw, err := exec("a-ok", map[string]any{
		"action":       "add",
		"team_id":      created.Team.ID,
		"name":         "repo-worker",
		"target_index": 0,
		"workspace":    approvedRepoDir,
	})
	if err != nil {
		t.Fatalf("hub_team(add) with registered repo failed: %v", err)
	}
	var repoWorker hub.Worker
	if err = json.Unmarshal([]byte(addedRaw.Content[0].Text), &repoWorker); err != nil {
		t.Fatal(err)
	}
	repoWorkerDetail, err := s.Store.Detail(ctx, repoWorker.SessionID)
	if err != nil || repoWorkerDetail.Session.Workspace != canonicalRepo {
		t.Fatalf("worker workspace=%q want %q err=%v", repoWorkerDetail.Session.Workspace, canonicalRepo, err)
	}

	// 3) Disabled companion_id must be rejected with ErrCompanionDisabled!
	disabledProf, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{
		OwnerID:          hub.LocalCompanionOwner,
		Name:             "DisabledBot",
		Role:             "disabled role",
		Target:           s.DefaultTarget,
		Workspace:        canonicalRepo,
		Enabled:          false,
		PermissionPolicy: hub.PermissionAsk,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = exec("a-dis", map[string]any{
		"action":       "add",
		"team_id":      created.Team.ID,
		"companion_id": disabledProf.ID,
	}); !errors.Is(err, hub.ErrCompanionDisabled) {
		t.Fatalf("expected ErrCompanionDisabled for disabled companion_id, got %v", err)
	}

	// 4) Enabled companion_id seeds worker role/workspace/target snapshot cleanly!
	enabledProf, err := s.SaveCompanionProfile(ctx, hub.CompanionProfile{
		OwnerID:          hub.LocalCompanionOwner,
		Name:             "ReviewerBot",
		Role:             "FROZEN-COMPANION-ROLE-PROMPT",
		Target:           s.DefaultTarget,
		Workspace:        canonicalRepo,
		Enabled:          true,
		PermissionPolicy: hub.PermissionAsk,
	}, 0)
	if err != nil {
		t.Fatal(err)
	}
	compRaw, err := exec("a-comp", map[string]any{
		"action":       "add",
		"team_id":      created.Team.ID,
		"companion_id": enabledProf.ID,
	})
	if err != nil {
		t.Fatalf("hub_team(add) with enabled companion_id failed: %v", err)
	}
	var compWorker hub.Worker
	if err = json.Unmarshal([]byte(compRaw.Content[0].Text), &compWorker); err != nil {
		t.Fatal(err)
	}
	compDetail, err := s.Store.Detail(ctx, compWorker.SessionID)
	if err != nil || compDetail.Session.Workspace != canonicalRepo {
		t.Fatalf("companion worker workspace=%q want %q err=%v", compDetail.Session.Workspace, canonicalRepo, err)
	}
	enabledProf.Role = "MUTATED-AFTER-DELEGATION"
	if _, err = s.SaveCompanionProfile(ctx, enabledProf, enabledProf.Revision); err != nil {
		t.Fatal(err)
	}
	if _, err = exec("enq-comp", map[string]any{
		"action":    "enqueue",
		"team_id":   created.Team.ID,
		"worker_id": compWorker.ID,
		"scope":     "audit PR diff",
	}); err != nil {
		t.Fatal(err)
	}
	if _, err = exec("res-comp", map[string]any{
		"action":    "resume",
		"team_id":   created.Team.ID,
		"worker_id": compWorker.ID,
	}); err != nil {
		t.Fatal(err)
	}
	req := <-requests
	waitIdle(t, s, compWorker.SessionID)
	if !strings.Contains(req.Prompt, "FROZEN-COMPANION-ROLE-PROMPT") || strings.Contains(req.Prompt, "MUTATED-AFTER-DELEGATION") {
		t.Fatalf("companion delegated worker did not receive frozen role snapshot: %s", req.Prompt)
	}
}
