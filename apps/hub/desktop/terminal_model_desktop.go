//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// Route by the account the user selected. A Codex engine using an API
// connection and a model whose name contains "codex" both stay in Hub.
func (p *NativePage) modelTerminalCLI(target hub.Target) (workbench.CLILaunch, bool) {
	// With no configured model, offer an explicit launch of the installed
	// CLI. Opening the home page never probes or signs into an account.
	if p.selected == "" && hub.IsUnconfiguredTarget(target) && p.api().LaunchEngine() == "" {
		return workbench.CLILaunch{Vendor: "codex"}, true
	}
	if !hub.IsLocalEngineTarget(target) || p.api().LocalEngines() == nil {
		return workbench.CLILaunch{}, false
	}
	if _, connected := hub.ConnectionAccountID(target.AccountSource); connected {
		return workbench.CLILaunch{}, false
	}
	for _, row := range p.api().LocalEngines().Snapshot().Rows {
		if row.Vendor == target.EngineID && row.State == product.LocalEngineEnabled && row.Saved != nil {
			e := row.Saved
			cfg := workbench.CLILaunch{Vendor: e.Vendor, Command: e.Command, Path: e.Path, ConfigDirectory: e.ConfigDirectory,
				Sandbox: e.CodexSandbox, Approval: e.CodexApprovalPolicy}
			return cfg, cfg.Title() != ""
		}
	}
	return workbench.CLILaunch{}, false
}

func (p *NativePage) modelTerminalLabel() string {
	if cfg, ok := p.modelTerminalCLI(p.workspaceComposerTarget()); ok {
		return "打开本机 " + cfg.Title()
	}
	return ""
}

func (p *NativePage) modelTerminalBusy() bool {
	if p.busy || p.workspaceComposerRunning() || p.inputBlocked() || p.workspaceComposerLoading() || p.isWorkspaceSettings() {
		return true
	}
	// The pending home draft can restore a different model from the
	// application default, including a different account.
	entry := p.durableDrafts.entries[p.workspaceComposerDraftScope()]
	return p.selected == "" && entry != nil && entry.loading
}

func (p *NativePage) openModelTerminal() {
	if p.modelTerminalBusy() {
		return
	}
	target := p.workspaceComposerTarget()
	cfg, available := p.modelTerminalCLI(target)
	if !hub.IsUnconfiguredTarget(target) {
		if problem := p.workspaceTargetProblem(); problem != "" {
			p.problem = problem
			return
		}
	}
	if !available {
		return
	}
	dir := p.workspaceFileCandidateDirectory()
	var err error

	if dir == "" {
		dir, err = p.api().NewPrivateWorkspace()
	}
	if err != nil {
		p.problem = err.Error()
		return
	}
	cfg = p.continuation(cfg)
	if r := p.matchingTerminal(dir, cfg); r != nil {
		p.currentGroup().selectTab(r)
		return
	}
	p.launchTerminalIn(dir, cfg)
}
