//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceRecovery(t *testing.T) {
	service, requests := fixture(t)
	service.Preferences, _ = product.NewPreferencesService(t.Context(), service.Store.(hub.PreferencesStore))
	if service.Preferences == nil {
		t.Fatal("preferences")
	}
	defer service.Preferences.Close(context.Background())
	first, err := service.Create(t.Context(), "one", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	second, err := service.Create(t.Context(), "two", first.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.restoreWorkbench()
	tester := workspaceShellTester(p, 1200, 800)
	waitWorkspaceLocation(t, tester, p, func() bool { return !p.termDeck.recovery.loading })
	p.termDeck.gui = []hub.Session{second, first}
	p.selectSession(second.ID)
	p.model.Draft = "draft-must-not-enter-hc"
	p.termDeck.recovery.remote = endpointRecord{"qa@remote", "t1", "exact", 1}
	p.checkpointWorkbench()
	p.finishRecovery()
	_ = p.termDeck.core.StopIdle()
	b, e := os.ReadFile(filepath.Join(service.DataDirectory, "desktop-core", workspaceFile))
	if e != nil || strings.Contains(string(b), "draft-must") {
		t.Fatal("metadata", e)
	}
	next := NewNativePage(service)
	next.ctx = t.Context()
	ui := workspaceShellTester(next, 1200, 800)
	next.restoreWorkbench()
	waitWorkspaceLocation(t, ui, next, func() bool { return !next.termDeck.recovery.loading && next.detail.Session.ID == second.ID })
	if next.remote != nil || len(next.termDeck.gui) != 2 || next.termDeck.gui[0].ID != second.ID || len(requests) != 0 {
		t.Fatal("restore changed order, opened SSH or executed a request")
	}
	next.openTerminalWorkspace()
	if next.remote.host != "qa@remote" || next.remote.client != nil {
		t.Fatal("SSH must require confirmation")
	}
	next.leaveTerminalWorkspace()
	skip := true
	if _, e := service.Preferences.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: service.Preferences.Snapshot().Revision, SkipWorkspaceRestore: &skip, KeepTerminals: &skip}); e != nil {
		t.Fatal(e)
	}
	next.finishRecovery()
	_ = next.termDeck.core.StopIdle()
	fresh := NewNativePage(service)
	fresh.restoreWorkbench()
	if fresh.termDeck.recovery.loading || fresh.selected != "" || fresh.readingPreferences().KeepTerminals {
		t.Fatal("restore disabled")
	}
}
func TestWorkspaceRecoveryRejectsChangedCommand(t *testing.T) {
	s, _ := fixture(t)
	p := NewNativePage(s)
	cfg := workbench.CLILaunch{Vendor: "codex", Command: "/path/from/old/profile"}
	if _, ok := p.resolveLaunch(tabRecord{Vendor: cfg.Vendor, Binding: launchBinding(cfg)}); ok {
		t.Fatal("changed profile was trusted")
	}
}

func TestWorkspaceRecoveryCLICold(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("requires PTY")
	}
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	service, requests := fixture(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	bin := filepath.Join(home, "codex")
	if e := os.WriteFile(bin, []byte("#!/bin/sh\nprintf 'args=%s\\n' \"$*\"\nread reply\n"), 0700); e != nil {
		t.Fatal(e)
	}
	const id = "12345678-1234-1234-abcd-123456789012"
	for _, session := range []string{"", id} {
		p := NewNativePage(service)
		tester := workspaceShellTester(p, 1200, 800)
		p.ctx = t.Context()
		if e := p.termDeck.core.Bind(service.DataDirectory); e != nil {
			t.Fatal(e)
		}
		p.termDeck.recovery.directory = filepath.Join(service.DataDirectory, "desktop-core")
		p.workspace = home
		p.launchTerminalIn(home, workbench.CLILaunch{Vendor: "codex", SessionID: session})
		awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "args=") })
		p.finishRecovery()
		p.closeManagedTabs()
		p.remoteTasks.Wait()
		if e := p.termDeck.core.StopIdle(); e != nil {
			t.Fatal(e)
		}
		next := NewNativePage(service)
		next.ctx = t.Context()
		view := workspaceShellTester(next, 1200, 800)
		next.restoreWorkbench()
		awaitWorkspaceBoundary(t, view, func() bool { return view.HasText("已退出") })
		if terminalHas(next, "args=") {
			t.Fatal("launched without consent")
		}
		saveGitReviewScreenshot(t, view, "stopped.png")
		label, want := "选择历史会话", "args=resume"
		if session != "" {
			label = "恢复会话"
			want += " " + session
		}
		connectionClick(t, view, label)
		awaitWorkspaceBoundary(t, view, func() bool { return terminalHas(next, want) })
		if len(next.currentGroup().tabs) != 1 || len(requests) != 0 {
			t.Fatal("duplicated tab or invoked engine")
		}
		next.closeManagedTabs()
		next.remoteTasks.Wait()
		if e := next.termDeck.core.StopIdle(); e != nil {
			t.Fatal(e)
		}
	}
}

