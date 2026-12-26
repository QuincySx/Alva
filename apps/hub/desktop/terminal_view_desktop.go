//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/ui/kit"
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
		cfg := r.config()
		host := cfg.Host
		if host == "" {
			host = "本机"
		} else {
			host = "SSH · " + host
		}
		const sidebar = workspaceSidebarWidth
		ui.Column(c.Key("herdr-sidebar")).Width(sidebar).FillHeight().Gap(workspaceHeaderGap).Children(func() {
			workspaceColumnToolbar(c, "herdr-actions", "工作台操作", workspaceLeftSafeInset(c, workspaceWindowInset), workspaceWindowInset, func() {
				workspaceControlIconButton(c, "back", "本地工作台", "chevron-left", "ghost").Tooltip("断开并返回本地工作台").OnClick(p.leaveTerminalWorkspace)
			})
			workspaceNavigationSurface(c, "herdr-list", "终端列表").FillWidth().Padding(12, 8).Gap(8).Children(func() {
				ui.Row(c).FillWidth().Gap(8).Padding(0, 4).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, workspaceIcon("terminal")).Size(16, 16).TextColor(c.Theme().Accent)
					ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, host).FontSize(workspaceFontBody).FontWeight(600).SingleLine().Tooltip(host)
						service := cfg.Backend
						if service == "hc" {
							service = "herdr-core"
						}
						ui.Text(c, service).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
					})
					workspaceIconAction(c, "refresh", "刷新终端列表", "refresh-cw").Disabled(r.listCancel != nil).OnClick(func() { r.list(p) })
				})
				ui.Scroll(c.Key("herdr-targets")).FillWidth().Grow(1).MinHeight(0).Children(func() {
					ui.Column(c).FillWidth().Gap(2).Children(func() {
						for _, target := range r.terminals {
							selected := r.view != nil && r.view.target.ID == target.ID
							terminalRow(c, target, selected, func() { r.watch(p, target) })
						}
					})
				})
				workspaceControlIconButton(c, "disconnect", "切换工作台", "plug", "ghost").FillWidth().OnClick(r.disconnect)
			})
		})
		ui.Column(c.Key("herdr-body")).Grow(1).MinWidth(0).FillHeight().Gap(workspaceHeaderGap).Children(func() {
			workspaceColumnToolbar(c, "herdr-header", "终端操作", workspaceWindowInset, workspaceRightSafeInset(c), func() {
				if v := r.view; v != nil {
					v.buildHeader(c, p)
				} else {
					ui.Text(c, fmt.Sprintf("终端 · %d", len(r.terminals))).FontSize(workspaceFontBody).FontWeight(600)
				}
			})
			if r.problem == "" && r.listCancel == nil && r.view != nil && r.view.screen != nil {
				pal := terminalColors(p.readingPreferences().TerminalTheme)
				pal.scoped(c, "herdr-main").Grow(1).MinWidth(0).FillHeight().Children(func() {
					ui.Column(c).Label("终端工作台").Fill().Radius(workspacePaneRadius).Background(pal.paper).Padding(14, 16).Gap(12).Clip().Children(func() {
						r.view.build(c, p)
					})
				})
				return
			}
			workspaceMainSurface(c, "herdr-main", "终端工作台").Padding(16).Gap(12).Children(func() {
				switch {
				case r.problem != "":
					terminalProblem(c, r.problem)
				case r.listCancel != nil:
					terminalWaiting(c, "正在读取终端…")
				case len(r.terminals) == 0:
					terminalWaiting(c, "没有运行中的终端")
				case r.view == nil:
					terminalWaiting(c, "未选择终端")
				default:
					r.view.build(c, p)
				}
			})
		})
	})
}

