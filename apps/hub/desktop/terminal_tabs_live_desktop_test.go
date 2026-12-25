//go:build desktop && e2e

package hubdesktop

import (
	"context"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// The operator explicitly opts into one live request. Never run on an
// ordinary regression, or against the installed application's database.
func TestQuickCodexGUIAccount(t *testing.T) {
	if os.Getenv("ALVA_QUICK_CODEX_LIVE") != "1" {
		t.Skip("requires explicit local account approval")
	}
	exe, err := exec.LookPath("codex")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 90*time.Second)
	defer cancel()
	app, err := bootstrap.Open(ctx, bootstrap.Config{DataDirectory: filepath.Join(t.TempDir(), "data"), OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings, LocalEngines: true, WorkspaceFeatures: true})
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		if err := app.Close(context.Background()); err != nil {
			t.Error(err)
		}
	}()
	engines := app.Service.LocalEngines
	if _, err := engines.ProbeExecutable(ctx, "codex", exe); err != nil {
		t.Fatal(err)
	}
	if err := engines.Enable(ctx, engines.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(app.Service)
	p.ctx = ctx
	p.restoreWorkbench()
	p.workspace = t.TempDir()
	tester := workspaceShellTester(p, 1320, 820)
	waitWorkspaceLocation(t, tester, p, func() bool { return !p.termDeck.recovery.loading })
	if err := tester.Click("Quick open tab"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if err := tester.Click("Codex · GUI"); err != nil {
		t.Fatal(err)
	}
	for p.selected == "" || p.detail.Session.ID != p.selected {
		tester.Frame()
		if p.problem != "" {
			t.Fatal(p.problem)
		}
		if ctx.Err() != nil {
			t.Fatal(ctx.Err())
		}
		time.Sleep(30 * time.Millisecond)
	}
	if target := p.workspaceComposerTarget(); target.EngineID != "codex" {
		t.Fatal("incorrect route")
	}
	t.Log("confirmed Codex GUI route, isolated workspace")
	id := p.selected
	if _, err = app.Service.Submit(ctx, id, "Do not use any tools. Reply only with the single word formed by joining ALVA, a hyphen, and READY.", nil); err != nil {
		t.Fatal(err)
	}
	for {
		if ctx.Err() != nil {
			_ = app.Runtime.CancelAndWait(context.Background(), id)
			t.Fatal(ctx.Err())
		}
		p.poll()
		tester.Frame()
		if strings.Contains(strings.Join(tester.Texts(), " "), "ALVA-READY") && !app.Runtime.HasActive() {
			break
		}
		if p.problem != "" {
			t.Fatal(p.problem)
		}
		if !app.Runtime.HasActive() && !p.polling && p.detail.Session.Status == "failed" {
			t.Fatal("Codex request failed")
		}
		time.Sleep(120 * time.Millisecond)
	}
	t.Log("ALVA-READY rendered in GUI, runtime idle")
	saveGitReviewScreenshot(t, tester, "codex-gui.png")
	p.finishRecovery()
	raw, e := p.termDeck.core.Workspace(ctx, nil)
	if e != nil || !strings.Contains(string(raw), id) || strings.Contains(string(raw), "ALVA-READY") {
		t.Fatal("expected only session reference in hc", e)
	}
	if e = p.termDeck.core.StopIdle(); e != nil {
		t.Fatal(e)
	}
	next := NewNativePage(app.Service)
	next.ctx = ctx
	restored := workspaceShellTester(next, 1320, 820)
	next.restoreWorkbench()
	defer next.termDeck.core.StopIdle()
	for ctx.Err() == nil {
		restored.Frame()
		if next.problem != "" {
			t.Fatal(next.problem)
		}
		if next.selected == id && next.detail.Session.ID == id && strings.Contains(strings.Join(restored.Texts(), " "), "ALVA-READY") {
			if next.workspaceComposerTarget().EngineID != "codex" || app.Runtime.HasActive() || len(next.termDeck.gui) != 1 {
				t.Fatal("route, workbench or activity mismatch")
			}
			t.Log("Codex GUI restored via hc with original route and reply, runtime idle")
			saveGitReviewScreenshot(t, restored, "codex-gui-recovered.png")
			if os.Getenv("ALVA_QUICK_CONTINUE") == "1" {
				defer func() { next.closeManagedTabs(); next.remoteTasks.Wait() }()
				if err := restored.Click("打开本机 Codex"); err != nil {
					t.Fatal(err)
				}
				for until := time.Now().Add(16 * time.Second); time.Now().Before(until); {
					restored.Frame()
					r := activeTestTab(next)
					if r != nil {
						if !r.launchConfig.Resume || r.launchConfig.SessionID == "" {
							t.Fatal("missing resume token")
						}
						if terminalHas(next, "ALVA-READY") {
							t.Log("same reply visible in native Codex CLI without submitting a second turn")
							saveGitReviewScreenshot(t, restored, "continued.png")
							return
						}
					}
					time.Sleep(80 * time.Millisecond)
				}
				saveGitReviewScreenshot(t, restored, "continue-check.png")
				t.Fatal("no matching reply in Codex terminal", next.problem)
			}
			return
		}
		time.Sleep(30 * time.Millisecond)
	}
	t.Fatal(ctx.Err())
}
