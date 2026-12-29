//go:build desktop

package hubdesktop

import "github.com/egoist/mygo/ui"

func (p *NativePage) buildSessionPaneBack(c *ui.Context) {
	switch p.pane {
	case "waits", "inspector", "routing", "media", "team", "automations":
	default:
		return
	}
	label, destination := "返回对话", ""
	if p.pane == "automations" && p.automation.fromScope {
		label, destination = "返回任务选择", "workspace-scope"
	}
	back := func() {
		p.setPane(destination)
		p.layout.sessionPaneOpener.Focus(c)
	}
	workspaceControlIconButton(c, "session-pane-back", label, "chevron-left", "ghost").OnClick(back)
	c.OnWindowShortcut(0, ui.KeyEscape, back)
}

// workspacePaneBuilder is the advanced pane the current selection shows in
// place of the conversation, or nil when the conversation is shown.
func (p *NativePage) workspacePaneBuilder() func(*ui.Context) {
	switch p.pane {
	case "waits":
		return p.buildWaits
	case "settings":
		return p.buildSettings
	case "ui-plugins":
		return p.buildUIPluginSettings
	case "plugins":
		return p.buildAEP
	case "commands":
		return p.buildCommands
	case "tools":
		return p.buildTools
	case "gateway":
		return p.buildGateway
	case "media-settings":
		return p.buildMediaSettings
	case "browser-settings":
		return p.buildBrowserSettings
	case "media":
		return p.buildMedia
	case "automations":
		return p.buildAutomations
	case "inspector":
		return p.buildInspector
	case "team":
		return p.buildTeam
	case "bot":
		return p.buildWorkspaceBot
	case "routing":
		return p.buildWorkspaceRouting
	case "board":
		return p.buildWorkspaceBoard
	}
	return nil
}

func (p *NativePage) buildWorkspacePane(c *ui.Context) bool {
	build := p.workspacePaneBuilder()
	if build == nil {
		return false
	}
	build(c)
	return true
}