func (p *NativePage) buildTerminalConnect(c *ui.Context, r *terminalWorkspace) {
	busy := r.listCancel != nil
	t := c.Theme()
	ui.Column(c.Key("herdr-connect")).Fill().Gap(workspaceHeaderGap).Children(func() {
		workspaceColumnToolbar(c, "herdr-connect-header", "工作台操作", workspaceLeftSafeInset(c, workspaceWindowInset), workspaceRightSafeInset(c), func() {
			workspaceControlIconButton(c, "back", "本地工作台", "chevron-left", "ghost").OnClick(p.leaveTerminalWorkspace)
		})
		cardBorder := t.Border.Alpha(.65)
		workspaceMainSurface(c, "herdr-setup", "连接工作台").FillWidth().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Column(c).FillWidth().MaxWidth(420).Padding(24).Gap(16).Radius(12).
				Background(workspacePalette(c).subtle.Alpha(.38)).
				DrawOver(func(painter *ui.Painter, rect ui.Rect) {
					painter.Stroke(rect, cardBorder, 12, 1)
				}).Children(func() {
				ui.Row(c).Gap(10).AlignItems(ui.Center).Children(func() {
					ui.Icon(c, workspaceIcon("terminal")).Size(24, 24).TextColor(t.Accent)
					ui.Text(c, "连接 herdr").FontWeight(600).FontSize(workspaceFontHeading)
				})
				choice := func(key, label string, index *int, labels []string, tip string) {
					ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Children(func() {
						ui.Text(c, label).FontSize(workspaceFontBody).Grow(1)
						seg := kit.Segmented(c, index, labels, kit.SegmentedProps{Key: key, Label: label, Disabled: []bool{busy, busy}}).OnChange(func() { r.problem = "" })
						if tip != "" {
							kit.Tooltip(c, seg, tip)
						}
					})
				}
				choice("location", "连接位置", &r.location, []string{"本机", "远程 SSH"}, "")
				if r.location == 1 {
					workspaceControlInput(c, "host", &r.host).FillWidth().Label("SSH 主机").Placeholder("user@host").Disabled(busy).Tooltip("已信任的 SSH 主机").OnChange(func() { r.problem = "" })
				}
				choice("backend", "服务", &r.backend, []string{"herdr", "herdr-core"}, "连接 herdr-core 时可能按需启动所选主机上的服务")
				if r.problem != "" {
					terminalProblem(c, r.problem)
				}
				ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Children(func() {
					if busy {
						workspaceControlButton(c, "cancel", "取消", "secondary").OnClick(r.disconnect)
					}
					p.workspaceControlAction(c, "list", "连接并读取终端列表", "plug", "primary", busy, func() { r.list(p) }, r.location == 1 && strings.TrimSpace(r.host) == "")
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
	active := t.Status == "live" || t.Status == "running" || t.Status == "active" || strings.Contains(statusLabel, "运行")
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
		if active {
			dotColor = c.Theme().Success
		}
		ui.Column(c).MinWidth(0).Grow(1).Gap(3).Children(func() {
			ui.Row(c).MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dotColor)
				ui.Text(c, title).SingleLine().FontSize(workspaceFontBody).TextColor(color).MinWidth(0).Grow(1)
			})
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
		if selected {
			ui.Icon(c, workspaceIcon("eye")).Size(14, 14).TextColor(color)
		}
	})
}

func terminalTitle(t workbench.Terminal) string {
	if t.Title == "" {
		return t.ID
	}
	return t.Title
}

func terminalModePill(c *ui.Context, label string, fg, bg ui.Color, dot bool) {
	ui.Row(c.Key("mode-pill")).Shrink(0).Height(22).Padding(0, 8).Gap(5).Radius(theme.RadiusPill).
		Background(bg).AlignItems(ui.Center).Children(func() {
		if dot {
			ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(fg)
		}
		ui.Text(c, label).FontSize(workspaceFontCaption).FontWeight(500).LineHeight(1.3).TextColor(fg).SingleLine()
	})
}

func (v *terminalView) buildHeader(c *ui.Context, p *NativePage) {
	title := terminalTitle(v.target)
	if v.owner != nil && v.owner.config().Host != "" {
		host := v.owner.config().Host
		title = "SSH · " + host + " / " + title
	}
	ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(600).Grow(1).MinWidth(0).SingleLine().Tooltip(v.target.ID)
	t := c.Theme()
	if v.reconnecting {
		terminalModePill(c, "正在重连…", t.Warning, t.Warning.Alpha(.15), false)
	} else if v.ctx.Err() != nil {
		terminalModePill(c, "已断开", t.Danger, t.Danger.Alpha(.14), false)
	} else if v.input == nil {
		terminalModePill(c, "只读", t.TextMuted, workspacePalette(c).subtle, false)
		workspaceControlIconButton(c, "input", "开启输入", "pencil", "secondary", v.screen == nil || v.closing != nil).
			Tooltip("允许向终端 " + v.target.ID + " 发送按键和文本").OnClick(func() { v.enableInput(p) })
	} else {
		terminalModePill(c, "输入中", t.Accent, t.Accent.Alpha(.14), true)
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
