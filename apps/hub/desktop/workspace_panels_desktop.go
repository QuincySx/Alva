// INPUT: The native window's bound project files, Git, browser, collaboration and activity adapters.
// OUTPUT: One ordered panel directory for launches, saved views and observation lifecycle.
// POS: [L7 Hub UI] Explicit per-window composition of built-in resource panels.
//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

type workspacePanelEntry struct {
	kind, title string
	icon        kiticon.Name
	available   func() bool
}

func (e workspacePanelEntry) isAvailable() bool {
	return e.available == nil || e.available()
}

type workspacePanelTab struct {
	label, icon string
	kitIcon     kiticon.Name
	suffix      func(*ui.Context)
}

// workspacePanelView binds one durable tab kind to this window. A nil load
// or build callback uses the common committed resource reader. match may
// reuse a tab beyond exact location equality. reopen reports a changed
// saved location after preparing the reused tab.
type workspacePanelView struct {
	kind, icon string
	reader     bool // The clipped reading surface has a wider default when open.
	load       func(*hub.WorkspaceTab)
	build      func(*ui.Context, *hub.WorkspaceTab)
	tick       func(*hub.WorkspaceTab)
	describe   func(*hub.WorkspaceTab) workspacePanelTab
	match      func(hub.WorkspaceTab, hub.WorkspaceTab) bool
	reopen     func(*hub.WorkspaceTab, hub.WorkspaceTab) bool
}

// A panel can contribute related views that share observation and caches.
// stop is repeatable and only cancels observations owned by this window.
type workspacePanel struct {
	entries       []workspacePanelEntry
	views         []workspacePanelView
	observe, stop func()
	reset         func(sessionChanged bool)
	forget        func(string)
}

type workspacePanelDirectory []workspacePanel

func (p *NativePage) bindWorkspacePanels() workspacePanelDirectory {
	return workspacePanelDirectory{
		p.bindWorkspaceFilesPanel(),
		p.bindWorkspaceGitPanel(),
		p.bindWorkspaceGitPinnedPanel(),
		p.bindWorkspaceBrowserPanel(),
		p.bindWorkspaceTeamPanel(),
		p.bindWorkspaceActivityPanel(),
	}
}

func (d workspacePanelDirectory) view(kind string) workspacePanelView {
	for _, panel := range d {
		for _, view := range panel.views {
			if view.kind == kind {
				return view
			}
		}
	}
	return workspacePanelView{}
}

func (d workspacePanelDirectory) entries() []workspacePanelEntry {
	var entries []workspacePanelEntry
	for _, panel := range d {
		for _, entry := range panel.entries {
			if entry.isAvailable() {
				entries = append(entries, entry)
			}
		}
	}
	return entries
}

func sameWorkspacePanelKind(a, b hub.WorkspaceTab) bool {
	return a.Kind == b.Kind // A single view per task, shared across its branches.
}

func (p *NativePage) workspacePanelTab(tab *hub.WorkspaceTab) workspacePanelTab {
	view := p.resourcePanels.view(tab.Kind)
	if view.describe != nil {
		return view.describe(tab)
	}
	label := tab.Title
	if tab.File != nil {
		label = tab.File.Path
	}
	if view.icon != "" {
		return workspacePanelTab{label: label, icon: view.icon}
	}
	if tab.Kind == "tool-diff" {
		return workspacePanelTab{label: label, icon: "pencil"}
	}
	return workspacePanelTab{label: label, icon: "file-text"}
}

func (p *NativePage) tickWorkspacePanels() {
	if !p.workspaceResourcesVisible() || p.isWorkspaceSettings() {
		return
	}
	if tab := p.workspaceActiveResource(); tab != nil {
		if tick := p.resourcePanels.view(tab.Kind).tick; tick != nil {
			tick(tab)
		}
	}
}

func (p *NativePage) resetWorkspacePanels(sessionChanged bool) {
	for _, panel := range p.resourcePanels {
		if panel.reset != nil {
			panel.reset(sessionChanged)
		}
	}
}
