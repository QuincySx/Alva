//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

var connectionModelFilters = []string{"全部", "已启用", "未启用"}

func (v *modelConnectionsPane) selectConnection(id string) {
	if v.selected != id {
		v.selected, v.modelQuery, v.modelFilter, v.modelGroup, v.accessOpen = id, "", "", "", false
	}
}

func (v *modelConnectionsPane) connectionDisplayName(id, original string) string {
	if name := workspaceModelConnectionNames(v.entries)[id]; name != "" {
		return name
	}
	return original
}

// filterConnectionModels preserves the saved list order while narrowing it by
// the model's enabled flag and the user's search text.
func filterConnectionModels(models []hub.ConnectionModel, filter, query string) []hub.ConnectionModel {
	query = strings.ToLower(strings.TrimSpace(query))
	var visible []hub.ConnectionModel
	for _, model := range models {
		if filter == "已启用" && !model.Enabled || filter == "未启用" && model.Enabled {
			continue
		}
		if query != "" && !strings.Contains(strings.ToLower(model.ID+" "+model.Name), query) {
			continue
		}
		visible = append(visible, model)
	}
	return visible
}

func connectionModelDisplayName(model hub.ConnectionModel) string {
	if model.Name != "" {
		return model.Name
	}
	return model.ID
}

// The visual comparison removes name styling only. The stored ID still owns
// routing, case-sensitive lookup and every row action.
func connectionModelNameKey(name string) string {
	return strings.Map(func(r rune) rune {
		if unicode.IsSpace(r) || unicode.Is(unicode.Dash, r) {
			return -1
		}
		return unicode.ToLower(r)
	}, name)
}

func connectionAvatar(c *ui.Context, name string, size float32) {
	t := c.Theme()
	ui.Box(c).Size(size, size).Shrink(0).Radius(8).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Justify(ui.Center).
		DrawOver(func(painter *ui.Painter, r ui.Rect) { painter.Stroke(r, t.Border, 8, 1) }).Children(func() {
		ui.Text(c, connectionInitial(name)).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).TextColor(t.TextMuted)
	})
}

// connectionAccessSummary shows the saved authentication and redacted key order.
func connectionAccessSummary(entry hub.ModelConnection) string {
	if entry.Auth == "none" {
		return "无需认证"
	}
	count := len(entry.KeyHints)
	if count == 0 && entry.HasAPIKey {
		count = 1
	}
	if count == 0 {
		return "未设置密钥"
	}
	hint := ""
	if len(entry.KeyHints) > 0 {
		hint = entry.KeyHints[0]
	}
	text := "主密钥 " + connectionKeyName(hint, 0)
	if count > 1 {
		text += fmt.Sprintf(" · 备用 %d 个", count-1)
	}
	return text
}

// saveConnectionModelEnabled persists one model's enabled flag through the
// ordinary revision-checked save; keys and headers stay untouched.
func (p *NativePage) saveConnectionModelEnabled(entry hub.ModelConnection, modelID string, enabled bool) {
	v := &p.connections
	if p.api().Connections() == nil || v.connectionWriteBlocked() {
		return
	}
	update := hub.ConnectionUpdate{ID: entry.ID, ExpectedRevision: entry.Revision, Name: entry.Name, Protocol: entry.Protocol,
		Endpoint: entry.Endpoint, CatalogURL: entry.CatalogURL, ProxyURL: entry.ProxyURL, Auth: entry.Auth, Enabled: entry.Enabled,
		Models: append([]hub.ConnectionModel(nil), entry.Models...), ProviderOptions: entry.ProviderOptions.Clone()}
	for i := range update.Models {
		if update.Models[i].ID == modelID {
			update.Models[i].Enabled = enabled
		}
	}
	v.saving, v.problem = true, ""
	go func() {
		_, err := p.api().Connections().Save(p.ctx, update)
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				v.connectionWriteError("更新模型", err)
				return
			}
			p.observeConnections()
			p.refreshPresentation()
		})
	}()
}