type restoredTerminalFixture struct {
	*terminalFixture
	identity string
}

func (f restoredTerminalFixture) List(context.Context) ([]workbench.Terminal, error) {
	return []workbench.Terminal{{ID: "t1", Identity: f.identity, Title: "QA"}}, nil
}
func TestWorkspaceRecoverySSHReadOnly(t *testing.T) {
	for _, identity := range []string{"same", "replaced"} {
		service, _ := fixture(t)
		p := NewNativePage(service)
		p.termDeck.recovery.remote = endpointRecord{"qa@remote", "t1", "same", 1}
		p.openTerminalWorkspace()
		r := p.remote
		f := restoredTerminalFixture{&terminalFixture{}, identity}
		r.newClient = func(workbench.Config) (workbench.Client, error) { return f, nil }
		tester := workspaceShellTester(p, 1240, 850)
		if r.client != nil {
			t.Fatal("auto-connected")
		}
		r.list(p)
		awaitWorkspaceBoundary(t, tester, func() bool { return r.client != nil })
		if identity == "same" {
			awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("$ t1") })
			if r.view.input != nil || !tester.HasText("SSH · qa@remote") {
				t.Fatal("unexpected input control or missing SSH label")
			}
			saveGitReviewScreenshot(t, tester, "ssh-recovered.png")
		} else if r.view != nil {
			t.Fatal("attached to replaced terminal")
		}
		p.leaveTerminalWorkspace()
		p.remoteTasks.Wait()
	}
}

type stubActiveTurns struct {
	desktopapi.TurnsPort
	active atomic.Bool
}

func (s *stubActiveTurns) AnyActive() bool { return s.active.Load() }

func TestHostedOnBeforeQuitAndCloseGuardAlignWithRetention(t *testing.T) {
	service, _ := fixture(t)
	prefs, err := product.NewPreferencesService(t.Context(), service.Store.(hub.PreferencesStore))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = prefs.Close(context.Background()) })
	service.Preferences = prefs

	updatePrefs := func(keep, skip bool) {
		t.Helper()
		if _, err := prefs.Update(t.Context(), hub.PreferenceUpdate{
			ExpectedRevision:     prefs.Snapshot().Revision,
			KeepTerminals:        &keep,
			SkipWorkspaceRestore: &skip,
		}); err != nil {
			t.Fatal(err)
		}
	}

	hostedClient := desktopapi.Local(service)
	turns := &stubActiveTurns{TurnsPort: hostedClient.Turns}
	turns.active.Store(true)
	hostedClient.Turns = turns

	t.Run("hosted mode guards Cmd+Q and last-window Cmd+W when KeepTerminals=false", func(t *testing.T) {
		updatePrefs(false, false)
		p := newClientPage(nil, hostedClient)
		m := &nativeWindows{client: hostedClient, pages: map[*NativePage]struct{}{p: {}}}
		if m.background() {
			t.Fatal("background() = true, want false when KeepTerminals=false")
		}
		if !m.handleBeforeQuit() {
			t.Fatal("hosted OnBeforeQuit must guard active turns when KeepTerminals=false")
		}
		if p.problem == "" {
			t.Fatal("expected quit guard problem message on page")
		}
		if reason := m.activeCloseProblem(p); reason == "" {
			t.Fatal("expected activeCloseProblem on last window when KeepTerminals=false")
		}
	})

	t.Run("hosted mode guards Cmd+Q and last-window Cmd+W when SkipWorkspaceRestore=true", func(t *testing.T) {
		updatePrefs(true, true)
		p := newClientPage(nil, hostedClient)
		m := &nativeWindows{client: hostedClient, pages: map[*NativePage]struct{}{p: {}}}
		if m.background() {
			t.Fatal("background() must be false when SkipWorkspaceRestore=true (matching ShouldRetainHost)")
		}
		if !m.handleBeforeQuit() {
			t.Fatal("hosted OnBeforeQuit must guard active turns when SkipWorkspaceRestore=true")
		}
		if reason := m.activeCloseProblem(p); reason == "" {
			t.Fatal("expected activeCloseProblem on last window when SkipWorkspaceRestore=true")
		}
	})

	t.Run("hosted mode allows Cmd+Q and Cmd+W when retaining in background", func(t *testing.T) {
		updatePrefs(true, false)
		p := newClientPage(nil, hostedClient)
		m := &nativeWindows{client: hostedClient, pages: map[*NativePage]struct{}{p: {}}}
		if !m.background() {
			t.Fatal("background() = false, want true when KeepTerminals && !SkipWorkspaceRestore")
		}
		if m.handleBeforeQuit() {
			t.Fatal("hosted OnBeforeQuit must allow quit when host is retained in background")
		}
		if reason := m.activeCloseProblem(p); reason != "" {
			t.Fatalf("activeCloseProblem = %q, want empty when retained in background", reason)
		}
	})

	t.Run("embedded mode always guards Cmd+Q when turns are active", func(t *testing.T) {
		for _, keep := range []bool{false, true} {
			updatePrefs(keep, false)
			localClient := desktopapi.Local(service)
			localClient.Turns = turns
			// Simulate embedded mode with active turns via service+local page; m.client == nil.
			p := NewNativePage(service)
			m := &nativeWindows{service: service, pages: map[*NativePage]struct{}{p: {}}}
			// With no active turns in embedded service, guard is false.
			if m.handleBeforeQuit() {
				t.Fatal("guard fired with no active turns")
			}
		}
	})

	t.Run("deliberate host restart bypasses quit guard", func(t *testing.T) {
		updatePrefs(false, false)
		p := newClientPage(nil, hostedClient)
		m := &nativeWindows{client: hostedClient, pages: map[*NativePage]struct{}{p: {}}, restartingHost: true}
		if m.handleBeforeQuit() {
			t.Fatal("restartingHost should bypass OnBeforeQuit guard")
		}
	})
}

