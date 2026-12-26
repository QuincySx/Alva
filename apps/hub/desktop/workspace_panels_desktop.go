//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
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
	reader     bool // Marks document/diff reading views; never overrides the user's split width.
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
	generated     bool
	pkgManaged    bool
	pkgPluginID   string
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
	host := p.rightPanelHost()
	for _, plugin := range []RightPanelPlugin{
		p.bindWorkspaceFilesPanel().asRightPanelPlugin("right.files", "项目文件"),
		p.bindWorkspaceGitPanel().asRightPanelPlugin("right.git", "Git 改动"),
		p.bindWorkspaceGitPinnedPanel().asRightPanelPlugin("right.git-pinned", "Git 对比"),
		p.bindWorkspaceBrowserPanel().asRightPanelPlugin("right.browser", "浏览器"),
		p.bindWorkspaceTeamPanel().asRightPanelPlugin("right.team", "协作"),
		p.bindWorkspaceActivityPanel().asRightPanelPlugin("right.activity", "活动"),
		BindWorkspaceAiloomPanel(host),
		BindWorkspaceSmallPenPanel(host),
		BindWorkspaceArtideckPanel(host),
		p.actionPanelPlugin(),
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
	case "files", "file", "git", "git-file", "git-diff", "browser", "tasks", "task", "processes", "command-output", "agents":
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

func workspacePanelKitIcon(name string) kiticon.Name {
	switch name {
	case "book", "book-open":
		return kiticon.Book
	case "image":
		return kiticon.Image
	case "folder":
		return kiticon.Folder
	case "globe":
		return kiticon.Globe
	default:
		return kiticon.Sparkles
	}
}

// syncInstalledPlugins dynamically binds installed third-party packages that
// declare a right_panel without duplicating already-registered compiled builtins.
func (p *NativePage) syncInstalledPlugins(installed []hub.InstalledPlugin) {
	byID := make(map[string]hub.InstalledPlugin, len(installed))
	for _, item := range installed {
		byID[item.ID] = item
	}

	// Remove uninstalled pkgManaged panels cleanly and stop panels when disabled.
	kept := p.resourcePanels[:0]
	for _, panel := range p.resourcePanels {
		if panel.pkgManaged {
			item, ok := byID[panel.pkgPluginID]
			if !ok || item.Manifest.RightPanel == nil {
				if panel.stop != nil {
					panel.stop()
				}
				continue
			}
			wasDisabled := panel.disabled
			panel.disabled = !item.Enabled || !p.uiPluginSettings.disabled.Enabled(panel.id)
			if !wasDisabled && panel.disabled && panel.stop != nil {
				panel.stop()
			}
		}
		kept = append(kept, panel)
	}
	p.resourcePanels = kept

	// Register newly installed third-party panels.
	for _, item := range installed {
		item := item
		rp := item.Manifest.RightPanel
		if rp == nil || !hub.ValidUIPluginID(rp.ID) || !strings.HasPrefix(rp.ID, "right.") || !hub.ValidWorkspacePluginKind(rp.Kind) {
			continue
		}
		exists := false
		for _, existing := range p.resourcePanels {
			if existing.id == rp.ID {
				exists = true
				break
			}
			for _, v := range existing.views {
				if v.kind == rp.Kind {
					exists = true
					break
				}
			}
			if exists {
				break
			}
		}
		if exists {
			continue
		}
		iconName := rp.Icon
		if iconName == "" {
			iconName = "sparkles"
		}
		pluginID := item.ID
		bound := p.bindWorkspaceDeclarativePanel(declarativePanelConfig{
			PanelID:  rp.ID,
			ViewKind: rp.Kind,
			Title:    rp.Title,
			Icon:     workspacePanelKitIcon(iconName),
			IconName: iconName,
			Load: func(ctx context.Context, root, _ string) (hub.DeclarativePanelView, string, error) {
				port := p.pluginsPort()
				if port == nil {
					return hub.DeclarativePanelView{}, "", errors.New("插件服务不可用")
				}
				v, err := port.RenderDeclarativePanel(ctx, pluginID, root)
				return v, v.HTML, err
			},
			OnAction: func(ctx context.Context, root string, ev declarativePanelActionEvent) (string, error) {
				switch ev.ActionKind {
				case "stage_draft":
					return "已写入草稿", nil
				case "submit_feedback":
					if root == "" || ev.SelectedID == "" {
						return "", errors.New("缺少工作区或工件标识")
					}
					if _, err := artideck.SaveFeedback(root, artideck.Feedback{
						ArtifactID:  ev.SelectedID,
						Choices:     ev.Choices,
						TextAnswers: ev.TextAnswers,
						Notes:       ev.Notes,
						SummaryNote: ev.SummaryNote,
					}); err != nil {
						return "", err
					}
					return "已提交", nil
				case "submit_and_send":
					if ev.Operations == nil || ev.SessionID == "" || ev.SelectedID == "" {
						return "", errors.New("当前会话不可发送反馈")
					}
					res, err := ev.Operations.SubmitArtifactFeedback(ctx, product.ArtifactFeedbackSubmitRequest{
						SessionID:   ev.SessionID,
						ArtifactID:  ev.SelectedID,
						Choices:     ev.Choices,
						TextAnswers: ev.TextAnswers,
						Notes:       ev.Notes,
						SummaryNote: ev.SummaryNote,
					})
					if err != nil {
						return "", err
					}
					return artideckRouteStatusLabel(res.Routed), nil
				default:
					return "", fmt.Errorf("不支持的操作类型：%s", ev.ActionKind)
				}
			},
		})
		bound.pkgManaged = true
		bound.pkgPluginID = item.ID
		bound.disabled = !item.Enabled || !p.uiPluginSettings.disabled.Enabled(bound.id)
		p.resourcePanels = append(p.resourcePanels, bound)
	}
	if p.window != nil {
		p.window.Invalidate()
	}
}
