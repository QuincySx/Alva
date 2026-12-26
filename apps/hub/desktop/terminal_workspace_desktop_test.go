//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

type terminalFixture struct {
	delayList  bool
	viewers    atomic.Int32
	sent       chan string
	controls   atomic.Int32
	blockClose chan struct{}
	offline    chan struct{}
}

func (f *terminalFixture) List(ctx context.Context) ([]workbench.Terminal, error) {
	if f.delayList {
		<-ctx.Done()
	}
	return []workbench.Terminal{
		{ID: "alpha", Title: "Codex · checkout", Status: "blocked"},
		{ID: "beta", Title: "Alva · tests", Status: "working"},
	}, nil
}
func (f *terminalFixture) Watch(ctx context.Context, target workbench.Terminal, emit func(workbench.Screen)) error {
	defer f.viewers.Add(-1)
	if f.viewers.Add(1) != 1 {
		return errors.New("overlapping viewers")
	}
	emit(workbench.Screen{Lines: []string{"$ " + target.ID, "", "  2 files changed", "  ✓  go test ./apps/hub/...", "", "  Run integration tests?", "", "  › 1. Yes", "    2. No", ""}, CursorX: 2, CursorY: 7, CursorVisible: true})
	select {
	case <-ctx.Done():
		emit(workbench.Screen{Lines: []string{"late screen"}})
		return ctx.Err()
	case <-f.offline:
		return errors.New("连接已断开")
	}
}
func (f *terminalFixture) Control(ctx context.Context, target workbench.Terminal, input <-chan []byte, onReady func()) error {
	if f.controls.Add(1) != 1 {
		return errors.New("overlapping writers")
	}
	defer f.controls.Add(-1)
	if onReady != nil {
		onReady()
	}
	for {
		select {
		case data := <-input:
			f.sent <- string(data)
		case <-ctx.Done():
			if f.blockClose != nil {
				<-f.blockClose
			}
			return ctx.Err()
		}
	}
}

func (f *terminalFixture) expect(t *testing.T, tester *ui.Tester, want string) {
	t.Helper()
	var got string
	awaitWorkspaceBoundary(t, tester, func() bool {
		for len(f.sent) > 0 {
			got += <-f.sent
		}
		return len(got) >= len(want)
	})
	if got != want {
		t.Fatalf("sent %q, want %q", got, want)
	}
}