func (p *NativePage) buildConnectionManager(c *ui.Context) {
	v := &p.connections
	t := c.Theme()
	names := workspaceModelConnectionNames(v.entries)
	hasLocal := p.api().LocalEngines() != nil
	hasConnectors := p.connectorsAvailable()
	showConnectors := hasConnectors && v.connectors.selected
	showLocal := !showConnectors && hasLocal && (v.localSelected || len(v.entries) == 0)
	ui.Row(c).Label("Connection manager").FillWidth().Grow(1).MinHeight(0).Gap(20).Children(func() {
		if len(v.entries) != 0 || hasLocal || hasConnectors {
			ui.Column(c.Key("connection-list")).Label("Connection list").Basis(212).Grow(0).Shrink(0).FillHeight().MinHeight(0).
				Padding(0, 14, 0, 0).Gap(theme.Space2).DrawOver(func(painter *ui.Painter, r ui.Rect) {
				painter.Line(r.X+r.W-.5, r.Y, r.X+r.W-.5, r.Y+r.H, 1, t.Border.Alpha(.6))
			}).Children(func() {
				ui.Row(c).Label("My connections").FillWidth().AlignItems(ui.Center).Shrink(0).Gap(theme.Space2).Children(func() {
					ui.Text(c, "API 连接").Role(ui.RoleHeading).Level(2).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).
						LineHeight(theme.LineNormal).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
					if !v.connectionWriteBlocked() || len(v.entries) != 0 {
						control := workspaceControlIconButton(c, "connection-list-add", "添加连接", "plus", "ghost", v.connectionWriteBlocked()).
							AlignSelf(ui.Center).OnClick(p.startConnectionCreate)
						p.locateSetting("models-add-connection", control)
					}
				})
				if len(v.entries) != 0 {
					ui.Scroll(c.Key("connections-list")).Label("Connections list viewport").Shrink(1).MinHeight(0).FillWidth().Children(func() {
						ui.Column(c).FillWidth().Gap(theme.Space1).Children(func() {
							for _, entry := range v.entries {
								name := names[entry.ID]
								row := connectionNavigationRow(c, entry.ID, name, "Connection "+name, !showLocal && !showConnectors && entry.ID == v.selected, !entry.Enabled, v.saving)
								if !entry.Enabled {
									row.Description("连接已停用")
								}
								row.OnClick(func() {
									v.localSelected = false
									v.connectors.selected = false
									v.selectConnection(entry.ID)
									v.deleteReview, v.problem = false, ""
								})
							}
						})
					})
				}
				if hasLocal {
					kit.Divider(c, false).Shrink(0)
					connectionNavigationRow(c, "local-engines", localAIToolsTitle, "Local agent settings", showLocal, false, v.saving).OnClick(func() {
						v.localSelected = true
						v.connectors.selected = false
						v.accessOpen = false
						v.deleteReview, v.problem = false, ""
					})
				}
				if hasConnectors {
					kit.Divider(c, false).Shrink(0)
					connectionNavigationRow(c, "external-connectors", externalConnectorsTitle, "External IM connectors", showConnectors, false, v.saving).OnClick(func() {
						v.connectors.selected = true
						v.localSelected = false
						v.accessOpen = false
						v.deleteReview, v.problem = false, ""
						p.reloadConnectors()
					})
				}
			})
		}
		ui.Column(c).Label("Connection models").Grow(1).MinWidth(0).FillHeight().Padding(0).Gap(12).Children(func() {
			if showConnectors {
				p.buildExternalConnectors(c)
				return
			}
			if showLocal {
				p.buildLocalEngines(c)
				return
			}
			entry, ok := p.selectedConnection()
			if !ok {
				if len(v.entries) == 0 && !v.loading {
					p.buildConnectionEmpty(c)
				}
				return
			}
			ui.Scroll(c.Key("connection-detail-" + entry.ID)).Label("Connection details viewport").FillWidth().Grow(1).MinHeight(0).Children(func() {
				p.buildConnectionDetail(c, entry, names[entry.ID])
			})
		})
	})
}

