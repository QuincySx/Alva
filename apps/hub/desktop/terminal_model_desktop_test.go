//go:build desktop

package hubdesktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
	"github.com/egoist/mygo/ui"
)

// These tests verify launch arguments and terminal output. Compile the
// shared Wasm module outside the three-second navigation assertion, so the
// first vendor in a race shard does not also pay the process-wide setup cost.
func prepareModelTerminalRenderer(t *testing.T) {
	t.Helper()
	if !ghosttyvt.Enabled {
		return
	}
	start := time.Now()
	vt, err := ghosttyvt.New(80, 24)
	if err != nil {
		t.Fatal(err)
	}
	vt.Close()
	t.Logf("terminal renderer setup %s", time.Since(start))
}

func requireTerminalCore(t *testing.T) {
	t.Helper()
	if _, err := exec.LookPath("hc"); err != nil {
		t.Skip("requires installed herdr-core")
	}
}
func terminalHas(p *NativePage, want string) bool {
	tab := activeTestTab(p)
	return tab != nil && tab.view != nil && tab.view.screen != nil && strings.Contains(strings.Join(tab.view.screen.Lines, ""), want)
}

func TestModelTerminalLocalCodexAccountOnly(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("no local terminal")
	}
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	bin := filepath.Join(home, "codex")
	if err := os.WriteFile(bin, []byte(`#!/bin/sh
printf 'Native CLI <%s> %s\n' "$CODEX_HOME" "$*"
read reply
`), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", home+":"+os.Getenv("PATH"))
	s := defaultModelFixture(t)
	p := NewNativePage(s)
	p.model.Draft = "私有草稿"
	tester := workspaceShellTester(p, 1080, 700)
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	if activeTestTab(p) != nil || len(s.AvailableTargets()) > 0 {
		t.Fatal("home configured a model")
	}
	entry := p.workspaceDraftEntry(p.workspaceComposerDraftScope())
	entry.loading = true
	p.openModelTerminal()
	if activeTestTab(p) != nil {
		t.Fatal("opened a default account before restoring the draft target")
	}
	entry.loading = false
	row, _ := tester.Find("Workspace shortcuts")
	if cli, ok := tester.Find("打开本机 Codex"); !ok || cli.Y < row.Y || cli.Y+cli.H > row.Y+row.H {
		t.Fatal("CLI outside toolbar", cli, row)
	}
	saveGitReviewScreenshot(t, tester, "codex-entry.png")
	connectionClick(t, tester, "打开本机 Codex")
	awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "Native CLI") })
	private, err := filepath.EvalSymlinks(filepath.Join(s.DataDirectory, "workspaces"))
	if err != nil || filepath.Dir(activeTestTab(p).launchDir) != private || activeTestTab(p).launchDir == home {
		t.Fatal("Codex did not get an isolated workspace", activeTestTab(p).launchDir, err)
	}
	p.closeManagedTabs()
	p.remoteTasks.Wait()
	p.workspace = home
	profile := filepath.Join(home, "selected")
	(&uiLocalEngines{found: []hub.LocalEngineCandidate{{
		Vendor: "codex", Name: "Codex", Command: bin, Version: "codex-cli 0.179.0", Path: home + ":/usr/bin:/bin", ConfigDirectory: profile,
	}}}).install(t, s)
	if err := s.LocalEngines.Detect(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.LocalEngines.Enable(t.Context(), s.LocalEngines.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	if err := s.LocalEngines.SaveModels(t.Context(), s.LocalEngines.Snapshot().Revision, "codex", []string{"gpt-5.4"}); err != nil {
		t.Fatal(err)
	}
	target := s.LocalEngines.Targets()[1]
	p.composer.target = target
	tester.Frame()
	connectionClick(t, tester, "打开本机 Codex")
	awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "--sandbox") })
	if terminalHas(p, "--model") || terminalHas(p, target.ModelID) || p.composer.target.ModelID != "gpt-5.4" {
		t.Fatal("native terminal must leave model selection to the CLI and preserve the GUI selection")
	}
	if !terminalHas(p, "selected>") || terminalHas(p, p.model.Draft) || activeTestTab(p).view.target.Title != "Codex" {
		t.Fatal("wrong account or draft leak")
	}
	connectionClick(t, tester, "Close "+activeTestTab(p).tabKey)
	connectionClick(t, tester, "结束终端")
	if p.selected != "" || p.model.Draft != "私有草稿" || s.Runtime.HasActive() {
		t.Fatal("starting CLI submitted a Hub draft")
	}
	api := target
	api.AccountSource = "connection:an-api"
	if _, ok := p.modelTerminalCLI(api); ok {
		t.Fatal("API routed to local subscription")
	}
	api.ProviderID = "openai_chat"
	if _, ok := p.modelTerminalCLI(api); ok {
		t.Fatal("provider routed to local subscription")
	}
	if err := s.LocalEngines.Disable(t.Context(), s.LocalEngines.Snapshot().Revision, "codex"); err != nil {
		t.Fatal(err)
	}
	p.openModelTerminal()
	if activeTestTab(p) != nil || p.problem == "" {
		t.Fatal("unavailable selection fell back to local account")
	}
}

