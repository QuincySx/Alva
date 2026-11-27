// INPUT: A scripted engine with live children and a held cleanup, real product SQLite stores, the Hub Runtime, a real application shell owner with a background job and a local-engine fixture
// OUTPUT: RuntimeSnapshot composition (turns, sub-agents, shell jobs, engines, MCP, background), the empty state, RuntimeCount, stop-waits-for-cleanup, stale identities and RuntimeAction routing regressions
// POS: [L7 Hub product test] Proves the 运行状态 read model only observes and that each stop goes to the owner holding the work and returns after its real cleanup
package product

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/extension/shell"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/engine/alva"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/platform/storage/session"
	agentabi "github.com/QuincySx/Alva/sdk/agent/abi"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// runtimeEngine runs until cancelled, then holds its cleanup until the test
// releases it, so a stop that returned early is visible.
type runtimeEngine struct {
	mu       sync.Mutex
	natives  int
	started  chan string
	exited   chan string
	cleanup  chan struct{}
	children map[string][]engine.ChildRun
	stopped  []string
}

func newRuntimeEngine() *runtimeEngine {
	return &runtimeEngine{started: make(chan string, 8), exited: make(chan string, 8), cleanup: make(chan struct{}), children: map[string][]engine.ChildRun{}}
}

func (e *runtimeEngine) Capabilities() engine.Capabilities {
	return engine.Capabilities{Streaming: true, Resume: true, Cancel: true, ChildControl: true}
}
func (e *runtimeEngine) Cancel(context.Context, string) error { return nil }
func (e *runtimeEngine) RespondPermission(context.Context, string, string, engine.PermissionDecision) error {
	return engine.ErrUnsupported
}
func (e *runtimeEngine) Execute(ctx context.Context, request engine.Request, sink func(engine.Event) error) error {
	e.mu.Lock()
	e.natives++
	native := "runtime-native-" + strconv.Itoa(e.natives)
	e.mu.Unlock()
	if err := sink(engine.Event{Kind: engine.SessionStarted, SessionID: native}); err != nil {
		return err
	}
	e.started <- native
	<-ctx.Done()
	<-e.cleanup
	e.exited <- native
	return sink(engine.Event{Kind: engine.Completed, SessionID: native, Outcome: engine.Cancelled})
}
func (e *runtimeEngine) Children(_ context.Context, native string) ([]engine.ChildRun, error) {
	e.mu.Lock()
	defer e.mu.Unlock()
	return append([]engine.ChildRun(nil), e.children[native]...), nil
}
func (e *runtimeEngine) StopChild(_ context.Context, native, child string) error {
	e.mu.Lock()
	defer e.mu.Unlock()
	for i, run := range e.children[native] {
		if run.SessionID == child && run.State == engine.ChildRunning {
			e.children[native][i].State, e.children[native][i].EndedAt, e.children[native][i].Stopped = engine.ChildCancelled, time.Now(), true
			e.stopped = append(e.stopped, native+"/"+child)
			return nil
		}
	}
	return engine.ErrSessionNotFound
}

type runtimeFixture struct {
	s      *HubService
	store  *productstore.Store
	alva   *runtimeEngine
	codex  *runtimeEngine
	target hub.Target
	codexT hub.Target
}

