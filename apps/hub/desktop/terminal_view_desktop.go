//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) buildTerminalWorkspace(c *ui.Context) {
	r := p.remote

	shell := workspaceShell(c)
	// Shortcuts run before HandleInput. While writable, Escape belongs to
	// the terminal, including when a full-screen program uses it to cancel.
	if r.view == nil || r.view.input == nil {
		shell.OnShortcut(0, ui.KeyEscape, func() {
			switch {
			case r.view != nil:
				r.closeView()
			case r.client != nil || r.listCancel != nil:
				r.disconnect()
			default:
				p.leaveTerminalWorkspace()
			}
		})
	}
	shell.Children(func() {
		if r.client == nil {
			p.buildTerminalConnect(c, r)
			return
		}
		const sidebar = workspaceSidebarWidth
		ui.Column(c.Key("terminal-sidebar")).Width(sidebar).FillHeight().Gap(workspaceHeaderGap).Children(func() {
			workspaceColumnToolbar(c, "terminal-actions", "工作台操作", workspaceLeftSafeInset(c, workspaceWindowInset), workspaceWindowInset, func() {
				workspaceControlIconButton(c, "back", "本地工作台", "chevron-left", "ghost").Tooltip("断开并返回本地工作台").OnClick(p.leaveTerminalWorkspace)
			})
			workspaceNavigationSurface(c, "terminal-list", "终端列表").FillWidth().Padding(12, 8, 8, 8).Gap(4).Children(func() {
				r.buildConnectionStatus(c)
				ui.Row(c).FillWidth().Gap(8).Padding(0, 2, 0, 8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, fmt.Sprintf("终端 · %d", len(r.terminals))).Grow(1).FontSize(workspaceFontCaption).FontWeight(600).TextColor(c.Theme().TextMuted)
					workspaceIconAction(c, "refresh", "刷新终端列表", "refresh-cw").Disabled(r.listCancel != nil).OnClick(func() { r.list(p) })
				})
				ui.Scroll(c.Key("terminal-targets")).FillWidth().Grow(1).MinHeight(0).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, target := range r.terminals {
							selected := r.view != nil && r.view.target.ID == target.ID
							terminalRow(c, target, selected, func() { r.watch(p, target) })
						}
					})
				})
				workspaceControlIconButton(c, "disconnect", "切换连接", "plug", "ghost").Tooltip("断开并选择其他主机").FillWidth().Justify(ui.Start).OnClick(r.disconnect)
			})
		})
		ui.Column(c.Key("terminal-body")).Grow(1).MinWidth(0).FillHeight().Gap(workspaceHeaderGap).Children(func() {
			workspaceColumnToolbar(c, "terminal-header", "终端操作", workspaceWindowInset, workspaceRightSafeInset(c), func() {
				place := terminalLocations[r.location]
				ui.Icon(c, workspaceIcon(place.icon)).Size(15, 15).TextColor(c.Theme().TextMuted)
				ui.Text(c, place.label).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted).Shrink(0)
				if v := r.view; v != nil {
					ui.Text(c, " / ").TextColor(c.Theme().TextMuted)
					v.buildHeader(c, p)
				}
			})
			if r.problem == "" && r.listCancel == nil && r.view != nil && r.view.screen != nil {
				pal := terminalColors(p.readingPreferences().TerminalTheme)
				pal.scoped(c, "terminal-main").Grow(1).MinWidth(0).FillHeight().Radius(workspacePaneRadius).Children(func() {
					ui.Column(c).Label("终端工作台").Fill().Radius(workspacePaneRadius).Background(pal.paper).Padding(14, 16).Gap(12).Clip().Children(func() {
						r.view.build(c, p)
					})
				})
				return
			}
			workspaceMainSurface(c, "terminal-main", "终端工作台").Padding(16).Gap(12).Children(func() {
				switch {
				case r.problem != "":
					terminalProblem(c, r.problem)
					workspaceControlIconButton(c, "retry", "重新读取终端", "refresh-cw", "secondary").OnClick(func() { r.list(p) })
				case r.listCancel != nil:
					terminalWaiting(c, "正在读取终端…")
				case len(r.terminals) == 0:
					terminalWaiting(c, "没有运行中的终端")
				case r.view == nil:
					terminalWaiting(c, "选择终端")
				default:
					r.view.build(c, p)
				}
			})
		})
	})
}

var terminalLocations = [...]struct{ label, icon string }{
	{"本机", "terminal"},
	{"远程 SSH", "globe"},
}