func TestWorkspaceFirstSendPreservesEditDuringFirstSave(t *testing.T) {
	s := durableWorkspaceService(t)
	p := NewNativePage(s)
	tester := workspaceShellTester(p, 990, 680)
	t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
	awaitWorkspaceDraft(t, p, tester, func() bool { return p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known })
	p.model.Draft = "A"
	p.markWorkspaceDraftEdited()
	p.sendWorkspaceDraft()
	if !p.busy {
		t.Fatal("first Send was not saving", p.problem)
	}
	p.model.Draft = "AB"
	p.markWorkspaceDraftEdited()
	awaitWorkspaceDraft(t, p, tester, func() bool { return !p.busy })
	if p.selected != "" || p.problem == "" || p.model.Draft != "AB" || s.Runtime.HasActive() {
		t.Fatal("draft changed during save", p.selected, p.model.Draft, p.problem)
	}
}

func TestModelTerminalGUIOnly(t *testing.T) {
	s, requests := fixture(t)
	p := NewNativePage(s)
	p.model.Draft = "保留在 GUI"
	tester := workspaceShellTester(p, 1050, 700)
	if p.modelTerminalLabel() != "" {
		t.Fatal(p.modelTerminalLabel())
	}
	tester.Key(ui.Ctrl|ui.Shift, ui.KeyBackquote)
	p.openModelTerminal()
	if activeTestTab(p) != nil || p.problem != "" || p.model.Draft != "保留在 GUI" || len(requests) > 0 {
		t.Fatal("GUI route changed", p.problem)
	}
}

func TestModelTerminalVendorCLI(t *testing.T) {
	if !localTerminalSupported {
		t.Skip("no terminal")
	}
	requireTerminalCore(t)
	prepareModelTerminalRenderer(t)
	for _, v := range []struct{ vendor, title, profile, version string }{
		{"claude", "Claude Code", ".claude", "2.1.325 (Claude Code)"},
		{"pi", "Pi", ".pi/agent", "1.5.2"},
		{"antigravity-cli", "Antigravity CLI", ".gemini/antigravity-cli", "1.5.15"},
	} {
		t.Run(v.vendor, func(t *testing.T) {
			home := t.TempDir()
			t.Setenv("HOME", home)
			t.Setenv("ANTHROPIC_API_KEY", "not-for-pty")
			t.Setenv("CLAUDE_CONFIG_DIR", "not-for-pty")
			bin := filepath.Join(home, v.vendor)
			if err := os.WriteFile(bin, []byte(`#!/bin/sh
test -z "$ANTHROPIC_API_KEY$CLAUDE_CONFIG_DIR$CODEX_HOME" || exit 1
printf 'Interactive %s %s %s\n' "${0##*/}" "$PI_CODING_AGENT_DIR" "$*"
read reply
`), 0700); err != nil {
				t.Fatal(err)
			}
			s := defaultModelFixture(t)
			(&uiLocalEngines{found: []hub.LocalEngineCandidate{{Vendor: v.vendor, Name: v.title, Command: bin, Path: home + ":/usr/bin:/bin", Version: v.version, ConfigDirectory: filepath.Join(home, v.profile)}}}).install(t, s)
			if err := s.LocalEngines.Detect(t.Context()); err != nil {
				t.Fatal(err)
			}
			if err := s.LocalEngines.Enable(t.Context(), s.LocalEngines.Snapshot().Revision, v.vendor); err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(s)
			p.workspace = home
			if err := s.LocalEngines.SaveModels(t.Context(), s.LocalEngines.Snapshot().Revision, v.vendor, []string{"gui-only-model"}); err != nil {
				t.Fatal(err)
			}
			p.composer.target = s.LocalEngines.Targets()[1]
			tester := workspaceShellTester(p, 1050, 700)
			t.Cleanup(func() { p.closeManagedTabs(); p.remoteTasks.Wait() })
			connectionClick(t, tester, "打开本机 "+v.title)
			awaitWorkspaceBoundary(t, tester, func() bool { return terminalHas(p, "Interactive "+v.vendor) })
			if terminalHas(p, "--model") || terminalHas(p, "gui-only-model") {
				t.Fatal("GUI model passed to CLI")
			}
			if v.vendor == "pi" && !terminalHas(p, ".pi/agent") || v.vendor == "antigravity-cli" && !terminalHas(p, "useG1Credits") || s.Runtime.HasActive() {
				t.Fatal("wrong profile or CLI mode")
			}
		})
	}
}
