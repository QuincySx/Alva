//go:build desktop && darwin && e2e

package hubdesktop

import (
	"bytes"
	"context"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// macOS can suspend display callbacks for an occluded window. MyGo builds
// pending frames during CapturePage, including the frame that makes a
// terminal visible to the renderer. Never activate the window to force it.
func nativeFramePump(t *testing.T, w *mygo.Window) func() {
	next := time.Now().Add(500 * time.Millisecond)
	return func() {
		t.Helper()
		if time.Now().Before(next) {
			return
		}
		if _, err := w.CapturePage(); err != nil {
			t.Fatal(err)
		}
		next = time.Now().Add(500 * time.Millisecond)
	}
}

// Run against a disposable project and CLI home. Never activate the window.
func TestNativeCoreWindow(t *testing.T) {
	out := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if out == "" || os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("explicit native acceptance")
	}
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.ctx = t.Context()
	p.workspace = t.TempDir()
	p.model.Draft = "检查当前工作目录的改动"
	opts := workspaceWindowOptions("darwin")
	opts.Width, opts.Height = 1320, 820
	opts.Hidden = true
	opts.Opacity = .02
	opts.Title = "Alva · workbench QA"
	opts.Content = ui.View(workspaceStaticView(p))
	w := mygo.NewWindow(opts)
	defer w.Destroy()
	p.window = w
	var activated atomic.Bool
	w.OnFocus(func() { activated.Store(true) })
	w.SetIgnoreMouseEvents(true)
	w.ShowInactive()
	onUI := func(f func()) {
		t.Helper()
		done := make(chan struct{})
		w.Update(func() { defer close(done); f() })
		select {
		case <-done:
		case <-time.After(8 * time.Second):
			t.Fatal("UI timeout")
		}
	}
	defer func() { onUI(p.closeManagedTabs); p.remoteTasks.Wait() }()
	check := func(file string, launch workbench.CLILaunch, marker string) {
		t.Helper()
		onUI(func() {
			p.launchTerminal(launch)
			if g := p.currentGroup(); g != nil {
				g.side = 1
			}
		})
		pump := nativeFramePump(t, w)
		for deadline := time.Now().Add(24 * time.Second); time.Now().Before(deadline); {
			pump()
			var ready bool
			var problem string
			onUI(func() {
				problem = p.problem
				if g := p.currentGroup(); g != nil {
					v := g.active.view
					if v.problem != "" {
						problem = v.problem
					}
					if s := v.screen; s != nil {
						ready = s.Renderer == "libghostty-vt" && strings.Contains(strings.ToLower(strings.Join(s.Lines, "\n")), marker)
					}
				}
			})
			if problem != "" {
				t.Fatal(problem)
			}
			if ready {
				time.Sleep(350 * time.Millisecond)
				if w.IsFocused() || activated.Load() || !w.IsVisible() {
					t.Fatal("expected inactive window")
				}
				data, err := w.CapturePage()
				if err != nil {
					t.Fatal(err)
				}
				if err = os.WriteFile(filepath.Join(out, file+".png"), data, 0600); err != nil {
					t.Fatal(err)
				}
				t.Log(file, "libghostty-vt, inactive window", w.Bounds())
				return
			}
			time.Sleep(70 * time.Millisecond)
		}
		t.Fatal("timeout", file)
	}
	check("window-shell", workbench.CLILaunch{}, "%")
	if os.Getenv("ALVA_NATIVE_AGY") == "1" {
		check("window-agy", workbench.CLILaunch{Vendor: "antigravity-cli"}, "antigravity")
	}
	if os.Getenv("ALVA_NATIVE_CODEX") == "1" {
		check("window-codex", workbench.CLILaunch{Vendor: "codex", ConfigDirectory: t.TempDir()}, "welcome to codex")
	}
	if os.Getenv("ALVA_NATIVE_PANES") == "1" {
		onUI(func() { p.splitShell(p.currentGroup(), false) })
		pump := nativeFramePump(t, w)
		for until := time.Now().Add(15 * time.Second); time.Now().Before(until); {
			pump()
			var ready bool
			onUI(func() {
				g := p.currentGroup()
				if len(g.panes) != 2 || g.panes[0].local == g.panes[1].local {
					return
				}
				for _, r := range g.panes {
					if r.view == nil || r.view.screen == nil || r.view.screen.Renderer != "libghostty-vt" || r.view.input != nil {
						return
					}
				}
				ready = strings.Contains(strings.Join(g.active.view.screen.Lines, "\n"), "%")
			})
			if ready {
				time.Sleep(400 * time.Millisecond)
				data, err := w.CapturePage()
				if err != nil {
					t.Fatal(err)
				}
				if w.IsFocused() || activated.Load() {
					t.Fatal("window took focus")
				}
				if err = os.WriteFile(filepath.Join(out, "window-pair.png"), data, 0600); err != nil {
					t.Fatal(err)
				}
				t.Log("two independent live terminals visible without keyboard ownership in inactive window")
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
		t.Fatal("native terminal split timeout")
	}

}

func TestNativeRecoveryWindow(t *testing.T) {
	out := os.Getenv("ALVA_NATIVE_TABS_DIR")
	if out == "" || os.Getenv("ALVA_HC_REAL") != "1" {
		t.Skip("explicit native acceptance")
	}
	s, _ := fixture(t)
	var err error
	s.Preferences, err = product.NewPreferencesService(t.Context(), s.Store.(hub.PreferencesStore))
	if err != nil {
		t.Fatal(err)
	}
	defer s.Preferences.Close(context.Background())
	dir := t.TempDir()
	if e := os.Mkdir(filepath.Join(dir, "nested"), 0700); e != nil {
		t.Fatal(e)
	}
	chat, err := s.Create(t.Context(), "Alva Agent", dir)
	if err != nil {
		t.Fatal(err)
	}
	var identity string
	for i, marker := range []string{"initial-73", "warm-73", "cold-0"} {
		keep := i == 0
		if _, err = s.Preferences.Update(t.Context(), hub.PreferenceUpdate{ExpectedRevision: s.Preferences.Snapshot().Revision, KeepTerminals: &keep}); err != nil {
			t.Fatal(err)
		}
		func() {
			p := NewNativePage(s)
			p.ctx = t.Context()
			opts := workspaceWindowOptions("darwin")
			opts.Width, opts.Height = 1320, 820
			opts.Hidden = true
			opts.Opacity = .02
			opts.Title = "Alva · recovery QA"
			opts.Content = ui.View(workspaceStaticView(p))
			w := mygo.NewWindow(opts)
			p.window = w
			defer w.Destroy()
			var active atomic.Bool
			w.OnFocus(func() { active.Store(true) })
			w.SetIgnoreMouseEvents(true)
			w.ShowInactive()
			onUI := func(f func()) {
				t.Helper()
				done := make(chan struct{})
				w.Update(func() { defer close(done); f() })
				select {
				case <-done:
				case <-time.After(12 * time.Second):
					t.Fatal("UI timeout")
				}
			}
			defer func() {
				onUI(func() {
					p.finishRecovery()
					// A failed phase has no following window to reclaim parked sessions.
					if t.Failed() {
						p.termDeck.core.Park()
					}
					p.closeManagedTabs()
				})
				p.remoteTasks.Wait()
				if e := p.termDeck.core.StopIdle(); e != nil {
					t.Error(e)
				}
			}()
			wait := func(f func() bool) {
				t.Helper()
				pump := nativeFramePump(t, w)
				for until := time.Now().Add(20 * time.Second); time.Now().Before(until); {
					pump()
					var ok bool
					var problem string
					onUI(func() {
						ok = f()
						problem = p.problem
						if r := activeTestTab(p); r != nil && r.view.problem != "" {
							problem = r.view.problem
						}
					})
					if problem != "" {
						t.Fatal(marker, problem)
					}
					if ok {
						return
					}
					time.Sleep(50 * time.Millisecond)
				}
				t.Fatal(marker, "timeout")
			}
			onUI(p.restoreWorkbench)
			wait(func() bool { return !p.termDeck.recovery.loading && !p.location.restoring })
			if i == 0 {
				onUI(func() { p.termDeck.gui = []hub.Session{chat}; p.selectSession(chat.ID) })
				wait(func() bool { return p.detail.Session.ID == chat.ID })
				onUI(func() {
					p.launchTerminalIn(dir, workbench.CLILaunch{})
					g := p.currentGroup()
					g.side = 1
					g.width = 570
					identity = g.active.local.Terminal().Identity
				})
			}
			wait(func() bool {
				r := activeTestTab(p)
				return p.detail.Session.ID == chat.ID && len(p.termDeck.gui) == 1 && r != nil && r.local.Terminal().Identity == identity && p.currentGroup().side == 1 && p.currentGroup().width == 570 && r.view.screen != nil && r.view.screen.Renderer == "libghostty-vt" && r.view.input == nil
			})
			time.Sleep(500 * time.Millisecond)
			onUI(func() {
				r := activeTestTab(p)
				k := workbench.StartInput(r.view.ctx, r.local, r.view.target)
				p.remoteTasks.Go(func() { _ = k.Wait() })
				err = k.Write([]byte([]string{"cd nested; export AV=73; printf 'initial-%d\\n' $AV\r", "printf 'warm-%d\\n' $AV\r", "test \"${PWD##*/}\" = nested && printf 'cold-%d\\n' ${AV:-0}\r"}[i]))
			})
			if err != nil {
				t.Fatal(err)
			}
			wait(func() bool { return strings.Contains(strings.Join(activeTestTab(p).view.screen.Lines, " "), marker) })
			time.Sleep(250 * time.Millisecond)
			if w.IsFocused() || active.Load() || !w.IsVisible() {
				t.Fatal("activated")
			}
			data, e := w.CapturePage()
			if e != nil {
				t.Fatal(e)
			}
			frame, decodeErr := png.Decode(bytes.NewReader(data))
			if decodeErr != nil {
				t.Fatal(decodeErr)
			}
			box := frame.Bounds()
			l1, l2, l3, _ := frame.At(box.Dx()/3, box.Dy()/2).RGBA()
			r1, r2, r3, _ := frame.At(box.Dx()*4/5, box.Dy()/2).RGBA()
			if l1 == r1 && l2 == r2 && l3 == r3 {
				t.Fatal("missing terminal pane in native frame")
			}
			if e = os.WriteFile(filepath.Join(out, marker+".png"), data, 0600); e != nil {
				t.Fatal(e)
			}
			t.Log(marker, "same GUI, split, terminal identity, inactive native window")
		}()
	}
}

// The test harness provides an empty HOME and CODEX_HOME. Exercise the
// installed CLI's resume entry without asking it to read a real conversation.
func TestIsolatedCodexResume(t *testing.T) {
	if os.Getenv("ALVA_NATIVE_CODEX") != "1" || os.Getenv("ALVA_NATIVE_TABS_DIR") == "" {
		t.Skip("isolated CLI acceptance")
	}
	t.Setenv("HOME", t.TempDir())
	t.Setenv("CODEX_HOME", t.TempDir())
	s, _ := fixture(t)
	dir := t.TempDir()
	for i := 0; i < 2; i++ {
		func() {
			p := NewNativePage(s)
			p.ctx = t.Context()
			tester := workspaceShellTester(p, 1320, 820)
			defer func() {
				p.finishRecovery()
				p.closeManagedTabs()
				p.remoteTasks.Wait()
				if e := p.termDeck.core.StopIdle(); e != nil {
					t.Error(e)
				}
			}()
			wait := func(f func() bool) {
				t.Helper()
				for until := time.Now().Add(18 * time.Second); time.Now().Before(until); {
					tester.Frame()
					if p.problem != "" {
						t.Fatal(p.problem)
					}
					if f() {
						return
					}
					time.Sleep(45 * time.Millisecond)
				}
				t.Fatal("Codex UI timeout", i)
			}
			p.restoreWorkbench()
			wait(func() bool { return !p.termDeck.recovery.loading && !p.location.restoring })
			if i == 0 {
				p.workspace = dir
				p.launchTerminalIn(dir, workbench.CLILaunch{Vendor: "codex"})
			} else {
				wait(func() bool { return tester.HasText("选择历史会话") })
				if terminalHas(p, "Codex") {
					t.Fatal("unexpected replay")
				}
				saveGitReviewScreenshot(t, tester, "codex-stopped.png")
				connectionClick(t, tester, "选择历史会话")
			}
			wait(func() bool { return terminalHas(p, "Codex") })
			if i == 1 {
				if !activeTestTab(p).launchConfig.Resume || len(p.currentGroup().tabs) != 1 {
					t.Fatal("expected one native resume")
				}
				saveGitReviewScreenshot(t, tester, "codex-resume.png")
				t.Log("installed codex resume started after explicit selection, isolated home")
			}
		}()
	}
}

// Inject a rejected hc run without consulting any actual Codex account.
func TestTerminalStartFailureNotice(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("PATH", dir+":"+os.Getenv("PATH"))
	for name, body := range map[string]string{"hc": "if [ \"$1\" = run ]; then echo 'permission denied: private-marker' >&2; exit 17; fi\nexit 0", "codex": "exit 1"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte("#!/bin/sh\n"+body+"\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	svc, _ := fixture(t)
	p := NewNativePage(svc)
	p.ctx = t.Context()
	p.workspace = dir
	tester := workspaceShellTester(p, 1200, 800)
	defer func() { p.closeManagedTabs(); p.remoteTasks.Wait() }()
	p.launchTerminalIn(dir, workbench.CLILaunch{Vendor: "codex", Command: filepath.Join(dir, "codex")})
	waitWorkspace(t, p, tester, func() bool { return tester.HasText("启动失败") })
	msg := p.currentGroup().active.view.problem
	if !strings.Contains(msg, "没有执行权限") || strings.Contains(msg, "private-marker") || tester.HasText("已退出") || tester.HasText(msg) || !tester.HasText("选择历史会话") {
		t.Fatal("failure banner did not consolidate status and actions", msg)
	}
	saveGitReviewScreenshot(t, tester, "startup-failure.png")
}
