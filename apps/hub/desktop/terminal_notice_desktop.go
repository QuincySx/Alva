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

func (p *NativePage) terminalNotice(c *ui.Context, g *terminalGroup, r *terminalWorkspace) {
	v := r.view
	exited := v.ctx.Err() != nil
	if exited && g.confirm == r {
		g.confirm = nil
	}
	confirm := g.confirm == r
	reason := strings.TrimSpace(r.problem)
	if reason == "" {
		reason = strings.TrimSpace(v.problem)
	}
	if !exited && !confirm && reason == "" {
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
	if confirm {
		title = "结束终端及运行中的程序？"
	}
	terminalToolbar(c, "notice").Label("Terminal notice").Wrap().Padding(theme.Space1, 0).Children(func() {
		dot := c.Theme().TextMuted
		if reason != "" || confirm {
			dot = c.Theme().Warning
		}
		ui.Box(c).Size(6, 6).Shrink(0).Radius(theme.RadiusPill).Background(dot)
		ui.Text(c, title).Role(ui.RoleStatus).TextColor(c.Theme().TextMuted).FontSize(theme.FontSizeBody).SingleLine().MinWidth(0).Shrink(1).Tooltip(reason)
		if confirm {
			kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", Kind: kit.Ghost, Tooltip: "取消  Esc", OnClick: func() { g.cancelClose(r) }})
			kit.Button(c, "结束终端", kit.ButtonProps{Key: "end", Kind: kit.Danger, OnClick: func() { p.closeManaged(g, r) }})
			return
		}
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