func (r *terminalWorkspace) buildConnectionStatus(c *ui.Context) {
	t := c.Theme()
	cfg := r.config()
	host := cfg.Host
	if host == "" {
		host = "本机"
	}
	if cfg.Host != "" {
		host = "SSH · " + cfg.Host
	}
	state, color := "已连接", t.Success
	switch v := r.view; {
	case r.listCancel != nil:
		state, color = "正在刷新", t.TextMuted
	case r.problem != "":
		state, color = "读取失败", t.Danger
	case v != nil && v.reconnecting:
		state, color = "正在重连…", t.Warning
	case v != nil && v.ctx.Err() != nil:
		state, color = "已断开", t.Danger
	case v != nil && v.screen == nil:
		state, color = "正在连接…", t.TextMuted
	}
	ui.Column(c.Key("origin")).FillWidth().Padding(2, 8, 10, 8).Gap(4).Children(func() {
		ui.Text(c, host).FillWidth().FontSize(15).FontWeight(600).SingleLine().TruncateMiddle().Tooltip(host)
		ui.Row(c).AlignItems(ui.Center).Gap(6).Children(func() {
			ui.Box(c).Size(6, 6).Radius(3).Background(color)
			ui.Text(c, state).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.TextMuted)

		})
	})
}

func (r *terminalWorkspace) buildLocationPicker(c *ui.Context, busy bool) {
	t := c.Theme()
	pal := workspacePalette(c)
	parts := ui.SegmentedBase(c.Key("location"), &r.location, len(terminalLocations))
	parts.Track.Label("连接位置").FillWidth().Padding(4).Gap(4).Radius(theme.RadiusCtrl).
		Background(pal.subtle).OnChange(func() { r.problem = "" }).Children(func() {
		for i, place := range terminalLocations {
			choice := parts.Segment(i).Label(place.label).Disabled(busy).Basis(0).Grow(1).Height(36).
				Gap(8).Radius(theme.RadiusCtrl - 2).AlignItems(ui.Center).Justify(ui.Center)
			color := t.TextMuted
			if i == r.location {
				color = t.Accent
				choice.Background(t.Surface)
			} else if !busy && choice.Hovered() {
				choice.Background(pal.hover)
			}
			choice.Children(func() {
				ui.Icon(c, workspaceIcon(place.icon)).Size(16, 16).TextColor(color)
				ui.Text(c, place.label).FontSize(workspaceFontBody).FontWeight(600).TextColor(color)
			})
		}
	})
}

func (p *NativePage) buildTerminalConnect(c *ui.Context, r *terminalWorkspace) {
	busy := r.listCancel != nil
	ui.Column(c.Key("terminal-connect")).Fill().Gap(workspaceHeaderGap).Children(func() {
		workspaceColumnToolbar(c, "terminal-connect-header", "工作台操作", workspaceLeftSafeInset(c, workspaceWindowInset), workspaceRightSafeInset(c), func() {
			workspaceControlIconButton(c, "back", "本地工作台", "chevron-left", "ghost").OnClick(p.leaveTerminalWorkspace)
		})
		workspaceMainSurface(c, "terminal-setup", "连接工作台").FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			// Keep the location switch under the pointer as the SSH field appears.
			ui.Column(c).FillWidth().MaxWidth(432).MinHeight(332).Padding(24).Gap(20).Children(func() {
				ui.Text(c, "连接已有终端").Role(ui.RoleHeading).Level(1).FontWeight(600).FontSize(22)
				r.buildLocationPicker(c, busy)
				action := "查看本机终端"
				if r.location == 1 {
					action = "连接远程主机"
					ui.Column(c).FillWidth().Gap(6).Children(func() {
						ui.Text(c, "主机地址").FontWeight(500).FontSize(workspaceFontBody)
						workspaceControlInput(c, "host", &r.host).FillWidth().Height(38).Label("SSH 主机").Placeholder("user@host").Disabled(busy).Tooltip("已信任的 SSH 主机名或 user@host").OnChange(func() { r.problem = "" })
					})
				}
				notice := "若终端服务尚未运行，将在本机启动。"
				if r.location == 1 {
					notice = "若终端服务尚未运行，将在远程主机启动。"
				}
				if r.problem != "" {
					terminalProblem(c, r.problem)
				}
				ui.Column(c).FillWidth().Gap(8).Children(func() {
					if !busy {
						ui.Text(c, notice).FontSize(workspaceFontCaption).TextColor(navigationSecondary(c)).Wrap()
					}
					ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
						if busy {
							workspaceControlButton(c, "cancel", "取消", "secondary").OnClick(r.disconnect)
						}
						p.workspaceControlAction(c, "list", action, "plug", "primary", busy, func() { r.list(p) }, r.location == 1 && strings.TrimSpace(r.host) == "").
							Height(38).Grow(1).Description(notice)
					})
				})
			})
		})
	})
}

func terminalProblem(c *ui.Context, message string) {
	ui.Text(c, message).Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(c.Theme().Danger)
}

