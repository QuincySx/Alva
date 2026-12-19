//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func formatModelPriceCompact(promptPer1M, completionPer1M float64) string {
	if promptPer1M <= 0 && completionPer1M <= 0 {
		return ""
	}
	return fmt.Sprintf("$%s/$%s /M", formatUSDNumber(promptPer1M), formatUSDNumber(completionPer1M))
}

func formatUSDNumber(v float64) string {
	switch {
	case v == 0:
		return "0"
	case v < 0.01:
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.4f", v), "0"), ".")
	case v < 10:
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.2f", v), "0"), ".")
	default:
		return strings.TrimRight(strings.TrimRight(fmt.Sprintf("%.1f", v), "0"), ".")
	}
}

func openRouterSummary(opts hub.ProviderOptions) string {
	or := opts.OpenRouter
	if or == nil {
		return ""
	}
	var parts []string
	if or.ZeroDataRetention {
		parts = append(parts, "仅 ZDR 零数据保留")
	}
	if or.AllowFallbacks != nil && !*or.AllowFallbacks {
		parts = append(parts, "禁止回退")
	}
	switch or.Sort {
	case "price":
		parts = append(parts, "价格优先")
	case "throughput":
		parts = append(parts, "吞吐优先")
	case "latency":
		parts = append(parts, "延迟优先")
	}
	if len(or.Order) > 0 {
		parts = append(parts, "优先："+strings.Join(or.Order, ", "))
	}
	if len(or.Only) > 0 {
		parts = append(parts, "仅限："+strings.Join(or.Only, ", "))
	}
	if len(or.Ignore) > 0 {
		parts = append(parts, "排除："+strings.Join(or.Ignore, ", "))
	}
	return strings.Join(parts, " · ")
}

func (p *NativePage) buildOpenRouterOptions(c *ui.Context, busy bool) {
	v := &p.connections
	t := c.Theme()
	summary := openRouterSummary(v.buildProviderOptions())
	ui.Column(c.Key("openrouter-options-section")).FillWidth().Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("openrouter-options-toggle-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			glyph := "chevron-right"
			if v.orOpen {
				glyph = "chevron-down"
			}
			connectionButton(c, "openrouter-options-toggle", "上游路由与隐私", glyph, busy).
				Label("OpenRouter provider options toggle").Expanded(v.orOpen).
				Tooltip("可选配置 OpenRouter 零数据保留（ZDR）、上游排序与服务商过滤。").
				OnClick(func() { v.orOpen = !v.orOpen })
			if !v.orOpen {
				hint := summary
				if hint == "" {
					hint = "ZDR / 优先服务商（可选）"
				}
				ui.Text(c, hint).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
			}
		})
		if !v.orOpen {
			return
		}
		ui.Column(c.Key("openrouter-options")).Label("OpenRouter provider options").FillWidth().Gap(theme.Space2).
			Padding(theme.Space3).Radius(10).Background(workspacePalette(c).subtle).
			DrawOver(func(painter *ui.Painter, r ui.Rect) { painter.Stroke(r, t.Border.Alpha(.7), 10, 1) }).Children(func() {
			kit.SettingRow(c, kit.SettingRowProps{
				Title:    "仅零数据保留（ZDR）",
				Subtitle: "仅路由至承诺不留存请求数据的上游服务商",
				Key:      "or-zdr",
			}, func() {
				kit.Switch(c, &v.orZDR, "OpenRouter Zero Data Retention", kit.SwitchProps{Disabled: busy, Key: "switch"})
			})
			kit.SettingRow(c, kit.SettingRowProps{
				Title:    "允许回退其他服务商",
				Subtitle: "主选上游不可用时自动切换至其他兼容上游",
				Key:      "or-fallbacks",
			}, func() {
				kit.Switch(c, &v.orAllowFallbacks, "OpenRouter allow fallbacks", kit.SwitchProps{Disabled: busy, Key: "switch"})
			})
			ui.Row(c.Key("or-sort-row")).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
				ui.Column(c.Key("sort")).Basis(0).Grow(1).MinWidth(0).Gap(6).Children(func() {
					ui.Text(c, "上游排序偏好").FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.4).TextColor(t.TextMuted)
					kit.Select(c, &v.orSort, []kit.Option[string]{
						{Value: "", Label: "默认"},
						{Value: "price", Label: "价格最低"},
						{Value: "throughput", Label: "吞吐最高"},
						{Value: "latency", Label: "延迟最低"},
					}, kit.SelectProps{Label: "OpenRouter provider sort", Disabled: busy, Key: "select"})
				})
				ui.Column(c.Key("order")).Basis(0).Grow(1).MinWidth(0).Gap(6).Children(func() {
					ui.Text(c, "优先服务商（逗号分隔）").FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.4).TextColor(t.TextMuted)
					workspaceControlInput(c, "or-order", &v.orOrder).Label("OpenRouter provider order").
						Placeholder("如 Anthropic, Amazon Bedrock").FillWidth().Disabled(busy)
				})
			})
			ui.Row(c.Key("or-filter-row")).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
				ui.Column(c.Key("only")).Basis(0).Grow(1).MinWidth(0).Gap(6).Children(func() {
					ui.Text(c, "仅允许服务商").FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.4).TextColor(t.TextMuted)
					workspaceControlInput(c, "or-only", &v.orOnly).Label("OpenRouter provider only").
						Placeholder("留空不限，如 Anthropic").FillWidth().Disabled(busy)
				})
				ui.Column(c.Key("ignore")).Basis(0).Grow(1).MinWidth(0).Gap(6).Children(func() {
					ui.Text(c, "排除服务商").FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.4).TextColor(t.TextMuted)
					workspaceControlInput(c, "or-ignore", &v.orIgnore).Label("OpenRouter provider ignore").
						Placeholder("留空不排除，如 Together").FillWidth().Disabled(busy)
				})
			})
		})
	})
}