func (p *NativePage) startConnectionCreate() {
	v := &p.connections
	v.mode, v.deleteReview, v.problem = "sources", false, ""
	v.sourceQueries, v.sourceKind = [2]string{}, 0
}

// buildConnectionEmpty offers the first API connection in the detail pane.
func (p *NativePage) buildConnectionEmpty(c *ui.Context) {
	v := &p.connections
	if v.connectionWriteBlocked() {
		return
	}
	ui.Column(c).Label("No connections").FillWidth().MaxWidth(600).Gap(theme.Space2).Padding(theme.Space1, 0, 0).Children(func() {
		ui.Text(c, "还没有模型连接").Role(ui.RoleHeading).Level(2).FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5).Wrap()
		control := workspaceControlIconButton(c, "connection-empty-add", "添加连接", "plus", "primary", v.saving).
			OnClick(p.startConnectionCreate)
		p.locateSetting("models-add-connection", control)
	})
}

func (p *NativePage) buildConnectionDetail(c *ui.Context, entry hub.ModelConnection, name string) {
	status := p.connectionCatalogStatus(c, entry)
	ui.Column(c).FillWidth().Shrink(0).MinWidth(0).Padding(0, theme.Space2, theme.Space2, 0).Gap(theme.Space3).Children(func() {
		p.buildConnectionDetailHeader(c, entry, name)
		for _, notice := range connectionNotices(entry) {
			connectionNotice(c, notice, c.Theme().Warning)
		}
		if p.connections.accessOpen {
			p.buildConnectionAccess(c, entry, status)
		} else if status.attention {
			connectionNotice(c, status.text, status.color)
		}
		p.buildConnectionModelList(c, entry)
	})
}

// connectionNotices describes missing configuration for the saved connection.
func connectionNotices(entry hub.ModelConnection) []string {
	var notices []string
	enabled := 0
	for _, model := range entry.Models {
		if model.Enabled {
			enabled++
		}
	}
	switch {
	case !entry.Enabled:
	case len(entry.Models) == 0:
		notices = append(notices, "还没有添加模型")
	case enabled == 0:
		notices = append(notices, "还没有启用的模型")
	}
	if preset, ok := connectionPresetForEndpoint(entry.Endpoint); ok && !preset.optionalKey && !entry.HasAPIKey {
		notices = append(notices, "未设置 "+preset.name+" 的 API Key")
	}
	return notices
}

func connectionNotice(c *ui.Context, text string, color ui.Color) {
	ui.Row(c).Label("Connection notice").FillWidth().Padding(8, 12).Gap(theme.Space2).Radius(8).
		Background(color.Alpha(.08)).AlignItems(ui.Center).Children(func() {
		ui.Icon(c, workspaceIcon("triangle-alert")).Size(14, 14).Shrink(0).TextColor(color)
		ui.Text(c, text).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.45).Grow(1).MinWidth(0).Wrap()
	})
}

func (p *NativePage) buildConnectionDetailHeader(c *ui.Context, entry hub.ModelConnection, displayName string) {
	v := &p.connections
	t := c.Theme()
	locked := v.connectionWriteBlocked()
	ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Start).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
			ui.Text(c, displayName).Role(ui.RoleHeading).Level(2).FontSize(workspaceFontHeading).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal).Wrap()
			status := "连接已停用"
			if entry.Enabled {
				status = "连接已启用"
			}
			ui.Text(c, connectionProtocolLabel(entry.Protocol)+" · "+status).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(t.TextMuted).Wrap()
			glyph := icon.ChevronRight
			if v.accessOpen {
				glyph = icon.ChevronDown
			}
			kit.Button(c, "连接详情", kit.ButtonProps{Kind: kit.Ghost, Icon: glyph, Key: "connection-access-details",
				OnClick: func() {
					v.accessOpen = !v.accessOpen
					if !v.accessOpen {
						v.deleteReview = false
					}
				},
			}).Label("Connection access details").Expanded(v.accessOpen).Height(28).Padding(0, 6, 0, 0)
		})
		workspaceControlButton(c, "connection-edit", "编辑连接", "ghost", locked).Label("Edit connection").TextColor(t.Text).
			Shrink(0).Tooltip("编辑端点和认证").OnClick(func() { p.editConnection(entry) })
	})
}