func terminalWaiting(c *ui.Context, message string) {
	ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(12).Children(func() {
		ui.Icon(c, workspaceIcon("terminal")).Size(24, 24).TextColor(c.Theme().TextMuted)
		ui.Text(c, message).TextColor(c.Theme().TextMuted).FontSize(workspaceFontBody)
	})
}

func terminalRow(c *ui.Context, t workbench.Terminal, selected bool, open func()) {
	title := terminalTitle(t)
	statusLabel := workbench.StatusLabel(t.Status)
	row := ui.ButtonBase(c.Key("terminal:" + t.ID)).Label("查看终端 " + t.ID).Tooltip(title + " · " + t.ID).
		FillWidth().MinWidth(0).Radius(8).Padding(8).Gap(8).AlignItems(ui.Center).Selected(selected).OnClick(open)
	if selected {
		row.Background(workspacePalette(c).selection)
	} else if row.Hovered() || row.FocusVisible() {
		row.Background(c.Theme().SurfaceHover)
	}
	row.Children(func() {
		color := c.Theme().Text
		if selected {
			color = c.Theme().Accent
		}
		dotColor := c.Theme().TextMuted.Alpha(.45)
		switch t.Status {
		case "live", "running", "active", "working":
			dotColor = c.Theme().Success
		case "blocked":
			dotColor = c.Theme().Warning
		case "error":
			dotColor = c.Theme().Danger
		}
		ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dotColor)
		ui.Column(c).MinWidth(0).Grow(1).Gap(3).Children(func() {
			ui.Text(c, title).FillWidth().SingleLine().FontSize(workspaceFontBody).TextColor(color)
			if statusLabel != "" || title != t.ID {
				ui.Row(c).MinWidth(0).Gap(4).AlignItems(ui.Center).Children(func() {
					if statusLabel != "" {
						ui.Text(c, statusLabel).SingleLine().FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).Shrink(0)
					}
					if title != t.ID {
						if statusLabel != "" {
							ui.Text(c, "·").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).Shrink(0)
						}
						ui.Text(c, t.ID).SingleLine().Font(workspaceCodeFont).FontSize(11.5).TextColor(c.Theme().TextMuted).MinWidth(0).TruncateMiddle()
					}
				})
			}
		})
	})
}

func terminalTitle(t workbench.Terminal) string {
	if t.Title == "" {
		return t.ID
	}
	return t.Title
}

func (v *terminalView) buildHeader(c *ui.Context, p *NativePage) {
	title := terminalTitle(v.target)
	ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(600).Grow(1).MinWidth(0).SingleLine().Tooltip(title + " · " + v.target.ID)
	t := c.Theme()
	switch {
	case v.reconnecting:
		ui.Text(c, "正在重连…").TextColor(t.Warning).FontSize(workspaceFontBody)
	case v.ctx.Err() != nil:
		workspaceControlIconButton(c, "retry-view", "重新连接", "refresh-cw", "secondary").OnClick(func() { p.remote.watch(p, v.target) })
	case v.input == nil:
		ui.Text(c, "只读").Role(ui.RoleStatus).TextColor(t.TextMuted).FontSize(workspaceFontBody).Padding(0, 6)
		workspaceControlIconButton(c, "input", "开启输入", "terminal", "secondary", v.screen == nil || v.closing != nil).
			Tooltip("允许向终端 " + v.target.ID + " 发送按键和文本").OnClick(func() { v.enableInput(p) })
	default:
		access := "正在开启…"
		if v.inputReady {
			access = "可输入"
		}
		ui.Text(c, access).Role(ui.RoleStatus).TextColor(t.Accent).FontWeight(600).FontSize(workspaceFontBody).Padding(0, 6)
		if p.remote.config().ManualCursor(*v.screen) {
			workspaceControlButton(c, "cursor-mode", workbench.CursorModeLabel(v.applicationCursor), "ghost").
				KeepFocus().Label("切换方向键模式").Tooltip("全屏程序未响应方向键时，可切换到应用模式").OnClick(func() {
				v.applicationCursor = !v.applicationCursor
			})
		}
		workspaceControlIconButton(c, "release", "恢复只读", "eye", "secondary").KeepFocus().OnClick(v.release)
	}
	workspaceIconAction(c, "close", "停止查看", "x").OnClick(p.remote.closeView)
}

func (v *terminalView) build(c *ui.Context, p *NativePage) {
	if v.problem != "" && (v.owner == nil || !v.owner.managed) {
		terminalProblem(c, v.problem)
	}
	if v.screen == nil {
		if v.ctx.Err() == nil {
			terminalWaiting(c, "正在打开终端…")
		}
		return
	}
	v.buildScreen(c.Key(v.target.ID), p)
}
