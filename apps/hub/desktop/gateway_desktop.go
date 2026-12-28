//go:build desktop

package hubdesktop

import (
	"context"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) gatewayAction(start bool, expectedGeneration uint64) {
	if p.gatewayBusy || p.api().Gateway() == nil {
		return
	}
	p.gatewayBusy = true
	go func() {
		ctx, cancel := context.WithTimeout(p.ctx, 5*time.Second)
		defer cancel()
		credentials := ""
		var generation uint64
		var err error
		if start {
			value, e := p.api().Gateway().Start(ctx, true)
			err = e
			if err == nil {
				credentials = value.Address + "\nBearer " + value.Token
				generation = value.Generation
			}
		} else {
			err = p.api().Gateway().StopGeneration(ctx, expectedGeneration)
		}
		p.dispatch(func() {
			p.gatewayBusy = false
			p.observeGateway()
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.gatewayCredentials = credentials
			p.gatewayGeneration = generation
			p.observeGateway()
		})
	}()
}

// One-time credentials belong to the exact listener that returned them, even
// when another observer stops/restarts before this window receives its callback.
func (p *NativePage) gatewayCredentialsCurrent() bool {
	if p.gatewayCredentials == "" || p.api().Gateway() == nil {
		return false
	}
	status := p.gatewayStatus
	return status.Running && !status.Closed && !status.Stopping && status.Generation == p.gatewayGeneration
}

func (p *NativePage) observeGateway() {
	if p.api().Gateway() != nil {
		p.gatewayStatus = p.api().Gateway().Snapshot()
	}
	if !p.gatewayCredentialsCurrent() {
		p.gatewayCredentials = ""
		p.gatewayGeneration = 0
	}
}

func (p *NativePage) buildGateway(c *ui.Context) {
	settingsPageTitle(c, "Gateway", "供其他程序在本机调用已配置的模型 API。")
	if p.api().Gateway() == nil {
		kit.EmptyState(c, kit.EmptyStateProps{Title: "Gateway 暂未开放。", Icon: icon.Globe, Kind: kit.EmptyUnavailable, Key: "gateway-unavailable"}).Role(ui.RoleStatus).MinHeight(236)
		return
	}
	status := p.gatewayStatus
	settingsScroll(c, "gateway-settings-scroll", "Gateway controls").Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space6).Children(func() {
			settingsGroup(c, "gateway-listener", "本机模型 API", "", func() {
				ui.Row(c.Key("gateway-status")).FillWidth().Padding(14, 16).Radius(10).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Gap(theme.Space3).Wrap().Children(func() {
					ui.Column(c.Key("gateway-state")).Grow(1).MinWidth(160).Gap(theme.Space1).Children(func() {
						switch {
						case status.Running:
							label, tone := "运行中", kit.ToneSuccess
							if status.Stopping {
								label, tone = "正在关闭…", kit.ToneWarning
							}
							kit.Text(c, label, kit.TextProps{Tone: tone, Key: "gateway-running"}).Role(ui.RoleStatus)
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								kit.Text(c, status.Address, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "gateway-address"}).
									Label("Gateway address").Selectable()
								if status.Address != "" && !p.gatewayCredentialsCurrent() {
									workspaceIconAction(c, "gateway-copy-addr", "Copy gateway address", "copy").Tooltip("复制服务地址").OnClick(func() {
										c.WriteClipboard(status.Address)
									})
								}
							})
						case status.Closed:
							ui.Row(c.Key("gateway-closed")).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
								kit.Text(c, "本机模型 API 已关闭", kit.TextProps{Tone: kit.ToneSecondary}).Role(ui.RoleStatus)
								kit.Help(c, "再次启动", "重启应用后可再次启动本机模型 API。")
							})
						default:
							kit.Text(c, "未运行", kit.TextProps{Strong: true, Key: "gateway-stopped"}).Role(ui.RoleStatus)
							kit.Text(c, "请求会计入模型账户费用", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "usage"})
						}
					})
					switch {
					case status.Running:
						// A press belongs to this listener even if polling replaces the visible controls.
						control := workspaceControlButton(c, "gateway-stop-"+strconv.FormatUint(status.Generation, 10), "停止并取消进行中的请求", "danger", p.gatewayBusy).
							Label("Stop local model API and cancel active requests").OnClick(func() { p.gatewayAction(false, status.Generation) })
						p.locateSetting("gateway-listener", control)
					case !status.Closed:
						control := workspaceControlButton(c, "gateway-start", "同意使用模型账户并启动", "primary", p.gatewayBusy).
							Label("Approve model account usage and start local API").OnClick(func() { p.gatewayAction(true, 0) })
						p.locateSetting("gateway-listener", control)
					}
				})
			})
			if p.gatewayCredentialsCurrent() {
				settingsGroup(c, "gateway-secret", "访问凭据", "现在复制这些凭据：它们只在这个窗口显示，重启后会更换。", func() {
					workspaceControlTextArea(c, "gateway-credentials", &p.gatewayCredentials).Label("Local API credentials").ReadOnly(true).Height(80).FillWidth()
					ui.Row(c).FillWidth().Gap(8).Justify(ui.End).Wrap().Children(func() {
						lines := strings.Split(p.gatewayCredentials, "\n")
						if len(lines) > 0 && lines[0] != "" {
							addr := lines[0]
							workspaceControlIconButton(c, "gateway-copy-url", "复制地址", "copy", "secondary").Label("Copy gateway URL").OnClick(func() {
								c.WriteClipboard(addr)
							})
						}
						if len(lines) > 1 && lines[1] != "" {
							token := strings.TrimPrefix(lines[1], "Bearer ")
							workspaceControlIconButton(c, "gateway-copy-token", "复制 Token", "copy", "secondary").Label("Copy gateway token").OnClick(func() {
								c.WriteClipboard(token)
							})
						}
					})
				})
			}
		})
	})
}
