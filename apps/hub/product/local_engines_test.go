package product

import (
	"context"
	"errors"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/platform/storage"
)

type localRegistrar struct {
	mu    sync.Mutex
	calls []hub.LocalEngine
	err   error
}

func (r *localRegistrar) register(_ context.Context, engine hub.LocalEngine) (hub.Target, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.calls = append(r.calls, engine)
	if r.err != nil {
		return hub.Target{}, r.err
	}
	return hub.Target{EngineID: engine.Vendor, ModelID: "engine-default", ProviderID: "engine-default", AccountSource: "explicit CLI configuration sha256:test", BillingRoute: "external runtime account"}, nil
}

func localCandidates() []hub.LocalEngineCandidate {
	return []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Command: "/opt/codex/bin/codex", Version: "codex-cli 0.169.0", Path: "/opt/codex/bin:/opt/node/bin:/usr/bin:/bin", ConfigDirectory: "/home/u/.codex"},
		{Vendor: "claude", Name: "Claude Code", Command: "/opt/claude", Version: "2.0.0 (Claude Code)", Path: "/opt:/usr/bin"},
		{Vendor: "pi", Name: "Pi", Problem: "未找到"},
	}
}

func localEnginesFixture(t *testing.T, registrar *localRegistrar, startup ...string) (*LocalEnginesService, *productstore.Store) {
	t.Helper()
	store, err := productstore.Open(t.Context(), filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return newLocalEnginesFixture(t, store, registrar, startup...), store
}

func newLocalEnginesFixture(t *testing.T, store hub.LocalEnginesStore, registrar *localRegistrar, startup ...string) *LocalEnginesService {
	t.Helper()
	service, err := NewLocalEnginesService(t.Context(), store, LocalEnginesOptions{
		Detect: func(context.Context) []hub.LocalEngineCandidate { return localCandidates() },
		Probe: func(_ context.Context, vendor, command string) hub.LocalEngineCandidate {
			return hub.LocalEngineCandidate{Vendor: vendor, Name: hub.LocalEngineName(vendor), Command: command, Version: "manual 1.0", Path: "/manual/bin:/usr/bin", ConfigDirectory: "/home/u/.codex"}
		},
		Register: registrar.register, Startup: startup, Supported: []string{"codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	return service
}

func localRow(t *testing.T, s *LocalEnginesService, vendor string) LocalEngineRow {
	t.Helper()
	for _, row := range s.Snapshot().Rows {
		if row.Vendor == vendor {
			return row
		}
	}
	t.Fatalf("no row for %s", vendor)
	return LocalEngineRow{}
}

func TestLocalEnginesDetectEnableDisableAndReopen(t *testing.T) {
	t.Parallel()
	registrar := &localRegistrar{}
	service, store := localEnginesFixture(t, registrar)
	if view := service.Snapshot(); view.Detected || view.Revision != 1 || len(view.Rows) != 5 || len(service.Targets()) != 0 {
		t.Fatalf("cold snapshot: %+v", view)
	}
	if err := service.Enable(t.Context(), 1, "codex"); err == nil {
		t.Fatal("enabled without a detected candidate")
	}
	if err := service.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := localRow(t, service, "codex"); got.State != LocalEngineAvailable || got.Saved != nil {
		t.Fatalf("detected codex: %+v", got)
	}
	if got := localRow(t, service, "claude"); got.State != LocalEngineSoon {
		t.Fatalf("claude must be detected but not offered yet: %+v", got)
	}
	if got := localRow(t, service, "pi"); got.State != LocalEngineUnavailable || got.Problem != "未找到" {
		t.Fatalf("missing pi: %+v", got)
	}
	if len(registrar.calls) != 0 {
		t.Fatal("detection registered an engine")
	}
	if err := service.Enable(t.Context(), 1, "claude"); err == nil {
		t.Fatal("unsupported vendor enabled")
	}
	if err := service.Enable(t.Context(), 7, "codex"); !errors.Is(err, hub.ErrLocalEnginesConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if err := service.Enable(t.Context(), 1, "codex"); err != nil {
		t.Fatal(err)
	}
	row := localRow(t, service, "codex")
	if row.State != LocalEngineEnabled || row.Saved == nil || row.Saved.Path != localCandidates()[0].Path || row.Saved.ConfigDirectory != "/home/u/.codex" || row.Saved.CodexSandbox != "workspaceWrite" {
		t.Fatalf("enabled codex: %+v", row)
	}
	if targets := service.Targets(); len(targets) != 1 || targets[0].EngineID != "codex" {
		t.Fatalf("live targets: %+v", targets)
	}
	committed, err := store.LocalEngines(t.Context())
	if err != nil || committed.Revision != 2 || len(committed.Engines) != 1 || committed.Engines[0].Command != "/opt/codex/bin/codex" {
		t.Fatalf("committed: %+v %v", committed, err)
	}
	// A new service over the same store registers the saved choice at start.
	reopened := newLocalEnginesFixture(t, store, registrar)
	if len(reopened.Targets()) != 1 || len(registrar.calls) != 2 || !reflect.DeepEqual(registrar.calls[1], committed.Engines[0]) {
		t.Fatalf("saved choice not registered at start: %+v", registrar.calls)
	}
	if err = service.Disable(t.Context(), 2, "codex"); err != nil {
		t.Fatal(err)
	}
	if len(service.Targets()) != 0 || localRow(t, service, "codex").State != LocalEngineAvailable {
		t.Fatalf("disable left the route selectable: %+v", service.Snapshot())
	}
	if committed, err = store.LocalEngines(t.Context()); err != nil || len(committed.Engines) != 0 {
		t.Fatalf("disable not committed: %+v %v", committed, err)
	}
}

func TestLocalEnginesRestartFailureStartupAndManualProbe(t *testing.T) {
	t.Parallel()
	registrar := &localRegistrar{err: ErrLocalEngineRestart}
	service, _ := localEnginesFixture(t, registrar)
	if err := service.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := service.Enable(t.Context(), 1, "codex"); err != nil {
		t.Fatal(err)
	}
	if row := localRow(t, service, "codex"); row.State != LocalEngineRestart || len(service.Targets()) != 0 {
		t.Fatalf("restart-required choice: %+v", row)
	}
	registrar.err = errors.New("可执行文件已不存在：/opt/codex/bin/codex")
	failing := newLocalEnginesFixture(t, service.store, registrar)
	if row := localRow(t, failing, "codex"); row.State != LocalEngineFailed || row.Problem != registrar.err.Error() || len(failing.Targets()) != 0 {
		t.Fatalf("a missing executable must show on its row, not fail startup: %+v", row)
	}
	calls := len(registrar.calls)
	startup := newLocalEnginesFixture(t, service.store, registrar, "codex")
	if row := localRow(t, startup, "codex"); row.State != LocalEngineStartup || len(registrar.calls) != calls {
		t.Fatalf("startup flags must win without registering the saved choice: %+v", row)
	}
	if err := startup.Enable(t.Context(), 2, "codex"); err == nil {
		t.Fatal("enabled over startup flags")
	}
	registrar.err = nil
	manual, _ := localEnginesFixture(t, registrar)
	candidate, err := manual.ProbeExecutable(t.Context(), "codex", "/manual/bin/codex")
	if err != nil || !candidate.Usable() || localRow(t, manual, "codex").State != LocalEngineAvailable {
		t.Fatalf("manual probe: %+v %v", candidate, err)
	}
}

func TestLocalEnginesRequireCodexAccountDirectoryAndCloseAdmission(t *testing.T) {
	t.Parallel()
	registrar := &localRegistrar{}
	store, err := productstore.Open(t.Context(), filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := NewLocalEnginesService(t.Context(), store, LocalEnginesOptions{
		Detect: func(context.Context) []hub.LocalEngineCandidate {
			found := localCandidates()
			found[0].ConfigDirectory = ""
			return found
		},
		Probe:    func(context.Context, string, string) hub.LocalEngineCandidate { return hub.LocalEngineCandidate{} },
		Register: registrar.register, Supported: []string{"codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	if err = service.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = service.Enable(t.Context(), 1, "codex"); err == nil || len(registrar.calls) != 0 {
		t.Fatalf("codex without its local account directory enabled: %v", err)
	}
	if err = service.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = service.Detect(t.Context()); !errors.Is(err, storage.ErrClosed) {
		t.Fatalf("closed service admitted detection: %v", err)
	}
	if _, err = NewLocalEnginesService(t.Context(), store, LocalEnginesOptions{}); err == nil {
		t.Fatal("service without detection/registration accepted")
	}
}

func TestLocalEnginesEnableClaudeAndPiWithTheirOwnConfigDirectories(t *testing.T) {
	t.Parallel()
	registrar := &localRegistrar{}
	store, err := productstore.Open(t.Context(), filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	found := []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Problem: "未找到"},
		{Vendor: "claude", Name: "Claude Code", Command: "/opt/claude", Version: "2.1.325 (Claude Code)", Path: "/opt:/usr/bin"},
		{Vendor: "pi", Name: "Pi", Command: "/opt/pi", Version: "1.5.2", Path: "/opt:/opt/node/bin:/usr/bin", ConfigDirectory: "/home/u/.pi/agent"},
	}
	service, err := NewLocalEnginesService(t.Context(), store, LocalEnginesOptions{
		Detect: func(context.Context) []hub.LocalEngineCandidate {
			return append([]hub.LocalEngineCandidate(nil), found...)
		},
		Probe:    func(context.Context, string, string) hub.LocalEngineCandidate { return hub.LocalEngineCandidate{} },
		Register: registrar.register, Supported: []string{"codex", "claude", "pi"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	if err = service.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	for _, vendor := range []string{"claude", "pi"} {
		if row := localRow(t, service, vendor); row.State != LocalEngineAvailable || !row.Supported {
			t.Fatalf("%s must be offered, not shown as coming soon: %+v", vendor, row)
		}
	}
	// Claude without its own ~/.claude would run without the user's login.
	if err = service.Enable(t.Context(), 1, "claude"); err == nil || len(registrar.calls) != 0 {
		t.Fatalf("Claude without its local configuration directory enabled: %v", err)
	}
	found[1].ConfigDirectory = "/home/u/.claude"
	if err = service.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = service.Enable(t.Context(), 1, "claude"); err != nil {
		t.Fatal(err)
	}
	if err = service.Enable(t.Context(), 2, "pi"); err != nil {
		t.Fatal(err)
	}
	if len(registrar.calls) != 2 || registrar.calls[0].Transport != "stream-json" || registrar.calls[0].ConfigDirectory != "/home/u/.claude" ||
		registrar.calls[1].Transport != "rpc" || registrar.calls[1].ConfigDirectory != "/home/u/.pi/agent" || registrar.calls[1].Path != found[2].Path {
		t.Fatalf("registered choices: %+v", registrar.calls)
	}
	if targets := service.Targets(); len(targets) != 2 || targets[0].EngineID != "claude" || targets[1].EngineID != "pi" {
		t.Fatalf("live targets: %+v", targets)
	}
	committed, err := store.LocalEngines(t.Context())
	if err != nil || committed.Revision != 3 || len(committed.Engines) != 2 {
		t.Fatalf("committed: %+v %v", committed, err)
	}
	if err = service.Disable(t.Context(), 3, "claude"); err != nil {
		t.Fatal(err)
	}
	if targets := service.Targets(); len(targets) != 1 || targets[0].EngineID != "pi" || localRow(t, service, "claude").State != LocalEngineAvailable {
		t.Fatalf("disabling Claude must leave only Pi: %+v", targets)
	}
}

func TestLocalEngineDisclosureMatchesWhatEachVendorStarts(t *testing.T) {
	t.Parallel()
	candidate := hub.LocalEngineCandidate{Command: "/opt/cli", Version: "1", Path: "/opt:/usr/bin"}
	for vendor, want := range map[string][]string{
		"codex":  {"/home/u/.codex", "默认策略：只有工作区可写、网络关闭"},
		"claude": {"以你的用户目录运行", "/home/u/.claude", "允许/拒绝规则先生效", "审批卡", "安全模式", "hooks"},
		"pi":     {"/home/u/.pi/agent", "API Key 环境变量不会带入", "bash、编辑或写文件", "读取和搜索直接执行"},
	} {
		candidate.Vendor, candidate.Name = vendor, hub.LocalEngineName(vendor)
		candidate.ConfigDirectory = map[string]string{"codex": "/home/u/.codex", "claude": "/home/u/.claude", "pi": "/home/u/.pi/agent"}[vendor]
		text := strings.Join(LocalEngineDisclosure(candidate), "\n")
		for _, fact := range want {
			if !strings.Contains(text, fact) {
				t.Fatalf("%s disclosure lacks %q:\n%s", vendor, fact, text)
			}
		}
		if vendor != "codex" && strings.Contains(text, "默认策略") {
			t.Fatalf("%s disclosure claims the Codex native policy:\n%s", vendor, text)
		}
	}
}

func TestLocalEnginesSaveModelsExposesConcreteTargetsLive(t *testing.T) {
	t.Parallel()
	registrar := &localRegistrar{}
	store, err := productstore.Open(t.Context(), filepath.Join(t.TempDir(), "product"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	service, err := NewLocalEnginesService(t.Context(), store, LocalEnginesOptions{
		Detect:    func(context.Context) []hub.LocalEngineCandidate { return localCandidates() },
		Probe:     func(context.Context, string, string) hub.LocalEngineCandidate { return hub.LocalEngineCandidate{} },
		Register:  registrar.register,
		Supported: []string{"codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = service.Close(context.Background()) })
	if err = service.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err = service.Enable(t.Context(), 1, "codex"); err != nil {
		t.Fatal(err)
	}
	if err = service.SaveModels(t.Context(), 1, "codex", []string{"o3"}); !errors.Is(err, hub.ErrLocalEnginesConflict) {
		t.Fatalf("stale revision accepted: %v", err)
	}
	if err = service.SaveModels(t.Context(), 2, "codex", []string{"engine-default"}); err == nil {
		t.Fatal("reserved engine-default model accepted")
	}
	if err = service.SaveModels(t.Context(), 2, "codex", []string{" gpt-5.4 ", "o3", "gpt-5.4", ""}); err != nil {
		t.Fatal(err)
	}
	targets := service.Targets()
	if len(targets) != 3 || targets[0].ModelID != "engine-default" || targets[1].ModelID != "gpt-5.4" || targets[2].ModelID != "o3" {
		t.Fatalf("unexpected concrete local targets: %+v", targets)
	}
	for _, target := range targets {
		if !hub.IsLocalEngineTarget(target) || target.EngineID != "codex" {
			t.Fatalf("concrete target lost local engine identity: %+v", target)
		}
	}
	// Reload from store: concrete models persist across restarts.
	reopened, err := NewLocalEnginesService(t.Context(), store, LocalEnginesOptions{
		Detect:    func(context.Context) []hub.LocalEngineCandidate { return localCandidates() },
		Probe:     func(context.Context, string, string) hub.LocalEngineCandidate { return hub.LocalEngineCandidate{} },
		Register:  registrar.register,
		Supported: []string{"codex"},
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close(context.Background()) })
	if got := reopened.Targets(); len(got) != 3 || got[1].ModelID != "gpt-5.4" || got[2].ModelID != "o3" {
		t.Fatalf("reopened targets lost saved models: %+v", got)
	}
}