// deleteConnectionModel removes one model directly from a saved connection
// while preserving keys, headers, and ProviderOptions.
func (p *NativePage) deleteConnectionModel(entry hub.ModelConnection, modelID string) {
	v := &p.connections
	if p.Service.Connections == nil || v.connectionWriteBlocked() {
		return
	}
	models := make([]hub.ConnectionModel, 0, len(entry.Models))
	for _, m := range entry.Models {
		if m.ID != modelID {
			models = append(models, m)
		}
	}
	if len(models) == len(entry.Models) {
		return
	}
	update := hub.ConnectionUpdate{
		ID: entry.ID, ExpectedRevision: entry.Revision, Name: entry.Name, Protocol: entry.Protocol,
		Endpoint: entry.Endpoint, CatalogURL: entry.CatalogURL, Auth: entry.Auth, Enabled: entry.Enabled,
		Models: models, ProviderOptions: entry.ProviderOptions.Clone(),
	}
	v.saving, v.problem = true, ""
	go func() {
		_, err := p.Service.Connections.Save(p.ctx, update)
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				v.connectionWriteError("移除模型", err)
				return
			}
			p.observeConnections()
		})
	}()
}

// probeSavedConnection runs TestConnection inline from the Manager details pane
// so users don't have to open the Edit Connection modal just to check status.
func (p *NativePage) probeSavedConnection(entry hub.ModelConnection) {
	v := &p.connections
	if p.Service.Connections == nil || v.connectionWriteBlocked() || v.managerProbeBusy {
		return
	}
	draft := hub.ConnectionUpdate{
		ID: entry.ID, ExpectedRevision: entry.Revision, Name: entry.Name, Protocol: entry.Protocol,
		Endpoint: entry.Endpoint, CatalogURL: entry.CatalogURL, Auth: entry.Auth, Enabled: entry.Enabled,
		Models: append([]hub.ConnectionModel(nil), entry.Models...), ProviderOptions: entry.ProviderOptions.Clone(),
	}
	v.managerProbeID = entry.ID
	v.managerProbeBusy = true
	v.managerProbeError = ""
	go func() {
		_, err := p.Service.Connections.TestConnection(p.ctx, draft)
		p.dispatch(func() {
			v.managerProbeBusy = false
			if v.managerProbeID != entry.ID {
				return
			}
			if err != nil {
				v.managerProbeError = connectionProbeError(err)
			}
			p.observeConnections()
		})
	}()
}
