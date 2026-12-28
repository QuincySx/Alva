//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels"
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
	return artifacts.Bind(host, panelPreview(host.NewHTMLPreview(nil)))
}

func panelPreview(preview *pluginHTMLPreview) *panels.Preview {
	if preview == nil {
		return nil
	}
	return &panels.Preview{
		Stop:       preview.stop,
		Active:     func() bool { return preview.modeHTML },
		ShowNative: func() { preview.setMode(false, "") },
		Toggle:     preview.buildModeToggle,
		Body:       preview.buildBody,
	}
}