func newRuntimeFixture(t *testing.T) *runtimeFixture {
	t.Helper()
	ctx := context.Background()
	directory := filepath.Join(t.TempDir(), "private")
	store, err := productstore.Open(ctx, filepath.Join(directory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	repo, err := session.Open(ctx, filepath.Join(directory, "native"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	f := &runtimeFixture{store: store, alva: newRuntimeEngine(), codex: newRuntimeEngine()}
	runtime := hub.New(store)
	t.Cleanup(func() {
		f.release()
		closing, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		_ = runtime.Close(closing)
	})
	descriptor := engine.DescribeRuntime(f.alva)
	if descriptor.Inspector, err = alva.NewRepositoryInspector(repo); err != nil {
		t.Fatal(err)
	}
	if err = runtime.RegisterDescriptor("alva", descriptor); err != nil {
		t.Fatal(err)
	}
	if err = runtime.Register("codex", f.codex); err != nil {
		t.Fatal(err)
	}
	f.target = hub.Target{EngineID: "alva", ModelID: "fixture-model", ProviderID: "local", AccountSource: "test", BillingRoute: "no-billing"}
	f.codexT = hub.Target{EngineID: "codex", ModelID: "engine-default", ProviderID: "engine-default", AccountSource: "explicit CLI configuration sha256:test", BillingRoute: "external runtime account"}
	if f.s, err = NewHubService(store, runtime, repo, f.target, directory, false); err != nil {
		t.Fatal(err)
	}
	f.s.Targets = append(f.s.Targets, f.codexT)
	return f
}

var releaseOnce sync.Map

func (f *runtimeFixture) release() {
	for _, e := range []*runtimeEngine{f.alva, f.codex} {
		if _, done := releaseOnce.LoadOrStore(e, true); !done {
			close(e.cleanup)
		}
	}
}

func (f *runtimeFixture) start(t *testing.T, e *runtimeEngine, title string, target *hub.Target) (hub.Session, string, string) {
	t.Helper()
	ctx := context.Background()
	created, err := f.s.Create(ctx, title, "")
	if err != nil {
		t.Fatal(err)
	}
	if target != nil {
		if _, err = f.store.Switch(ctx, created.ID, *target, "runtime fixture route"); err != nil {
			t.Fatal(err)
		}
	}
	started, err := f.s.Turns.Send(ctx, created.ID, "run "+title, nil)
	if err != nil {
		t.Fatal(err)
	}
	var native string
	select {
	case native = <-e.started:
	case <-time.After(10 * time.Second):
		t.Fatal("engine never started", title)
	}
	waitRuntime(t, func() bool {
		for _, run := range f.s.Turns.Running() {
			if run.SessionID == created.ID && run.NativeSessionID == native {
				return true
			}
		}
		return false
	})
	return created, started.ExecutionID, native
}

func waitRuntime(t *testing.T, ready func() bool) {
	t.Helper()
	for deadline := time.Now().Add(10 * time.Second); time.Now().Before(deadline); time.Sleep(2 * time.Millisecond) {
		if ready() {
			return
		}
	}
	t.Fatal("runtime state never settled")
}

// startShellJob gives the application shell owner one real background job
// on the session's Alva branch, the way a successful Turn leaves it.
func startShellJob(t *testing.T, s *HubService, created hub.Session) string {
	t.Helper()
	ctx := context.Background()
	log, err := s.Repository.Create(ctx, created.ID, "runtime-shell-native", "")
	if err != nil {
		t.Fatal(err)
	}
	if err = s.Store.BindNative(ctx, created.ID, created.ActiveBranchID, log.ID()); err != nil {
		t.Fatal(err)
	}
	return startShellJobOn(t, s, created, log)
}

func startShellJobOn(t *testing.T, s *HubService, created hub.Session, log storage.Session) string {
	return startShellJobMode(t, s, created, log, true)
}

func startShellJobMode(t *testing.T, s *HubService, created hub.Session, log storage.Session, background bool) string {
	t.Helper()
	ctx := t.Context()
	files, err := workspacefs.OpenWorkspace(created.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = files.Close() })
	guard, err := security.NewGuard(created.Workspace, nil, files, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(context.Context, security.ApprovalRequest) (security.ApprovalDecision, error) {
		return security.ApprovalDecision{Allowed: true, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	locks, err := core.NewToolLockRegistry(16)
	if err != nil {
		t.Fatal(err)
	}
	if s.Shells == nil {
		s.Shells = shell.NewSessions()
		t.Cleanup(func() {
			closing, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			_ = s.Shells.Close(closing)
		})
	}
	lease, err := s.Shells.Bind(ctx, shell.Config{Repository: s.Repository, Owner: created.ID, SessionID: log.ID(), Cwd: created.Workspace, Executable: "/bin/sh", ApprovedHostAccess: true, Guard: guard, Locks: locks, Report: func(context.Context, shell.Activity) error { return nil }})
	if err != nil {
		t.Fatal(err)
	}
	state, err := abi.NewAgentState(runtimeShellModel{}, log, lease.Tools())
	if err != nil {
		t.Fatal(err)
	}
	run := abi.RuntimeContext{State: state, Workspace: created.Workspace, RunID: "runtime-shell-run"}
	if err = lease.OnRunStart(ctx, run); err != nil {
		t.Fatal(err)
	}
	for _, tool := range lease.Tools() {
		if tool.Name() != "execute_shell" {
			continue
		}
		args := json.RawMessage(`{"command":"true","run_in_background":false,"timeout_ms":60000}`)
		if background {
			args = json.RawMessage(`{"command":"cat","run_in_background":true,"timeout_ms":60000}`)
		}
		if _, err = tool.Execute(ctx, abi.ToolExecutionContext{ActualTool: tool, Session: log, SessionID: log.ID(), Workspace: created.Workspace, RunID: run.RunID, CallID: "runtime-shell-call"},
			wire.ToolCall{ID: "runtime-shell-call", Name: tool.Name(), Arguments: args}); err != nil {
			t.Fatal(err)
		}
	}
	if err = lease.OnRunEnd(ctx, run, nil); err != nil {
		t.Fatal(err)
	}
	if err = lease.Close(ctx); err != nil {
		t.Fatal(err)
	}
	return log.ID()
}

type runtimeShellModel struct{}

func (runtimeShellModel) Stream(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error {
	return errors.New("runtime status must not invoke a model")
}

func TestRuntimeSnapshotIsEmptyWithoutRunningWork(t *testing.T) {
	f := newRuntimeFixture(t)
	f.s.Shells = shell.NewSessions()
	snapshot, err := f.s.RuntimeSnapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Turns)+len(snapshot.Subagents)+len(snapshot.ShellJobs)+len(snapshot.Engines)+len(snapshot.MCP) != 0 || snapshot.Count() != 0 || f.s.RuntimeCount() != 0 {
		t.Fatalf("idle snapshot shows work: %+v", snapshot)
	}
	if len(snapshot.Partial) != 0 || snapshot.TakenAt.IsZero() {
		t.Fatalf("idle snapshot: %+v", snapshot)
	}
	if snapshot.Background.Developer != nil || snapshot.Background.Catalog != nil {
		t.Fatal("background work invented", snapshot.Background)
	}
	if f.s.Runtime.HasActive() {
		t.Fatal("observation started execution")
	}
}

func TestRuntimeSnapshotComposesTheOwnersAcrossSessions(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	registrar := &localRegistrar{}
	f.s.LocalEngines = newLocalEnginesFixture(t, f.store, registrar)
	if err := f.s.LocalEngines.Detect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.s.LocalEngines.Enable(ctx, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	settings, err := f.s.Settings.Load(ctx, SettingsScope{App: true})
	if err != nil {
		t.Fatal(err)
	}
	desired := settings.Capabilities
	desired.MCP = []hub.MCPServer{{ID: "docs", Name: "项目文档服务", Command: "/bin/docs-mcp"}}
	if _, err = f.s.Settings.Save(ctx, SettingsScope{App: true}, SectionMCP, settings.Fingerprints[SectionMCP], desired); err != nil {
		t.Fatal(err)
	}

	login, loginExec, loginNative := f.start(t, f.alva, "实现登录表单", nil)
	start := time.Now()
	f.alva.mu.Lock()
	f.alva.children[loginNative] = []engine.ChildRun{
		{SessionID: "child-tests", CallID: "spawn-tests", Task: "调查登录测试失败\n细节", State: engine.ChildRunning, Activity: "read_file", InputTokens: 9000, OutputTokens: 3000, StartedAt: start},
		{SessionID: "child-done", CallID: "spawn-done", Task: "已完成的子任务", State: engine.ChildCompleted, StartedAt: start, EndedAt: start.Add(time.Second)},
	}
	f.alva.mu.Unlock()
	if _, err := f.s.Turns.Queue(ctx, login.ID, "然后补充测试"); err != nil {
		t.Fatal(err)
	}
	boundary, boundaryExec, _ := f.start(t, f.codex, "验证登录边界", &f.codexT)
	idle, err := f.s.Create(ctx, "空闲会话", "")
	if err != nil {
		t.Fatal(err)
	}
	startShellJob(t, f.s, idle)

	snapshot, err := f.s.RuntimeSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(snapshot.Partial) != 0 {
		t.Fatal("partial read", snapshot.Partial)
	}
	if len(snapshot.Turns) != 2 {
		t.Fatalf("turns: %+v", snapshot.Turns)
	}
	byID := map[string]RuntimeTurn{}
	for _, turn := range snapshot.Turns {
		byID[turn.ID] = turn
	}
	first := byID[login.ID]
	if first.ExecutionID != loginExec || first.Title != "实现登录表单" || first.EngineID != "alva" || first.EngineName != "Alva" || first.External || first.ModelID != "fixture-model" {
		t.Fatalf("alva turn: %+v", first)
	}
	if first.StartedAt.IsZero() || first.State != RuntimeTurnWorking || first.Queued != 1 || first.Subagents != 1 {
		t.Fatalf("alva turn facts: %+v", first)
	}
	second := byID[boundary.ID]
	if second.ExecutionID != boundaryExec || second.EngineID != "codex" || second.EngineName != "Codex" || !second.External || second.ModelID != "" {
		t.Fatalf("codex turn: %+v", second)
	}
	if len(snapshot.Subagents) != 1 {
		t.Fatalf("only the running child is a row: %+v", snapshot.Subagents)
	}
	child := snapshot.Subagents[0]
	if child.ID != login.ID+"/child-tests" || child.ExecutionID != loginExec || child.ParentTitle != "实现登录表单" || child.Row.Task != "调查登录测试失败" || !child.Row.CanStop || child.Row.Activity != "read_file" || child.Row.Tokens() != 12000 {
		t.Fatalf("child row: %+v", child)
	}
	if len(snapshot.ShellJobs) != 1 {
		t.Fatalf("shell jobs: %+v", snapshot.ShellJobs)
	}
	job := snapshot.ShellJobs[0]
	if !job.Running || job.SessionID != idle.ID || job.SessionTitle != "空闲会话" || job.CallID != "runtime-shell-call" || job.ID != idle.ID+"/"+idle.ActiveBranchID+"/"+job.JobID || job.StartedAt.IsZero() {
		t.Fatalf("shell job: %+v", job)
	}
	if len(snapshot.Engines) != 1 || snapshot.Engines[0].Vendor != "codex" || snapshot.Engines[0].Running != 1 || snapshot.Engines[0].Command != "/opt/codex/bin/codex" || snapshot.Engines[0].Revision == 0 {
		t.Fatalf("engines: %+v", snapshot.Engines)
	}
	if len(snapshot.MCP) != 1 || snapshot.MCP[0].ID != "docs" || snapshot.MCP[0].Probe != nil {
		t.Fatalf("mcp: %+v", snapshot.MCP)
	}
	if got := snapshot.Count(); got != 3 || f.s.RuntimeCount() != 3 {
		t.Fatalf("indicator counts turns and running shell jobs only: %d %d", got, f.s.RuntimeCount())
	}
	// Reading stopped nothing.
	if len(f.alva.stopped) != 0 || len(f.s.Turns.Running()) != 2 {
		t.Fatal("observation changed an owner")
	}

	// The shell job stops through its owner and is reaped before the return.
	if _, err = f.s.RuntimeAction(ctx, RuntimeKindShellJob, job.ID, RuntimeActionStop, ""); err != nil {
		t.Fatal(err)
	}
	after, err := f.s.RuntimeSnapshot(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if len(after.ShellJobs) != 1 || after.ShellJobs[0].Running || after.ShellJobs[0].State != agentabi.TaskCancelled || !f.s.Shells.CleanupComplete() || after.Count() != 2 {
		t.Fatalf("stopped job: %+v", after.ShellJobs)
	}
	target, err := f.s.RuntimeAction(ctx, RuntimeKindShellJob, job.ID, RuntimeActionOpen, "")
	if err != nil || target != (RuntimeTarget{SessionID: idle.ID, CallID: "runtime-shell-call"}) {
		t.Fatal("shell output target", target, err)
	}
}

func TestRuntimeTurnStopWaitsForTheOwnersCleanup(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	created, executionID, native := f.start(t, f.alva, "停止要等清理", nil)
	// A stale identity never reaches the owner.
	if _, err := f.s.RuntimeAction(ctx, RuntimeKindTurn, created.ID, RuntimeActionStop, "stale-execution"); !errors.Is(err, ErrRuntimeItemGone) {
		t.Fatal("stale identity", err)
	}
	if _, active := f.s.Turns.Active(created.ID); !active {
		t.Fatal("stale stop cancelled the owner")
	}
	returned := make(chan error, 1)
	go func() {
		_, err := f.s.RuntimeAction(ctx, RuntimeKindTurn, created.ID, RuntimeActionStop, executionID)
		returned <- err
	}()
	select {
	case err := <-returned:
		t.Fatal("stop returned before the owner's cleanup ended", err)
	case <-time.After(150 * time.Millisecond):
	}
	if _, active := f.s.Turns.Active(created.ID); !active {
		t.Fatal("owner released before its cleanup ended")
	}
	f.release()
	select {
	case err := <-returned:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("stop never returned after cleanup")
	}
	if got := <-f.alva.exited; got != native {
		t.Fatal("another owner exited", got)
	}
	if _, active := f.s.Turns.Active(created.ID); active {
		t.Fatal("stop returned while the owner still held the session")
	}
	if _, err := f.s.RuntimeAction(ctx, RuntimeKindTurn, created.ID, RuntimeActionStop, executionID); !errors.Is(err, ErrRuntimeItemGone) {
		t.Fatal("a second stop reached an ended owner", err)
	}
	snapshot, err := f.s.RuntimeSnapshot(ctx)
	if err != nil || len(snapshot.Turns) != 0 || f.s.RuntimeCount() != 0 {
		t.Fatal("stopped turn still listed", snapshot.Turns, err)
	}
}

func TestRuntimeActionRoutesEachRowToItsOwner(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	f.release() // no stop here needs to observe a held cleanup
	created, executionID, native := f.start(t, f.alva, "子智能体路由", nil)
	f.alva.mu.Lock()
	f.alva.children[native] = []engine.ChildRun{{SessionID: "child-a", CallID: "spawn-a", Task: "A", State: engine.ChildRunning, StartedAt: time.Now()}}
	f.alva.mu.Unlock()
	id := created.ID + "/child-a"
	if _, err := f.s.RuntimeAction(ctx, RuntimeKindSubagent, id, RuntimeActionStop, "stale"); !errors.Is(err, ErrRuntimeItemGone) {
		t.Fatal("stale parent identity", err)
	}
	if _, err := f.s.RuntimeAction(ctx, RuntimeKindSubagent, id, RuntimeActionStop, executionID); err != nil {
		t.Fatal(err)
	}
	if len(f.alva.stopped) != 1 || f.alva.stopped[0] != native+"/child-a" {
		t.Fatal("child stop went elsewhere", f.alva.stopped)
	}
	if _, active := f.s.Turns.Active(created.ID); !active {
		t.Fatal("stopping a child stopped its parent")
	}
	if _, err := f.s.RuntimeAction(ctx, RuntimeKindSubagent, id, RuntimeActionStop, executionID); !errors.Is(err, ErrRuntimeItemGone) {
		t.Fatal("an ended child was stopped again", err)
	}
	for _, c := range []struct {
		kind, id, action string
		want             RuntimeTarget
	}{
		{RuntimeKindTurn, created.ID, RuntimeActionOpen, RuntimeTarget{SessionID: created.ID}},
		{RuntimeKindSubagent, id, RuntimeActionOpen, RuntimeTarget{SessionID: created.ID, ChildSessionID: "child-a"}},
		{RuntimeKindEngine, "codex", RuntimeActionSettings, RuntimeTarget{Settings: "models"}},
		{RuntimeKindCatalog, "catalog", RuntimeActionOpen, RuntimeTarget{Settings: "models"}},
		{RuntimeKindMCP, "docs", RuntimeActionSettings, RuntimeTarget{Settings: "plugins"}},
		{RuntimeKindSavepoints, "savepoints", RuntimeActionSettings, RuntimeTarget{Settings: "data"}},
		{RuntimeKindDeveloper, "developer", RuntimeActionOpen, RuntimeTarget{Settings: "developer"}},
	} {
		if got, err := f.s.RuntimeAction(ctx, c.kind, c.id, c.action, ""); err != nil || got != c.want {
			t.Fatal("navigation", c.kind, got, err)
		}
	}
	// No row has a restart, and malformed or ownerless actions are refused.
	for _, c := range [][4]string{
		{RuntimeKindTurn, created.ID, "restart", executionID},
		{RuntimeKindMessageIndex, "index", "restart", ""},
		{RuntimeKindTurn, created.ID, RuntimeActionStop, ""},
		{RuntimeKindSubagent, created.ID, RuntimeActionStop, executionID},
		{RuntimeKindShellJob, "no-branch", RuntimeActionStop, ""},
		{RuntimeKindEngine, "codex", RuntimeActionDisable, "1"},
	} {
		if _, err := f.s.RuntimeAction(ctx, c[0], c[1], c[2], c[3]); !errors.Is(err, ErrRuntimeAction) {
			t.Fatal("refused action ran", c, err)
		}
	}
	if _, active := f.s.Turns.Active(created.ID); !active {
		t.Fatal("a refused action stopped the turn")
	}
}

func TestRuntimeEngineDisableUsesTheExistingPath(t *testing.T) {
	f := newRuntimeFixture(t)
	ctx := context.Background()
	f.s.LocalEngines = newLocalEnginesFixture(t, f.store, &localRegistrar{})
	if err := f.s.LocalEngines.Detect(ctx); err != nil {
		t.Fatal(err)
	}
	if err := f.s.LocalEngines.Enable(ctx, 1, "codex"); err != nil {
		t.Fatal(err)
	}
	snapshot, err := f.s.RuntimeSnapshot(ctx)
	if err != nil || len(snapshot.Engines) != 1 || snapshot.Engines[0].State != LocalEngineEnabled || snapshot.Engines[0].Running != 0 {
		t.Fatal("enabled engine row", snapshot.Engines, err)
	}
	revision := strconv.FormatUint(snapshot.Engines[0].Revision, 10)
	if _, err = f.s.RuntimeAction(ctx, RuntimeKindEngine, "codex", RuntimeActionDisable, "99"); !errors.Is(err, hub.ErrLocalEnginesConflict) {
		t.Fatal("stale revision disabled the engine", err)
	}
	if _, err = f.s.RuntimeAction(ctx, RuntimeKindEngine, "codex", RuntimeActionDisable, revision); err != nil {
		t.Fatal(err)
	}
	if snapshot, err = f.s.RuntimeSnapshot(ctx); err != nil || len(snapshot.Engines) != 0 {
		t.Fatal("disabled engine still listed", snapshot.Engines, err)
	}
}
