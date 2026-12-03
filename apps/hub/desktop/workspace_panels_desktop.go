// INPUT: The native window's bound project files, Git, browser, collaboration and activity adapters.
// OUTPUT: One ordered panel directory registered through RightPanelPlugin for launches, saved views and observation lifecycle.
// POS: [L7 Hub UI] Explicit per-window composition of built-in and custom resource panels.
//go:build desktop

package hubdesktop

import (
	"errors"
	"github.com/QuincySx/Alva/apps/hub"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
	"strings"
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
	id, name      string
	disabled      bool
	entries       []workspacePanelEntry
	views         []workspacePanelView
	observe, stop func()
	reset         func(sessionChanged bool)
	forget        func(string)
}

type workspacePanelDirectory []workspacePanel

func (p *NativePage) bindWorkspacePanels() {
	p.resourcePanels = nil
	for _, plugin := range []RightPanelPlugin{
		p.bindWorkspaceFilesPanel().asRightPanelPlugin("right.files", "项目文件"),
		p.bindWorkspaceGitPanel().asRightPanelPlugin("right.git", "Git 改动"),
		p.bindWorkspaceGitPinnedPanel().asRightPanelPlugin("right.git-pinned", "Git 对比"),
		p.bindWorkspaceBrowserPanel().asRightPanelPlugin("right.browser", "浏览器"),
		p.bindWorkspaceTeamPanel().asRightPanelPlugin("right.team", "协作"),
		p.bindWorkspaceActivityPanel().asRightPanelPlugin("right.activity", "活动"),
	} {
		if err := p.RegisterRightPanelPlugin(plugin); err != nil {
			panic(err)
		}
	}
}

func (panel workspacePanel) asRightPanelPlugin(id, name string) RightPanelPlugin {
	plugin := RightPanelPlugin{ID: id, Name: name, Observe: panel.observe, Stop: panel.stop, Reset: panel.reset, Forget: panel.forget}
	for _, entry := range panel.entries {
		plugin.Entries = append(plugin.Entries, RightPanelEntry{Kind: entry.kind, Title: entry.title, Icon: entry.icon, Available: entry.available})
	}
	for _, view := range panel.views {
		bound := RightPanelView{Kind: view.kind, Icon: view.icon, Reader: view.reader, Load: view.load, Tick: view.tick, Build: view.build, Match: view.match, Reopen: view.reopen}
		if view.describe != nil {
			describe := view.describe
			bound.Describe = func(tab *hub.WorkspaceTab) RightPanelTabAppearance {
				appearance := describe(tab)
				return RightPanelTabAppearance{Label: appearance.label, Icon: appearance.icon, KitIcon: appearance.kitIcon, Suffix: appearance.suffix}
			}
		}
		plugin.Views = append(plugin.Views, bound)
	}
	return plugin
}

func validRightPanelViewKind(kind string) bool {
	if hub.ValidWorkspacePluginKind(kind) {
		return true
	}
	switch kind {
	case "files", "file", "git", "git-file", "git-diff", "browser", "tasks", "task", "processes", "agents":
		return true
	default:
		return false
	}
}

func (d workspacePanelDirectory) view(kind string) workspacePanelView {
	for _, panel := range d {
		if panel.disabled {
			continue
		}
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
		if panel.disabled {
			continue
		}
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

type RightPanelEntry struct {
	Kind, Title string
	Icon        kiticon.Name
	Available   func() bool
}
type RightPanelTabAppearance struct {
	Label, Icon string
	KitIcon     kiticon.Name
	Suffix      func(*ui.Context)
}
type RightPanelView struct {
	Kind, Icon string
	Reader     bool
	Load, Tick func(*hub.WorkspaceTab)
	Build      func(*ui.Context, *hub.WorkspaceTab)
	Describe   func(*hub.WorkspaceTab) RightPanelTabAppearance
	Match      func(hub.WorkspaceTab, hub.WorkspaceTab) bool
	Reopen     func(*hub.WorkspaceTab, hub.WorkspaceTab) bool
}
type RightPanelPlugin struct {
	ID, Name      string
	Entries       []RightPanelEntry
	Views         []RightPanelView
	Observe, Stop func()
	Reset         func(bool)
	Forget        func(string)
}

func (p *NativePage) RegisterRightPanelPlugin(v RightPanelPlugin) error {
	if !hub.ValidUIPluginID(v.ID) || !strings.HasPrefix(v.ID, "right.") || v.Name == "" || len(v.Views) == 0 {
		return errors.New("invalid right panel plugin")
	}
	used := map[string]bool{}
	for _, old := range p.resourcePanels {
		if old.id == v.ID {
			return errors.New("duplicate right panel ID")
		}
		for _, view := range old.views {
			used[view.kind] = true
		}
	}
	panel := workspacePanel{id: v.ID, name: v.Name, observe: v.Observe, stop: v.Stop, reset: v.Reset, forget: v.Forget}
	own := map[string]bool{}
	for _, view := range v.Views {
		if !validRightPanelViewKind(view.Kind) || used[view.Kind] || own[view.Kind] {
			return errors.New("invalid or duplicate right panel view")
		}
		own[view.Kind] = true
		bound := workspacePanelView{kind: view.Kind, icon: view.Icon, reader: view.Reader, load: view.Load, tick: view.Tick, build: view.Build, match: view.Match, reopen: view.Reopen}
		if view.Describe != nil {
			bound.describe = func(tab *hub.WorkspaceTab) workspacePanelTab {
				a := view.Describe(tab)
				return workspacePanelTab{a.Label, a.Icon, a.KitIcon, a.Suffix}
			}
		}
		panel.views = append(panel.views, bound)
	}
	for _, e := range v.Entries {
		if !own[e.Kind] || e.Title == "" {
			return errors.New("panel entry requires a matching view")
		}
		delete(own, e.Kind)
		panel.entries = append(panel.entries, workspacePanelEntry{e.Kind, e.Title, e.Icon, e.Available})
	}
	panel.disabled = !p.uiPluginSettings.disabled.Enabled(panel.id)
	p.resourcePanels = append(p.resourcePanels, panel)
	return nil
}
func (p *NativePage) RightPanelPlugins() []UIPluginDescriptor {
	var out []UIPluginDescriptor
	for _, v := range p.resourcePanels {
		out = append(out, UIPluginDescriptor{v.id, v.name, "panel", !v.disabled})
	}
	return out
}
func (p *NativePage) SetRightPanelPluginEnabled(id string, enabled bool) bool {
	for i := range p.resourcePanels {
		v := &p.resourcePanels[i]
		if v.id != id {
			continue
		}
		if enabled == !v.disabled {
			return true
		}
		v.disabled = !enabled
		if !enabled && v.stop != nil {
			v.stop()
		}
		if tab := p.workspaceActiveResource(); tab != nil {
			for _, view := range v.views {
				if view.kind == tab.Kind {
					p.loadWorkspaceResource()
					break
				}
			}
		}
		if p.window != nil {
			p.window.Invalidate()
		}
		return true
	}
	return false
}
func (d workspacePanelDirectory) unavailable(kind string) bool {
	for _, p := range d {
		for _, v := range p.views {
			if v.kind == kind {
				return p.disabled
			}
		}
	}
	return hub.ValidWorkspacePluginKind(kind)
}