type connectionCatalogStatus struct {
	text, icon, when string
	color            ui.Color
	attention        bool
}

const (
	connectionCatalogUnchecked = "尚未检查模型列表"
	connectionCatalogStale     = "配置已修改，请重新检查模型列表"
)

func (p *NativePage) connectionCatalogStatus(c *ui.Context, entry hub.ModelConnection) connectionCatalogStatus {
	t := c.Theme()
	result, revision, found := p.api().Connections().LastTest(entry.ID)
	if !found {
		return connectionCatalogStatus{text: connectionCatalogUnchecked, color: t.TextMuted}
	}
	if revision != entry.Revision {
		return connectionCatalogStatus{text: connectionCatalogStale, color: t.Warning}
	}
	return connectionModelListStatus(t, result)
}

func connectionModelListStatus(t *ui.Theme, result hub.ConnectionTest) connectionCatalogStatus {
	status := connectionCatalogStatus{when: connectionTestTime(result.At)}
	keys := len(result.Keys)
	switch passed := connectionTestPassedCount(result.Keys); {
	case passed == 0:
		status.text, status.icon, status.color, status.attention = "未能读取模型列表", "triangle-alert", t.Danger, true
		if keys > 1 {
			status.text = "所有密钥都未能读取模型列表"
		}
	case keys == 1:
		status.text, status.icon, status.color = fmt.Sprintf("已收到模型列表（%d 个模型）", result.ModelCount), "check", t.Success
		if result.ModelCount == 0 {
			status.text = "服务商返回了空的模型列表"
		}
		if status.when != "" {
			status.when = fmt.Sprintf("%s · 耗时 %d ms", status.when, result.Keys[0].LatencyMS)
		}
	case passed == keys:
		status.text, status.icon, status.color = fmt.Sprintf("%d 个密钥都收到了模型列表", keys), "check", t.Success
	default:
		status.text = fmt.Sprintf("%d / %d 个密钥收到了模型列表", passed, keys)
		status.icon, status.color, status.attention = "triangle-alert", t.Warning, true
	}
	return status
}

func (p *NativePage) buildConnectionAccess(c *ui.Context, entry hub.ModelConnection, status connectionCatalogStatus) {
	v := &p.connections
	t := c.Theme()
	locked := v.connectionWriteBlocked()
	result := status.text
	if status.when != "" {
		result += " · " + status.when
	}
	rows := []struct {
		label, value string
		color        ui.Color
	}{{"认证", connectionAccessSummary(entry), t.Text}, {"端点", entry.Endpoint, t.Text}, {"模型列表", result, status.color}}
	if summary := openRouterSummary(entry.ProviderOptions); summary != "" {
		rows = append(rows, struct {
			label, value string
			color        ui.Color
		}{"路由", summary, t.Text})
	}
	ui.Column(c).Label("Connection access").FillWidth().Padding(8, 0).Children(func() {
		for _, row := range rows {
			ui.Row(c.Key(row.label)).FillWidth().MinHeight(theme.Space6).Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
				ui.Text(c, row.label).FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(t.TextMuted).Width(48).Shrink(0)
				ui.Text(c, row.value).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).TextColor(row.color).Grow(1).MinWidth(0).Wrap()
			})
		}
		if v.managerProbeID == entry.ID && v.managerProbeError != "" {
			ui.Text(c, v.managerProbeError).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
		}
		ui.Row(c).Label("Connection detail actions").FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			probing := v.managerProbeBusy && v.managerProbeID == entry.ID
			kit.Button(c, "检查模型列表", kit.ButtonProps{Kind: kit.Ghost, Key: "open-catalog-test", Busy: probing, Disabled: locked || v.managerProbeBusy,
				Tooltip: "检查服务商能否返回模型列表并保存检查结果",
				OnClick: func() { p.probeSavedConnection(entry) },
			}).Label("Open model list check").Height(workspaceNavigationRowHeight)
			ui.Box(c).Grow(1)
			label := "启用连接"
			if entry.Enabled {
				label = "停用连接"
			}
			workspaceControlButton(c, "connection-toggle", label, "ghost", locked).Label("Toggle connection enabled").OnClick(func() { p.changeConnectionEnabled(entry) })
			workspaceControlIconButton(c, "connection-delete", "删除连接", "trash-2", "ghost", locked).Label("Delete connection").OnClick(func() {
				v.deleteReview, v.deleteID, v.deleteRevision = true, entry.ID, entry.Revision
			})
		})
		if v.mode == "" && v.deleteReview {
			ui.Text(c, "删除连接会移除模型和凭据。已有会话保留。").Role(ui.RoleStatus).TextColor(t.Danger).Wrap()
			ui.Row(c).Gap(8).Children(func() {
				workspaceControlButton(c, "connection-delete-cancel", "取消删除", "secondary", locked).Label("Cancel delete connection").OnClick(func() { v.deleteReview = false })
				workspaceControlButton(c, "connection-delete-confirm", "确认删除", "danger", locked).Label("Confirm delete connection").OnClick(func() { p.deleteConnection(entry) })
			})
		}
	})
}

