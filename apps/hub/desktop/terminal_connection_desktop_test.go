//go:build desktop

package hubdesktop

import (
	"context"
	"os"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

type pendingTerminalControl struct {
	*terminalFixture
	grant chan struct{}
}

func (f *pendingTerminalControl) Control(ctx context.Context, target workbench.Terminal, input <-chan []byte, onReady func()) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-f.grant:
		return f.terminalFixture.Control(ctx, target, input, onReady)
	}
}

func TestTerminalConnectionLocationAndAccess(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.ctx = t.Context()
	t.Cleanup(func() { p.leaveTerminalWorkspace(); p.remoteTasks.Wait() })
	tester := workspaceShellTester(p, 760, 560)
	if err := workspaceTestWorkbenchMenu(tester, remoteTerminalListLabel); err != nil {
		t.Fatal(err)
	}
	r := p.remote
	if r == nil || r.location != 1 || r.client != nil || r.view != nil || r.listCancel != nil {
		t.Fatal("SSH menu should open the remote form without starting a connection")
	}
	f := &pendingTerminalControl{
		terminalFixture: &terminalFixture{sent: make(chan string, 64), offline: make(chan struct{})},
		grant:           make(chan struct{}),
	}
	var configs []workbench.Config
	r.newClient = func(cfg workbench.Config) (workbench.Client, error) {
		configs = append(configs, cfg)
		return f, nil
	}
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	shot := func(name string) {
		if dir := os.Getenv("ALVA_HERDR_AUDIT_DIR"); dir != "" {
			saveADEAuditShot(t, dir, tester, name+".png")
		}
	}
	shot("ssh-empty-narrow")
	ssh, ok := tester.Find("连接位置")
	if !ok {
		t.Fatal("missing location switch")
	}
	if !tester.HasText("连接远程主机") {
		t.Fatal("missing explicit remote action")
	}
	click("连接远程主机")
	if len(configs) != 0 {
		t.Fatal("blank SSH target attempted a connection")
	}
	const host = "dev@build-runner.eu-central.example.org"
	developerTesterEdit(t, tester, "SSH 主机", host)
	tester.SetDark(true)
	shot("ssh-narrow-dark")
	click("本机")
	if local, ok := tester.Find("连接位置"); !ok || local.Y != ssh.Y {
		t.Fatalf("location switch moved when toggled: %v -> %v", ssh, local)
	}
	tester.SetDark(false)
	shot("local-narrow")
	tester.SetDark(true)
	if !tester.HasText("查看本机终端") || len(configs) != 0 {
		t.Fatal("location changes must only update the form")
	}
	click("查看本机终端")
	awaitWorkspaceBoundary(t, tester, func() bool { return r.client != nil })
	if len(configs) != 1 || configs[0].Host != "" || !tester.HasText("已连接") {
		t.Fatal("local mode must ignore the remote address", configs)
	}
	shot("connected-local-narrow-dark")
	click("查看终端 alpha")
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("$ alpha") })
	shot("local-readonly-narrow-dark")
	click("切换连接")
	click("远程 SSH")
	if r.host != host || len(configs) != 1 || r.client != nil || r.view != nil {
		t.Fatal("switching must retain the form without a live view or implicit reconnect")
	}
	click("连接远程主机")
	awaitWorkspaceBoundary(t, tester, func() bool { return r.client != nil })
	if len(configs) != 2 || configs[1].Host != host || !tester.HasText("远程 SSH") {
		t.Fatal("missing remote connection identity", configs)
	}
	click("查看终端 beta")
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("$ beta") })
	if !tester.HasText("只读") || f.controls.Load() != 0 {
		t.Fatal("the remote view must start read-only")
	}
	tester.SetDark(false)
	click("开启输入")
	if tester.HasText("可输入") || !tester.HasText("正在开启…") {
		t.Fatal("a pending SSH handshake cannot be shown as writable")
	}
	shot("ssh-pending-narrow")
	close(f.grant)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("可输入") && f.controls.Load() == 1 })
	shot("ssh-write-narrow")
	close(f.offline)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("已断开") && r.view.input == nil && f.controls.Load() == 0 })
	shot("ssh-disconnected-narrow")
	f.offline = make(chan struct{})
	click("重新连接")
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("$ beta") && tester.HasText("已连接") })
	if r.view.input != nil || !tester.HasText("只读") || f.controls.Load() != 0 {
		t.Fatal("explicit reconnect must not restore input")
	}
	tester.SetSize(1240, 800)
	shot("ssh-readonly-wide")
	tester.SetDark(true)
	shot("ssh-readonly-wide-dark")
}
