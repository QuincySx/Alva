//go:build desktop

package hubdesktop

import (
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func terminalToolbar(c *ui.Context, key string) ui.Element {
	return ui.Row(c.Key(key)).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(theme.Space1)
}

func (g *terminalGroup) cancelClose(r *terminalWorkspace) {
	if g.confirm != r || g.active != r {
		return
	}
	g.confirm = nil
	r.takeFocus = true
	if r.view != nil {
		if r.view.history.search {
			r.view.history.focus = true
		} else {
			r.view.focus = true
		}
	}
}

// Set by the macOS packager. The development channel label is independent
// of runtime diagnostics, which can also be off in a Debug build.
var buildChannel string

func (p *NativePage) buildTerminalCloseDialog(c *ui.Context) {
	g := p.currentGroup()
	if g == nil || g.confirm == nil || g.confirm != g.active {
		return
	}
	r := g.confirm
	if r.view == nil || r.view.ctx.Err() != nil {
		g.confirm = nil
		return
	}
	cancel := func() { g.cancelClose(r) }
	end := func() {
		if p.currentGroup() == g && g.confirm == r && g.active == r && r.view != nil && r.view.ctx.Err() == nil {
			p.closeManaged(g, r)
		}
	}
	t := c.Theme()
	open := true
	kit.Dialog(c.Key("terminal-close-"+r.tabKey), &open, kit.DialogProps{
		Label: "Close terminal dialog", Width: 408, OnDismiss: cancel,
		Header: func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				kit.Icon(c, icon.Warning, kit.IconProps{}).Size(20, 20).TextColor(t.Danger)
				title := "要结束此终端吗？"
				if label := g.tabLabels()[r]; label != "终端" {
					title = "要结束「" + label + "」吗？"
				}
				ui.Text(c, title).Grow(1).MinWidth(0).Wrap().FontSize(17).FontWeight(600)
				if buildChannel == "debug" {
					ui.Text(c, "Alva Debug").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Shrink(0)
				}
			})
		},
		Footer: func() {
			kit.DialogFooter(c, func() {
				kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", OnClick: cancel}).MinWidth(76).AutoFocus()
				button := kit.Button(c, "结束终端", kit.ButtonProps{Key: "end", Kind: kit.Primary, OnClick: end}).MinWidth(92)
				fill := t.Danger
				if button.Pressed() {
					fill = fill.Mix(t.Text, .22)
				} else if button.Hovered() {
					fill = fill.Mix(t.Text, .1)
				}
				button.Background(fill).TextColor(t.Surface)
			}).Margin(theme.Space2, 0, 0, 0)
		},
	}, func() {
		ui.Text(c, "正在运行的程序也会终止，未保存的更改可能会丢失。").FillWidth().Wrap().FontSize(workspaceFontBody).LineHeight(1.55).TextColor(t.TextMuted)
	})
}

func (p *NativePage) terminalNotice(c *ui.Context, g *terminalGroup, r *terminalWorkspace) {
	v := r.view
	exited := v.ctx.Err() != nil
	reason := strings.TrimSpace(r.problem)
	if reason == "" {
		reason = strings.TrimSpace(v.problem)
	}
	if !exited && reason == "" {
		return
	}
	title := "已退出"
	if reason != "" {
		title = "连接中断"
		if v.screen == nil {
			title = "启动失败"
		}
		if !exited || r.unavailable {
			title = reason
		}
	}
	terminalToolbar(c, "notice").Label("Terminal notice").Wrap().Padding(theme.Space1, 0).Children(func() {
		dot := c.Theme().TextMuted
		if reason != "" {
			dot = c.Theme().Warning
		}
		ui.Box(c).Size(6, 6).Shrink(0).Radius(theme.RadiusPill).Background(dot)
		ui.Text(c, title).Role(ui.RoleStatus).TextColor(c.Theme().TextMuted).FontSize(theme.FontSizeBody).SingleLine().MinWidth(0).Shrink(1).Tooltip(reason)
		if !exited || r.unavailable {
			return
		}
		if r.launchConfig.Vendor != "" && (r.launchConfig.Vendor != "antigravity-cli" || r.launchConfig.SessionID != "") {
			label := "恢复会话"
			if r.launchConfig.SessionID == "" {
				label = "选择历史会话"
			}
			kit.Button(c, label, kit.ButtonProps{Key: "resume", Kind: kit.Ghost, Icon: icon.Clock, OnClick: func() { cfg := r.launchConfig; cfg.Resume = true; p.replaceTerminal(g, r, cfg) }})
		}
		kit.IconButton(c, icon.Plus, "新建终端", kit.IconButtonProps{Key: "new", OnClick: func() {
			cfg := r.launchConfig
			cfg.SessionID = ""
			cfg.Resume = false
			p.replaceTerminal(g, r, cfg)
		}}).AlignSelf(ui.Center)
	})
}