func (p *NativePage) buildConnectionModelList(c *ui.Context, entry hub.ModelConnection) {
	v := &p.connections
	t := c.Theme()
	locked := v.connectionWriteBlocked()
	active := 0
	nameCounts := make(map[string]int, len(entry.Models))
	for _, model := range entry.Models {
		nameCounts[connectionModelNameKey(connectionModelDisplayName(model))]++
		if model.Enabled {
			active++
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "模型").Role(ui.RoleHeading).Level(3).FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5)
		if len(entry.Models) > 0 {
			ui.Text(c, fmt.Sprintf("已启用 %d / %d", active, len(entry.Models))).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		}
		ui.Box(c).Grow(1)
		workspaceControlIconButton(c, "connection-fetch-models", "从目录获取", "refresh-cw", "ghost", locked).Label("Fetch models from catalog").
			Tooltip("打开连接表单并拉取服务商模型目录").OnClick(func() {
			p.editConnection(entry)
			p.connectionScreen("catalog")
			p.runConnectionProbe(false)
		})
		workspaceControlIconButton(c, "connection-add-model", "添加模型", "plus", "primary", locked).Label("Add model manually").OnClick(func() { p.openConnectionModelAdd(entry) })
	})
	if len(entry.Models) == 0 {
		return
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			kit.Input(c, &v.modelQuery, kit.InputProps{Key: "connection-model-search", Label: "Search connection models", Placeholder: "搜索模型", Leading: icon.Search})
		})
		activeFilter := v.modelFilter
		if activeFilter == "" {
			activeFilter = "全部"
		}
		palette := workspacePalette(c)
		statusSel := workspaceControlValueSelect(c, "model-filter-select", &activeFilter, connectionModelFilters).
			Label("Model status filter").Width(92).Shrink(0).
			Background(palette.subtle).TextColor(t.Text).
			OnChange(func() { v.modelFilter = activeFilter })
		if statusSel.Hovered() {
			statusSel.Background(palette.hover)
		}
	})
	models := filterConnectionModels(entry.Models, v.modelFilter, v.modelQuery)
	groupInputs := make([]modelmenu.Input, 0, len(models))
	for _, model := range models {
		groupInputs = append(groupInputs, modelmenu.Input{ID: model.ID, Name: model.Name})
	}
	groups := modelmenu.Classify(groupInputs, isMultiVendorEndpoint(entry.Endpoint))
	if v.modelGroup != "" && groups.Active() {
		validGroup := false
		for _, b := range groups.Buckets {
			if b.Label == v.modelGroup {
				validGroup = true
				break
			}
		}
		if !validGroup {
			v.modelGroup = ""
		}
	} else if !groups.Active() {
		v.modelGroup = ""
	}
	buildModelGroupFilterBar(c, "manager-model-group-filter", "Connection model group", v.modelGroup, groups, func(next string) {
		v.modelGroup = next
	})
	if v.modelGroup != "" && groups.Active() {
		filtered := make([]hub.ConnectionModel, 0, len(models))
		for _, model := range models {
			if groups.LabelFor(model.ID, model.Name) == v.modelGroup {
				filtered = append(filtered, model)
			}
		}
		models = filtered
	}
	var defaultRoute hub.ModelRoute
	if p.api().Preferences() != nil {
		defaultRoute = p.api().Preferences().Snapshot().DefaultModel
	}
	ui.Column(c.Key("connection-model-list")).FillWidth().Gap(theme.Space1).Children(func() {
		if len(models) == 0 {
			ui.Text(c, "没有匹配的模型").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Padding(8)
			return
		}
		// A short list already fits below its filters. Repeating every series as
		// a one- or two-row section crowds the model names and breaks their order.
		groupedView := len(models) > 6 && v.modelGroup == "" && strings.TrimSpace(v.modelQuery) == "" && groups.Active()
		if groupedView {
			byGroup := make(map[string][]hub.ConnectionModel, len(groups.Buckets))
			for _, model := range models {
				lbl := groups.LabelFor(model.ID, model.Name)
				byGroup[lbl] = append(byGroup[lbl], model)
			}
			for idx, bucket := range groups.Buckets {
				bucketModels := byGroup[bucket.Label]
				if len(bucketModels) == 0 {
					continue
				}
				topPad := float32(4)
				if idx > 0 {
					topPad = 10
				}
				ui.Row(c.Key("group-header-"+bucket.Label)).FillWidth().Padding(topPad, 8, 2, 8).Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, bucket.Label).FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.4).TextColor(t.TextMuted).SingleLine()
					ui.Text(c, fmt.Sprintf("%d", len(bucketModels))).FontSize(10).LineHeight(1.3).TextColor(t.TextMuted.Alpha(.75)).SingleLine()
				})
				for _, model := range bucketModels {
					name := connectionModelDisplayName(model)
					key := connectionModelNameKey(name)
					showID := name != model.ID && (nameCounts[key] > 1 || key != connectionModelNameKey(model.ID))
					p.buildConnectionModelRow(c, entry, model, name, showID, locked, defaultRoute)
				}
			}
			return
		}
		for _, model := range models {
			name := connectionModelDisplayName(model)
			key := connectionModelNameKey(name)
			showID := name != model.ID && (nameCounts[key] > 1 || key != connectionModelNameKey(model.ID))
			p.buildConnectionModelRow(c, entry, model, name, showID, locked, defaultRoute)
		}
	})
}