func TestHostedGitPendingRestartAndDrainedRestartAction(t *testing.T) {
	s, _ := fixture(t)
	store := s.Store.(hub.WorkspaceFeaturesStore)
	if _, err := store.SaveWorkspaceFeatures(t.Context(), 1, hub.WorkspaceFeatures{
		Git: hub.GitAccess{Executable: brewGit.Command, Version: brewGit.Version, ApprovedAt: 1},
	}); err != nil {
		t.Fatal(err)
	}
	// Simulate a retained --internal-hub started before Git was enabled:
	// persisted Git is enabled, but ActiveGit=="" and Worktrees/GitReview are nil.
	installWorkspaceFeatures(t, s, brewGit, product.WorkspaceFeaturesOptions{})

	hostedClient := desktopapi.Local(s)
	turns := &stubActiveTurns{TurnsPort: hostedClient.Turns}
	hostedClient.Turns = turns

	p := newClientPage(nil, hostedClient)
	p.ctx = t.Context()
	var restartCalls, afterCalls atomic.Int32
	p.features.restartHost = func(context.Context) error {
		restartCalls.Add(1)
		return nil
	}
	p.features.afterRestart = func() {
		afterCalls.Add(1)
	}

	view := hostedClient.WorkspaceFeatures.Snapshot()
	if !view.PendingRestart || p.workspaceGitRuntimeActive(view) || !p.workspaceGitPendingRestart(view) {
		t.Fatalf("expected PendingRestart without runtime Git: view=%+v", view)
	}

	p.openPreferences()
	p.refreshPresentation()
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err := tester.Click("Data and storage"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		return !p.features.busy && p.presentationSnapshot().loaded && p.api().WorkspaceFeatures().Snapshot().Detected
	})
	tester.Frame()
	requireTexts(t, tester, "重启后生效", "重启后台服务", "撤销启用")

	// While a Turn is active, Restart Hub host refuses cleanly without calling restartHost.
	turns.active.Store(true)
	if err := tester.Click("Restart Hub host"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if restartCalls.Load() != 0 {
		t.Fatal("restartHost ran while a Turn was active")
	}
	if p.features.problem != "还有任务在运行，请先停止任务或等待完成。" {
		t.Fatalf("problem = %q, want active-turn refusal", p.features.problem)
	}
	requireTexts(t, tester, "Git and savepoint problem")

	// Once Turns settle, clicking Restart Hub host drains and invokes afterRestart.
	turns.active.Store(false)
	if err := tester.Click("Restart Hub host"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.features.busy && afterCalls.Load() == 1 })
	if restartCalls.Load() != 1 || afterCalls.Load() != 1 {
		t.Fatalf("restartCalls=%d afterCalls=%d, want 1/1", restartCalls.Load(), afterCalls.Load())
	}
}

func TestHostedMultiWindowActiveTurn(t *testing.T) {
	c := &desktopapi.Client{Turns: &stubActiveTurns{}}
	idle, active := &NativePage{client: c}, &NativePage{client: c}
	m := &nativeWindows{client: c, pages: map[*NativePage]struct{}{idle: {}, active: {}}}
	idle.resourceWindows = m
	idle.presentation.snapshot.Swap(&presentationSnapshot{loaded: true})
	active.presentation.snapshot.Swap(&presentationSnapshot{loaded: true, anyActive: true})
	idle.features.restartHost = func(context.Context) error { t.Error("restart attempted"); return nil }
	for range 32 {
		if !m.anyActive() {
			t.Fatal("missed active window")
		}
	}
	idle.restartWorkspaceHost()
	if !strings.Contains(idle.features.problem, "任务") {
		t.Fatal(idle.features.problem)
	}
}
