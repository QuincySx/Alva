//go:build desktop

package hubdesktop

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

func TestLocalTerminalRunsShellFromWorkbench(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("local terminal unavailable")
	}
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	t.Setenv("HOME", t.TempDir())
	dir := filepath.Join(t.TempDir(), "project with spaces")
	if err := os.Mkdir(dir, 0700); err != nil {
		t.Fatal(err)
	}
	service, requests := fixture(t)
	p := NewNativePage(service)
	p.workspace, p.model.Draft = dir, "保留草稿"
	tester := workspaceShellTester(p, 960, 680)
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	if err := workspaceTestWorkbenchMenu(tester, "本机终端"); err != nil {
		t.Fatal(err)
	}
	ready := func() bool {
		return activeTestTab(p) != nil && activeTestTab(p).local != nil && activeTestTab(p).view.input != nil && tester.Focused("终端画面")
	}
	awaitWorkspaceBoundary(t, tester, ready)
	v := activeTestTab(p).view
	run := func(command string) {
		tester.Type(command)
		tester.Key(0, ui.KeyEnter)
	}
	run("test -t 0 && printf 'tty-%s\\n' \"${PWD##*/}\"")
	awaitWorkspaceBoundary(t, tester, func() bool {
		return strings.Contains(strings.Join(v.screen.Lines, "\n"), "tty-project with spaces")
	})
	p.releaseTerminalInput()
	awaitWorkspaceBoundary(t, tester, ready)
	run("exit")
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.HasText("已退出") && v.input == nil })
	if err := tester.Click("新建终端"); err != nil {
		t.Fatal(err)
	}
	awaitWorkspaceBoundary(t, tester, ready)
	if activeTestTab(p).view == v || activeTestTab(p).view.target.Identity == v.target.Identity {
		t.Fatal("reused exited shell")
	}
	tab := activeTestTab(p)
	before, _ := tester.Find("终端画面")
	tester.Key(ui.Cmd, ui.KeyW)
	tester.Frame()
	saveGitReviewScreenshot(t, tester, "terminal-close.png")
	dialog, ok := tester.Find("Close terminal dialog")
	after, _ := tester.Find("终端画面")
	if !ok || dialog.X+dialog.W/2 != 480 || dialog.Y+dialog.H/2 != 340 || before != after {
		t.Fatal("close must overlay the window without resizing the terminal", dialog, before, after)
	}
	if !tester.Focused("取消") || !tester.HasText("要结束此终端吗？") || !tester.HasText("正在运行的程序也会终止，未保存的更改可能会丢失。") {
		t.Fatal("confirmation must identify the target and consequences and default to cancel")
	}
	if tester.HasText("Alva Debug") != (buildChannel == "debug") {
		t.Fatal("debug branding must match the build channel")
	}
	tester.Key(0, ui.KeyEnter)
	awaitWorkspaceBoundary(t, tester, ready)
	if activeTestTab(p) != tab || p.currentGroup().confirm != nil {
		t.Fatal("enter must cancel and restore the same terminal")
	}
	tester.Key(ui.Cmd, ui.KeyW)
	tester.Frame()
	connectionClick(t, tester, "结束终端")
	if activeTestTab(p) != nil || p.model.Draft != "保留草稿" || len(requests) != 0 {
		t.Fatal("shell changed conversation state")
	}
	tester.Key(ui.Ctrl, ui.KeyBackquote)
	awaitWorkspaceBoundary(t, tester, ready)
	if err := tester.Click("Close " + activeTestTab(p).tabKey); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	connectionClick(t, tester, "结束终端")
	if activeTestTab(p) != nil {
		t.Fatal("close did not leave local terminal")
	}
}

func TestTerminalCloseDialogDuringSplitSearch(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("local terminal unavailable")
	}
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	t.Setenv("HOME", t.TempDir())
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.workspace = t.TempDir()
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	tester := workspaceShellTester(p, 1120, 660)
	tester.SetDark(true)
	p.openLocalTerminal()
	g := p.currentGroup()
	if g == nil || g.active == nil {
		t.Fatal("no local terminal", p.problem)
	}
	r := g.active
	g.side = 1
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("终端画面") })
	tester.Key(ui.Cmd, ui.KeyF)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("搜索终端") })
	tester.Type("needle")
	tester.Frame()
	// AppKit invokes this directly, even when the modal owns the keyboard.
	p.closeFocusedResourceOrWindow()
	tester.Frame()
	p.closeFocusedResourceOrWindow()
	tester.Frame()
	if g.confirm != r || !tester.Focused("取消") {
		t.Fatal("closing from terminal search must open a single confirmation")
	}
	saveGitReviewScreenshot(t, tester, "terminal-close-split-dark.png")
	tester.Key(0, ui.KeyEscape)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("搜索终端") })
	if g.confirm != nil || g.active != r || r.view.history.query != "needle" {
		t.Fatal("cancel lost the search or terminal")
	}
	tester.Key(0, ui.KeyEscape)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("终端画面") })
	connectionClick(t, tester, "Close "+r.tabKey)
	tester.ClickAt(30, 140)
	awaitWorkspaceBoundary(t, tester, func() bool { return tester.Focused("终端画面") })
	if g.confirm != nil || g.active != r || p.pane != "" {
		t.Fatal("backdrop must cancel without activating the underlying workspace")
	}
}

func activeTestTab(p *NativePage) *terminalWorkspace {
	if g := p.currentGroup(); g != nil {
		return g.active
	}
	return nil
}

func TestNoTerminalBypassWithoutCore(t *testing.T) {
	t.Setenv("HOME", t.TempDir())
	t.Setenv("PATH", t.TempDir())
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.openLocalTerminal()
	if p.remote != nil || activeTestTab(p) != nil || !strings.Contains(p.problem, "herdr-core") {
		t.Fatal("missing hc must fail explicitly", p.problem)
	}
}

func TestCLIExitReturnsToSameShell(t *testing.T) {
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	bin := filepath.Join(home, "codex")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
if test -f attempted; then echo retry-succeeded; exit 0; fi
touch attempted
echo connection-failed >&2
exit 42
`), 0700); err != nil {
		t.Fatal(err)
	}
	svc, _ := fixture(t)
	p := NewNativePage(svc)
	p.workspace = home
	tester := workspaceShellTester(p, 1080, 740)
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	p.launchTerminalIn(home, workbench.CLILaunch{Vendor: "codex"})
	r := activeTestTab(p)
	awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "connection-failed") && tester.Focused("终端画面") })
	saveGitReviewScreenshot(t, tester, "cli-error.png")
	tester.Key(0, ui.KeyUp)
	tester.Key(0, ui.KeyEnter)
	awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "retry-succeeded") })
	tester.Type("printf 'same-shell-%d\\n' 73")
	tester.Key(0, ui.KeyEnter)
	awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "same-shell-73") })
	if activeTestTab(p) != r || len(p.currentGroup().tabs) != 1 || tester.HasText("选择历史会话") || tester.HasText("已退出") || r.view.problem != "" {
		t.Fatal("CLI exit replaced the shell or triggered a GUI notice")
	}
	saveGitReviewScreenshot(t, tester, "cli-retry.png")
}