func (p *NativePage) buildConnectionModelRow(c *ui.Context, entry hub.ModelConnection, model hub.ConnectionModel, name string, showID, locked bool, defaultRoute hub.ModelRoute) {
	t := c.Theme()
	defaultLabel, defaultColor := "", t.TextMuted
	if !defaultRoute.IsZero() && hub.RouteKey(defaultRoute.Target()) == hub.RouteKey(entry.Target(model)) {
		defaultLabel = "新任务默认"
		if !entry.Enabled || !model.Enabled || defaultRoute.ProviderID != entry.EffectiveProtocol(model) {
			defaultLabel, defaultColor = "默认不可用", t.Warning
		}
	}
	overrideLabel := ""
	if model.Protocol != "" && model.Protocol != entry.Protocol {
		overrideLabel = connectionProtocolShortLabel(model.Protocol)
	} else if model.Endpoint != "" {
		overrideLabel = "自定义端点"
	}
	on := model.Enabled
	row := ui.Row(c.Key(model.ID)).Label("Connection model "+model.ID).FillWidth().MinHeight(44).Gap(8).Padding(6, 10).Radius(8).AlignItems(ui.Center)
	dialog := &p.connections.modelDialog
	if dialog.open && dialog.base.ID == entry.ID && dialog.modelID == model.ID || row.Hovered() {
		row.Background(workspacePalette(c).subtle)
	}
	row.Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			titleEl := ui.Text(c, name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).SingleLine()
			priceLabel := formatModelPriceCompact(model.PromptPricePer1M, model.CompletionPricePer1M)
			resolvedProto, resolvedEP := entry.ResolveModelEndpoint(model)
			if resolvedEP != "" {
				tip := connectionProtocolLabel(resolvedProto) + " · " + resolvedEP
				if ctxWin := model.DeclaredContextWindow(); ctxWin > 0 {
					tip = formatTokens(uint64(ctxWin)) + " · " + tip
				}
				titleEl.Tooltip(tip)
			}
			inputLabel := modelInputLabel(entry, model)
			if showID || defaultLabel != "" || overrideLabel != "" || inputLabel != "" || priceLabel != "" {
				ui.Row(c).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if showID {
						ui.Text(c, model.ID).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).MinWidth(0).SingleLine()
					}
					if defaultLabel != "" {
						if defaultColor != t.Warning {
							defaultColor = t.Accent
						}
						ui.Text(c, defaultLabel).FontSize(workspaceFontCaption).FontWeight(500).LineHeight(1.5).TextColor(defaultColor).SingleLine()
					}
					if overrideLabel != "" {
						badge := ui.Text(c, overrideLabel).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Accent).Shrink(0)
						if resolvedEP != "" {
							badge.Tooltip(connectionProtocolLabel(resolvedProto) + " · " + resolvedEP)
						}
					}
					if inputLabel != "" {
						ui.Text(c, inputLabel).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
					}
					if priceLabel != "" {
						ui.Text(c, priceLabel).FontSize(workspaceFontCaption).FontFeatures("tnum").LineHeight(1.5).TextColor(t.TextMuted).Shrink(0)
					}
				})
			}
		})
		if p.api().Developer() != nil && entry.Enabled && model.Enabled {
			workspaceControlButton(c, "test-model", "测试模型", "ghost", locked).Label("Test model " + model.ID).AlignSelf(ui.Center).Shrink(0).
				Tooltip("测试模型回复").
				OnClick(func() { p.openConnectionModelTest(entry.Target(model)) })
		}
		workspaceIconAction(c, "settings", "Model settings "+model.ID, "sliders-horizontal").Tooltip("模型设置").Disabled(locked).OnClick(func() { p.openConnectionModelSettings(entry, model.ID) })
		workspaceIconAction(c, "delete", "Delete model "+model.ID, "trash-2").Tooltip("从连接移除模型").Disabled(locked).OnClick(func() { p.deleteConnectionModel(entry, model.ID) })
		workspaceControlSwitch(c, "enabled", &on, locked).Label("Enable model " + model.ID).Tooltip("启用或停用此模型，影响后续对话").OnChange(func() {
			p.saveConnectionModelEnabled(entry, model.ID, on)
		})
	})
}

func connectionNavigationRow(c *ui.Context, key, name, label string, selected, muted, disabled bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(key)).Label(label).FillWidth().MinWidth(0).Height(theme.ControlHeight).
		Padding(0, theme.Space2).Gap(theme.Space2).Radius(theme.RadiusCtrl).AlignItems(ui.Center).Justify(ui.Start).Selected(selected).Disabled(disabled)
	switch {
	case b.Pressed():
		b.Background(t.SurfacePressed)
	case b.Hovered():
		b.Background(workspacePalette(c).hover)
	case selected:
		b.Background(workspacePalette(c).subtle)
	}
	if selected {
		b.Current(ui.CurrentPage)
	}
	title := t.Text
	if muted {
		title = t.TextMuted
	}
	b.Children(func() {
		weight := 500
		if selected {
			weight = theme.FontWeightStrong
		}
		ui.Text(c, name).FontSize(workspaceFontBody).FontWeight(weight).LineHeight(theme.LineNormal).
			SingleLine().TextColor(title).Grow(1).MinWidth(0)
		if selected {
			ui.Icon(c, workspaceIcon("check")).Size(16, 16).Shrink(0).TextColor(t.Accent)
		}
	})
	b.Tooltip(name)
	return b
}