func TestTerminalWorkspaceConnectionAndInput(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	p.model.Draft = "保留在本地"
	tester := workspaceShellTester(p, 960, 680)
	if err := workspaceTestWorkbenchMenu(tester, "连接 herdr…"); err != nil {
		t.Fatal(err)
	}
	r := p.remote
	if r == nil || r.client != nil || r.listCancel != nil || r.view != nil {
		t.Fatal("menu should only show the connection form")
	}
	t.Cleanup(func() { p.leaveTerminalWorkspace(); p.remoteTasks.Wait() })
	f := &terminalFixture{sent: make(chan string, 64), offline: make(chan struct{})}
	var config workbench.Config
	r.newClient = func(cfg workbench.Config) (workbench.Client, error) { config = cfg; return f, nil }
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatalf("click %q: %v", label, err)
		}
		tester.Frame()
	}
	shot := func(name string) {
		if dir := os.Getenv("ALVA_HERDR_AUDIT_DIR"); dir != "" {
			saveADEAuditShot(t, dir, tester, name)
		}
	}
	click("远程 SSH")
	click("herdr-core")
	backend, backendOK := tester.AccessByRole(ui.RoleRadioGroup, "服务")
	if !backendOK {
		backend, backendOK = tester.AccessByRole(ui.RoleGroup, "服务")
	}
	if !backendOK {
		backend, backendOK = tester.AccessByRole(ui.RoleTabList, "服务")
	}
	if config.Backend != "" || !backendOK || !strings.Contains(backend.Description, "herdr-core") {
		t.Fatalf("missing explicit herdr-core consent tooltip before connecting: backend=%q found=%v role=%v desc=%q", config.Backend, backendOK, backend.Role, backend.Description)
	}
	r.list(p)
	if config.Backend != "" {
		t.Fatal("blank SSH address fell back to local")
	}
	developerTesterEdit(t, tester, "SSH 主机", "dev@studio")
	shot("connect.png")
	click("连接并读取终端列表")
	awaitWorkspaceBoundary(t, tester, func() bool { return r.client != nil })
	if config.Host != "dev@studio" || config.Backend != "hc" || r.view != nil || f.viewers.Load() != 0 {
		t.Fatal(config, r.problem)
	}
	click("查看终端 alpha")
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("$ alpha") })
	if !tester.HasText("只读") {
		t.Fatal("observation must start read-only")
	}
	shot("readonly.png")
	tester.Type("must not send")
	if f.controls.Load() != 0 || len(f.sent) != 0 {
		t.Fatal("unauthorized write")
	}
	click("开启输入")
	click("$ alpha")
	if _, ok := tester.TextCaret(); !ok || !tester.Focused("终端画面") {
		t.Fatal("terminal did not take focus or enable IME")
	}
	tester.Compose("ce shi", 6)
	tester.Key(0, ui.KeySpace)
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if r.view.preedit != "ce shi" || len(f.sent) > 0 {
		t.Fatal("IME candidates must stay local")
	}
	tester.SetDark(true)
	shot("input.png")
	tester.Type("测试")
	tester.TypeKey(0, ui.KeySpace, " ")
	tester.TypeKey(ui.Shift, ui.Key1, "!")
	tester.Type(" 世界。")
	tester.Key(ui.Super, ui.KeyC)
	f.expect(t, tester, "测试 ! 世界。")
	for _, key := range []ui.Key{ui.KeyEnter, ui.KeyEscape, ui.KeyBackspace, ui.KeyTab, ui.KeyLeft, ui.KeyHome, ui.KeyEnd, ui.KeyDelete} {
		tester.Key(0, key)
	}
	tester.Key(ui.Shift, ui.KeyTab)
	tester.Key(ui.Ctrl, ui.KeyC)
	tester.Key(ui.Ctrl, ui.KeyA)
	f.expect(t, tester, "\r\x1b\x7f\t\x1b[D\x1b[H\x1b[F\x1b[3~\x1b[Z\x03\x01")
	click("切换方向键模式")
	if !r.view.applicationCursor || !tester.Focused("终端画面") {
		t.Fatal("manual mode unavailable on a text snapshot")
	}
	tester.Key(0, ui.KeyDown)
	f.expect(t, tester, "\x1bOB")
	tester.SetClipboard("换行\n文本")
	tester.Command("paste")
	if r.view.problem == "" || r.view.input != nil {
		t.Fatal("unsafe paste must return to read-only")
	}
	tester.Key(0, ui.KeyEnter)
	awaitWorkspaceBoundary(t, tester, func() bool { return r.view.closing == nil })
	click("开启输入")
	r.view.screen.BracketedPaste = true
	tester.Key(ui.Super, ui.KeyV)
	f.expect(t, tester, "\x1b[200~换行\n文本\x1b[201~")
	tester.SetFocused(false)
	tester.Frame()
	if _, ok := tester.TextCaret(); ok || r.view.input != nil || r.view.applicationCursor {
		t.Fatal("blur retained control")
	}
	tester.SetFocused(true)
	awaitWorkspaceBoundary(t, tester, func() bool { return r.view.closing == nil })
	tester.Type("not restored")
	click("开启输入")
	old := r.view
	click("查看终端 beta")
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("$ beta") })
	if r.view.input != nil || old.ctx.Err() == nil || tester.HasText("late screen") {
		t.Fatal("switch reused the previous viewer")
	}
	click("开启输入")
	close(f.offline)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("已断开") && r.view.input == nil })
	if !tester.HasText("$ beta") {
		t.Fatal("disconnected view lost its last screen")
	}
	click("本地工作台")
	p.remoteTasks.Wait()
	if p.remote != nil || p.model.Draft != "保留在本地" || !tester.HasText("本地工作台") || f.viewers.Load() != 0 || f.controls.Load() != 0 || len(f.sent) != 0 || len(requests) != 0 {
		t.Fatal("leaked viewer, sent input again or changed the Hub")
	}
}

func TestTerminalWorkspaceCancelLateList(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.openTerminalWorkspace()
	r := p.remote
	r.newClient = func(cfg workbench.Config) (workbench.Client, error) {
		if cfg.Host != "" || cfg.Backend != "herdr" {
			t.Fatal(cfg)
		}
		return &terminalFixture{delayList: true}, nil
	}
	r.list(p)
	p.closeFocusedResourceOrWindow()
	p.remoteTasks.Wait()
	p.drainUpdates()
	if p.remote != nil || r.client != nil || len(r.terminals) != 0 {
		t.Fatal("canceled listing restored the workbench")
	}
}

func TestTerminalWorkspaceControlDrainAndShortcuts(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.openTerminalWorkspace()
	f := &terminalFixture{sent: make(chan string, 16), blockClose: make(chan struct{})}
	t.Cleanup(func() { p.leaveTerminalWorkspace(); p.remoteTasks.Wait() })
	release := sync.OnceFunc(func() { close(f.blockClose) })
	defer release()
	r := p.remote
	r.client, r.backend = f, 1
	r.terminals = []workbench.Terminal{{ID: "alpha"}}
	r.watch(p, r.terminals[0])
	v := r.view
	tester := workspaceShellTester(p, 960, 680)
	awaitWorkspaceBoundary(t, tester, func() bool { return v.screen != nil })
	v.screen.Renderer, v.screen.ApplicationCursor = "libghostty-vt", true
	v.enableInput(p)
	first := v.input
	tester.Frame()
	if _, ok := tester.Find("切换方向键模式"); ok {
		t.Fatal("hc should use the decoded application mode")
	}
	tester.Key(0, ui.KeyDown)
	f.expect(t, tester, "\x1bOB")
	tester.Compose("zhong", 5)
	p.releaseTerminalInput()
	v.enableInput(p)
	if v.closing != first || v.input != nil || v.preedit != "" {
		t.Fatal("enabled while control was still closing")
	}
	release()
	awaitWorkspaceBoundary(t, tester, func() bool { return v.closing == nil })
	v.enableInput(p)
	tester.Frame()
	if v.input == nil || v.input == first || v.handleInput(p, first, ui.Services{}, ui.InputEvent{Kind: ui.InputText, Text: "stale"}) {
		t.Fatal("reused retired keyboard")
	}
	tester.Type("fresh")
	f.expect(t, tester, "fresh")
	tester.Key(ui.Cmd, ui.KeyW)
	tester.Frame()
	if p.remote != nil || v.input != nil || v.ctx.Err() == nil {
		t.Fatal("local window shortcut intercepted")
	}
}

