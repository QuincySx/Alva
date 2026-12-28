//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels/declarative"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) bindWorkspaceDeclarativePanel(cfg declarative.Config) workspacePanel {
	if cfg.Icon == "" {
		cfg.Icon = kiticon.Sparkles
	}
	if cfg.IconName == "" {
		cfg.IconName = "sparkles"
	}

	if cfg.Preview == nil {
		cfg.Preview = panelPreview(newPluginHTMLPreview(p, nil))
	}
	state := declarative.New(cfg, declarative.Host{
		Context:       p.rightPanelHost().Context,
		Dispatch:      p.dispatch,
		WorkspaceRoot: p.workspacePluginRoot,
		StageDraft:    p.workspacePluginStageDraft,
		Session:       func() (string, desktopapi.Operations) { return p.selected, p.api().Operations },
	})
	return workspacePanel{
		id:   cfg.PanelID,
		name: cfg.Title,
		entries: []workspacePanelEntry{
			{kind: cfg.ViewKind, title: cfg.Title, icon: cfg.Icon},
		},
		views: []workspacePanelView{
			{
				kind:   cfg.ViewKind,
				icon:   cfg.IconName,
				reader: false,
				match:  sameWorkspacePanelKind,
				load: func(*hub.WorkspaceTab) {
					state.Load()
				},
				build: func(c *ui.Context, _ *hub.WorkspaceTab) {
					state.Build(c)
				},
				describe: func(*hub.WorkspaceTab) workspacePanelTab {
					return workspacePanelTab{label: cfg.Title, icon: cfg.IconName, kitIcon: cfg.Icon}
				},
			},
		},
		stop:  state.Stop,
		reset: func(bool) { state.Reset() },
	}
}
