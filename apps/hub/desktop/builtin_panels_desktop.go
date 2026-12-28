//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels/artifacts"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels/knowledge"
)

const (
	workspaceAiloomPanelID     = knowledge.ID
	workspaceAiloomPanelName   = knowledge.Name
	workspaceAiloomViewKind    = knowledge.Kind
	workspaceArtideckPanelID   = artifacts.ID
	workspaceArtideckPanelName = artifacts.Name
	workspaceArtideckViewKind  = artifacts.Kind
)

func BindWorkspaceAiloomPanel(host RightPanelHost) RightPanelPlugin { return knowledge.Bind(host) }

func BindWorkspaceArtideckPanel(host RightPanelHost) RightPanelPlugin {
	preview := host.NewHTMLPreview(nil)
	var html *artifacts.Preview
	if preview != nil {
		html = &artifacts.Preview{Stop: preview.stop, Active: func() bool { return preview.modeHTML }, Toggle: preview.buildModeToggle, Body: preview.buildBody}
	}
	return artifacts.Bind(host, html)
}