func TestTerminalWorkspaceCloseDuringWatch(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.openTerminalWorkspace()
	f := &terminalFixture{}
	r := p.remote
	r.client = f
	r.watch(p, workbench.Terminal{ID: "alpha"})
	v := r.view
	p.leaveTerminalWorkspace()
	p.remoteTasks.Wait()
	p.drainUpdates()
	if f.viewers.Load() != 0 || v.ctx.Err() == nil || r.view != nil {
		t.Fatal("observer left behind")
	}
}

func TestTerminalWorkspaceNarrowScrollAndDirectInput(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.openTerminalWorkspace()
	t.Cleanup(func() { p.leaveTerminalWorkspace(); p.remoteTasks.Wait() })
	r := p.remote
	r.client = &terminalFixture{}
	r.terminals = []workbench.Terminal{{ID: "w1:p1", Title: "Shell", Status: "unknown"}}
	r.watch(p, r.terminals[0])
	v := r.view
	tester := workspaceShellTester(p, 760, 560)
	awaitWorkspaceBoundary(t, tester, func() bool { return v.screen != nil })
	if !tester.HasText("w1:p1") || tester.HasText("unknown · w1:p1") {
		t.Fatal("ambiguous terminal label")
	}
	v.enableInput(p)
	v.screen = &workbench.Screen{Lines: make([]string, 72)}
	v.screen.Lines[0] = strings.Repeat("1234567890", 20)
	tester.Frame()
	screen, ok := tester.Find("终端画面")
	if !ok || screen.H < 400 || screen.W <= 0 {
		t.Fatalf("missing viewport %v", screen)
	}
	for _, label := range []string{"发送 Escape", "发送 Enter", "终端输入", "仅输入", "发送并回车"} {
		if _, ok := tester.Find(label); ok {
			t.Fatal("obsolete terminal input control", label)
		}
	}
	for _, label := range []string{"切换方向键模式", "恢复只读", "停止查看"} {
		button, ok := tester.Find(label)
		if !ok || button.W <= 0 || button.H <= 0 || button.X < screen.X || button.X+button.W > 760 || button.Y+button.H > screen.Y {
			t.Fatalf("%s clipped at %v (terminal %v)", label, button, screen)
		}
	}
	tester.Scroll(screen.X+screen.W/2, screen.Y+screen.H/2, 120, 120)
	tester.Frame()
	if v.scroll.X <= 0 || v.scroll.Y <= 0 {
		t.Fatalf("large terminal didn't pan in both directions: %v", v.scroll)
	}
	v.screen.CursorX, v.screen.CursorY, v.screen.CursorVisible = 178, 60, true
	v.follow = true
	tester.Frame()
	if caret, ok := tester.TextCaret(); !ok || caret.X < screen.X || caret.X+caret.W > screen.X+screen.W || caret.Y < screen.Y || caret.Y+caret.H > screen.Y+screen.H {
		t.Fatalf("moving caret %v not in view %v, scroll %v", caret, screen, v.scroll)
	}
}

func TestSSHReattachRestoresGridWithoutControl(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.openTerminalWorkspace()
	r := p.remote
	f := &terminalFixture{offline: make(chan struct{}), sent: make(chan string, 1)}
	r.location, r.host, r.backend, r.client = 1, "sample", 1, f
	tester := workspaceShellTester(p, 1200, 850)
	defer func() { p.leaveTerminalWorkspace(); p.remoteTasks.Wait() }()
	target := workbench.Terminal{ID: "alpha", Identity: "instance/7"}
	r.terminals = []workbench.Terminal{target}
	r.watch(p, target)
	original := r.view
	awaitWorkspaceBoundary(t, tester, func() bool { return original.screen != nil })
	original.enableInput(p)
	awaitWorkspaceBoundary(t, tester, func() bool { return f.controls.Load() == 1 })
	f.offline <- struct{}{}
	awaitWorkspaceBoundary(t, tester, func() bool { return original.reconnecting })
	if original.screen == nil || original.input != nil {
		t.Fatal("lost grid or retained grant")
	}
	awaitWorkspaceBoundary(t, tester, func() bool { return r.view != original && !r.view.reconnecting && tester.HasText("$ alpha") })
	if r.view.target != target || r.view.input != nil || f.controls.Load() != 0 || len(f.sent) != 0 {
		t.Fatal("reconnect changed identity or replayed input")
	}
}
