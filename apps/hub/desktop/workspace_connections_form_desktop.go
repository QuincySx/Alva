//go:build desktop

package hubdesktop

import (
	"fmt"
	"net/url"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

// The connection draft has a short entry screen and focused editors.
// Returning from an editor does not commit the connection or reset its catalog.
func (p *NativePage) connectionScreen(tab string) {
	v := &p.connections
	if v.saving || v.loading {
		return
	}
	v.hideConnectionKeys()
	v.deleteReview, v.orOpen = false, false
	v.screen = tab
	if tab == "manual" {
		v.manualFocus.Focus()
	}
}

func (p *NativePage) connectionBack() {
	v := &p.connections
	switch v.screen {
	case "":
		p.backConnectionForm()
	case "manual":
		if len(v.draft.Models) > 0 {
			p.connectionScreen("review")
		} else {
			p.connectionScreen(v.returnScreen)
		}
	case "review":
		p.connectionScreen(v.returnScreen)
	default:
		p.connectionScreen("")
	}
}

func (p *NativePage) showManualModels() {
	v := &p.connections
	v.returnScreen = v.screen
	if len(v.draft.Models) > 0 {
		p.connectionScreen("review")
	} else {
		p.connectionScreen("manual")
	}
}

func connectionDialogTitle(c *ui.Context, title, subtitle string) {
	if _, height := c.Size(); height < 400 {
		ui.Row(c.Key("identity")).Grow(1).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, title).FontSize(16).FontWeight(600).LineHeight(1.35).Role(ui.RoleHeading).Level(1).SingleLine().MinWidth(0)
			if subtitle != "" {
				line := ui.Text(c, subtitle).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0).TruncateMiddle()
				kit.Tooltip(c, line, subtitle)
			}
		})
		return
	}
	ui.Column(c.Key("identity")).Grow(1).MinWidth(0).Gap(1).Children(func() {
		ui.Text(c, title).FontSize(17).FontWeight(600).LineHeight(1.35).Role(ui.RoleHeading).Level(1).SingleLine().MinWidth(0)
		if subtitle != "" {
			line := ui.Text(c, subtitle).FontSize(12).LineHeight(1.4).TextColor(c.Theme().TextMuted).SingleLine().MinWidth(0).TruncateMiddle()
			kit.Tooltip(c, line, subtitle)
		}
	})
}

func (p *NativePage) buildConnectionForm(c *ui.Context) {
	v := &p.connections
	busy := v.saving || v.loading
	custom := v.source == "Custom" || v.source == "Local"
	title, subtitle := "添加自定义连接", ""
	if v.source == "Local" {
		title = "添加本地服务"
	}
	if preset, ok := connectionPresetFor(v.source); ok {
		title = "连接 " + preset.name
	}
	if v.draft.ID != "" {
		title = "编辑连接"
	}
	if u, err := url.Parse(v.draft.Endpoint); err == nil && u.Host != "" {
		subtitle = u.Host
	}
	switch v.screen {
	case "settings":
		title = "连接设置"
	case "privacy":
		title = "路由与隐私"
	case "catalog":
		title = "选择模型"
	case "manual":
		title = "手动添加模型"
	case "review":
		title = fmt.Sprintf("已选模型 · %d", len(v.draft.Models))
	}
	if v.screen != "" && v.draft.Name != "" {
		if subtitle != "" {
			subtitle = "  ·  " + subtitle
		}
		subtitle = v.draft.Name + subtitle
	}
	props := kit.DialogProps{Label: "Connection form dialog", BodyLabel: "Connection form details", BodyKey: "form-" + v.source + "-" + v.screen,
		Width: 536, MaxHeight: 716, DismissLocked: busy, OnDismiss: p.cancelConnectionDraft}
	if v.screen == "catalog" || v.screen == "review" {
		props.Width = 592
	}
	if v.screen == "catalog" {
		// Keep a steady scrollable viewport height during refresh and filtering.
		props.Height = 296 + 54*float32(min(7, max(1, len(v.catalogModels))))
		if len(v.testResult.Keys) > 1 {
			props.Height += 84
		}
		props.Height = min(640, props.Height)
	}
	_, height := c.Size()
	iconSize, glyphSize, bodyTop := float32(38), float32(20), float32(6)
	if height < 400 {
		iconSize, glyphSize, bodyTop = 32, 18, 0
	}
	props.Header = func() {
		ui.Row(c.Key("connection-form-header")).Label("Connection form header").FillWidth().Shrink(0).Gap(10).AlignItems(ui.Center).Children(func() {
			if v.screen != "" {
				kit.IconButton(c, icon.ChevronLeft, "Back from connection form", kit.IconButtonProps{Key: "connection-form-back", Tooltip: "返回", Disabled: busy, OnClick: p.connectionBack}).Shrink(0).AlignSelf(ui.Center)
			} else {
				glyph := "globe"
				if v.source == "Local" || v.connectionNoAuth() {
					glyph = "plug"
				}
				if v.source == "OpenAI" {
					glyph = workspaceBrandIconName("openai", glyph)
				}
				if v.source == "Anthropic" {
					glyph = workspaceBrandIconName("claude", glyph)
				}
				if v.source == "Gemini" {
					glyph = workspaceBrandIconName("gemini", glyph)
				}
				ui.Box(c).Size(iconSize, iconSize).Radius(iconSize * .3).Shrink(0).Background(workspacePalette(c).subtle).Center().Children(func() {
					ui.Icon(c, workspaceIcon(glyph)).Size(glyphSize, glyphSize).TextColor(c.Theme().Text)
				})
			}
			connectionDialogTitle(c, title, subtitle)
			if v.creationRequest != "" && v.creationAttempt != nil {
				connectionButton(c, "recover", "恢复保存结果", "refresh-cw", busy || v.requestBusy).Label("Recover connection creation").AlignSelf(ui.Center).OnClick(p.recoverConnectionCreation)
			}
			if v.screen == "" && v.draft.ID != "" {
				workspaceIconAction(c, "reload", "Reload connection draft", "refresh-cw").Tooltip("重新载入").Disabled(busy).OnClick(p.reloadConnections)
			} else if v.screen == "" {
				connectionButton(c, "connection-form-back", "更换服务商", "", busy).Label("Back from connection form").Tooltip("返回选择来源").OnClick(p.connectionBack).Padding(0, 6).AlignSelf(ui.Center)
			}
			kit.IconButton(c, icon.Close, "Cancel connection draft", kit.IconButtonProps{Key: "connection-form-close", Tooltip: "关闭", Disabled: busy, OnClick: p.cancelConnectionDraft}).Shrink(0).AlignSelf(ui.Center)
		})
	}
	props.Footer = func() { p.buildConnectionFormActions(c, busy) }
	open := true
	kit.Dialog(c.Key("connection-workflow-modal"), &open, props, func() {
		ui.Column(c.Key("editor-"+v.screen)).FillWidth().Gap(14).Padding(bodyTop, 0, 4).Children(func() {
			switch v.screen {
			case "settings":
				p.connectionPreferences(c, busy, custom)
			case "privacy":
				p.buildOpenRouterOptions(c, busy)
			case "manual", "review":
				p.connectionManualModels(c, busy)
			case "catalog":
				p.connectionChooseModels(c, busy)
			default:
				p.buildConnectionFormFields(c, busy, custom)
			}
		})
	})
}

func (p *NativePage) buildConnectionFormFields(c *ui.Context, busy, custom bool) {
	v := &p.connections
	t := c.Theme()
	if custom {
		p.buildConnectionEndpoints(c, busy, true)
	}
	if v.connectionNoAuth() {
		p.buildConnectionNoAuth(c)
		if !custom {
			connectionTextField(c, "connection-endpoint", "服务地址", &v.draft.Endpoint, busy).Label("Edit 完整请求地址").Ref(&v.focus).OnChange(func() { p.followConnectionCatalog(); p.resetConnectionProbe() })
		}
	} else {
		ui.Column(c.Key("credentials")).FillWidth().Gap(6).Children(func() { p.buildConnectionKeys(c, busy, custom) })
	}
	if v.testState != "loading" {
		p.buildConnectionTestBlock(c)
	}
	ui.Column(c.Key("options")).FillWidth().Gap(5).Children(func() {
		ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Wrap().Children(func() {
			connectionButton(c, "connection-details", "连接设置", "sliders-horizontal", busy).Label("Connection details").Padding(0, 6).OnClick(func() { p.connectionScreen("settings") })
			if v.showOpenRouterOptions() {
				connectionButton(c, "routing", "路由与隐私", "shield-check", busy).Label("OpenRouter provider options toggle").Padding(0, 6).OnClick(func() { p.connectionScreen("privacy") })
			}
			if !v.draft.Enabled {
				ui.Text(c, "保存后停用").FontSize(12).TextColor(t.Warning)
			}
		})
		if summary := openRouterSummary(v.buildProviderOptions()); summary != "" && v.showOpenRouterOptions() {
			ui.Text(c, summary).FontSize(12).LineHeight(1.45).Wrap().TextColor(t.TextMuted)
		}
	})
	if v.draft.ID != "" {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			workspaceControlCheckbox(c, "connection-enabled", &v.draft.Enabled, "启用此连接").Label("Enable connection draft").Disabled(busy)
			ui.Box(c).Grow(1)
			workspaceControlIconButton(c, "delete", "删除连接", "trash-2", "danger", v.connectionWriteBlocked() || v.requestBusy || v.draftMissing || v.draftStale).Label("Delete connection").OnClick(func() {
				if entry, ok := p.editingConnection(); ok {
					v.deleteReview, v.deleteID, v.deleteRevision = true, entry.ID, entry.Revision
				}
			})
		})
	}
}

func (p *NativePage) connectionPreferences(c *ui.Context, busy, custom bool) {
	v := &p.connections
	if !custom {
		p.buildConnectionEndpoints(c, busy, false)
	}
	connectionTextField(c, "connection-catalog-url", "模型目录地址（可选，同源）", &v.draft.CatalogURL, busy).OnChange(func() { v.autoCatalog = ""; p.resetConnectionProbe() })
	connectionTextField(c, "connection-proxy-url", "代理地址（可选，如 http://127.0.0.1:7890 或 socks5://127.0.0.1:7891）", &v.draft.ProxyURL, busy).OnChange(p.resetConnectionProbe)
	if v.draft.ID == "" {
		workspaceControlCheckbox(c, "connection-enabled", &v.draft.Enabled, "启用此连接").Label("Enable connection draft").Disabled(busy)
	}
	ui.Column(c.Key("headers")).FillWidth().Gap(8).Children(func() {
		gl := "chevron-right"
		if v.advanced {
			gl = "chevron-down"
		}
		connectionButton(c, "connection-advanced", "自定义请求头", gl, busy).Label("Advanced connection headers").Padding(0, 6).Expanded(v.advanced).OnClick(func() { v.advanced = !v.advanced })
		if v.advanced {
			p.buildConnectionHeaders(c, busy)
		}
	})
	if v.orOpen || !v.showOpenRouterOptions() && (v.draft.Protocol == "openai_chat" || v.draft.Protocol == "openai_responses") {
		gl := "chevron-right"
		if v.orOpen {
			gl = "chevron-down"
		}
		connectionButton(c, "routing", "兼容 OpenRouter 路由", gl, busy).Label("OpenRouter provider options toggle").Padding(0, 6).Expanded(v.orOpen).OnClick(func() { v.orOpen = !v.orOpen })
		if v.orOpen {
			p.buildOpenRouterOptions(c, busy)
		}
	}
}

func (p *NativePage) connectionChooseModels(c *ui.Context, busy bool) {
	v := &p.connections
	ui.Column(c.Key("catalog-pane")).FillWidth().Gap(6).Children(func() {
		if v.testHas && len(v.testResult.Keys) > 1 {
			p.buildConnectionTestBlock(c)
		}
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).MinWidth(0).Grow(1).Children(func() {
				kit.Input(c, &v.catalogQuery, kit.InputProps{Leading: icon.Search, Key: "connection-catalog-search", Label: "Search fetched models", Placeholder: "搜索模型名称或 ID"}).OnChange(func() { v.catalogPage = 0 })
			})
			fetchBusy := v.requestBusy && v.catalogState == "loading"
			p.workspaceControlAction(c, "fetch", v.catalogActionLabel(), "refresh-cw", "ghost", fetchBusy, func() { p.runConnectionProbe(false) }, busy || v.requestBusy && !fetchBusy).Label("Fetch connection models").Tooltip("重新获取模型目录")
		})
		p.buildConnectionCatalog(c, busy)
	})
}

func (p *NativePage) buildConnectionFormActions(c *ui.Context, busy bool) {
	v := &p.connections
	width, height := c.Size()
	gap := float32(12)
	if height < 400 {
		gap = 6
	}
	ui.Column(c.Key("actions")).FillWidth().Shrink(0).Gap(gap).Children(func() {
		p.buildConnectionStatus(c)
		if entry, ok := p.editingConnection(); ok && v.draft.ID != "" && v.deleteReview {
			ui.Text(c, "删除连接将移除其模型和凭据，现有会话记录保留。").TextColor(c.Theme().Danger).Wrap()
			ui.Row(c).FillWidth().Justify(ui.End).Gap(8).Children(func() {
				workspaceControlButton(c, "cancel-delete", "取消删除", "secondary", busy).Label("Cancel delete connection").OnClick(func() { v.deleteReview = false })
				workspaceControlButton(c, "confirm-delete", "确认删除", "danger", busy).Label("Confirm delete connection").OnClick(func() { p.deleteConnection(entry) })
			})
			return
		}
		kit.Divider(c, false)
		ui.Row(c.Key("footer")).Label("Connection form footer").FillWidth().MinHeight(36).Gap(8).AlignItems(ui.Center).Children(func() {
			cancel := func() {
				workspaceControlButton(c, "cancel", "取消请求", "ghost").Height(36).Label("Cancel connection request").OnClick(p.cancelConnectionProbe)
			}
			if v.requestBusy && (v.screen == "settings" || v.screen == "privacy" || v.screen == "manual") {
				cancel()
			}
			manualFirst := v.screen == "" && v.draft.ID == "" && len(v.draft.Models) == 0 && !v.requestBusy && (v.catalogState == "empty" || v.catalogState == "unavailable")
			switch v.screen {
			case "settings", "privacy":
				ui.Box(c).Grow(1)
				workspaceControlButton(c, "done", "完成", "primary", busy).Label("Finish connection options").Height(36).Padding(0, 20).OnClick(p.connectionBack)
				return
			case "manual":
				canAdd := strings.TrimSpace(v.modelID) != "" && v.manualModelProblem() == ""
				ui.Box(c).Grow(1)
				workspaceControlButton(c, "add", "添加模型", "primary", busy || !canAdd).Label("Add model to connection draft").Height(36).Padding(0, 16).OnClick(p.commitManualModel)
				return
			case "review":
				connectionButton(c, "manual", "手动添加模型", "plus", busy).Label("Manage draft models").Padding(0, 6).OnClick(func() { p.connectionScreen("manual") })
				ui.Box(c).Grow(1)
			case "catalog", "":
				manual, ic := "手动添加模型", "plus"
				if width < 510 {
					manual = "手动添加"
				}
				if n := len(v.draft.Models); n > 0 {
					manual, ic = fmt.Sprintf("已选 %d 个模型", n), "list"
					if width < 510 {
						manual = fmt.Sprintf("已选 %d", n)
					}
				}
				if manualFirst {
					connectionButton(c, "check", "重新检查", "refresh-cw", busy).Label("Check connection model list").Padding(0, 6).OnClick(func() { p.runConnectionProbe(true) })
				} else {
					connectionButton(c, "manual", manual, ic, busy).Label("Manage draft models").Padding(0, 6).OnClick(p.showManualModels)
				}
				ui.Box(c).Grow(1)
			}
			checkPrimary := v.screen == "" && v.draft.ID == "" && len(v.draft.Models) == 0
			if v.requestBusy {
				cancel()
				if v.testState == "loading" {
					if v.screen == "" {
						p.connectionCheckAction(c, checkPrimary, busy)
					} else {
						ui.Text(c, "正在检查…").FontSize(13).Role(ui.RoleStatus).TextColor(c.Theme().TextMuted)
					}
				}
				return
			}
			save := func() {
				text, kind := "保存连接", "primary"
				if v.draft.ID != "" {
					text = "保存修改"
				}
				if checkPrimary {
					text, kind = "仅保存", "ghost"
				}
				disabled := v.loading || v.readFailed || v.readConflict || v.draftMissing || v.draftStale
				p.workspaceControlAction(c, "save", text, "", kind, v.saving, p.saveConnectionDraft, disabled).Label("Save connection").Height(36).Padding(0, 13).Tooltip("保存当前连接及已添加的模型")
			}
			if checkPrimary {
				save()
			}
			if manualFirst {
				workspaceControlButton(c, "manual", "手动添加模型", "primary", busy).Label("Manage draft models").Height(36).Padding(0, 14).OnClick(p.showManualModels)
				return
			}
			if v.screen == "" {
				p.connectionCheckAction(c, checkPrimary, busy)
			}
			if !checkPrimary {
				save()
			}
		})
	})
}

func (p *NativePage) connectionCheckAction(c *ui.Context, primary, busy bool) {
	v := &p.connections
	kind := "ghost"
	if primary {
		kind = "primary"
	}
	if v.catalogState == "ready" {
		workspaceIconAction(c, "retest", "Check connection model list", "refresh-cw").Tooltip("重新检查模型列表").Disabled(busy).OnClick(func() { p.runConnectionProbe(true) })
		workspaceControlButton(c, "choose", "选择模型", kind, busy).Height(36).Padding(0, 14).Label("Choose connection models").
			Tooltip("查看刚获取的模型列表").OnClick(func() { p.connectionScreen("catalog") })
		return
	}
	label := "检查模型列表"
	if v.testState == "loading" && v.checkRetry || v.testState != "loading" && (p.connectionHasTestRecord() || v.testProblem != "") {
		label = "重新检查"
	} else if width, _ := c.Size(); width < 510 {
		label = "检查模型"
	}
	p.workspaceControlAction(c, "check", label, "", kind, v.testState == "loading", func() { p.runConnectionProbe(true) }, busy).
		Height(36).Padding(0, 14).Label("Check connection model list").Tooltip("向服务商请求模型列表，逐个检查密钥")
}

func (p *NativePage) buildConnectionEndpoints(c *ui.Context, busy, custom bool) {
	v := &p.connections

	if custom {
		p.buildConnectionIdentity(c, busy)
	} else {
		connectionTextField(c, "connection-name", "连接名称", &v.draft.Name, busy).Ref(&v.focus).OnChange(p.resetConnectionProbe)
	}
	ui.Column(c).FillWidth().Gap(6).Children(func() {
		settingsFieldLabel(c, "API 协议").
			Tooltip("此连接下模型的默认接口协议；可在单个模型的设置中按需覆盖。")
		label := connectionProtocolLabel(v.draft.Protocol)
		labels := make([]string, len(connectionProtocols))
		for i, protocol := range connectionProtocols {
			labels[i] = protocol.label
		}
		workspaceControlSelect(c, "connection-protocol", &label, labels).Label("Connection protocol").FillWidth().Disabled(busy).OnChange(func() {
			for _, protocol := range connectionProtocols {
				if protocol.label == label {
					v.draft.Protocol = protocol.id
					p.resetConnectionProbe()
				}
			}
		})
	})
	ui.Column(c.Key("connection-endpoint-field")).FillWidth().Gap(6).Children(func() {
		settingsFieldLabel(c, "服务地址").
			Tooltip("填 Base URL（如 https://openrouter.ai/api/v1）时按模型协议自动派生端点；也兼容直接填写完整请求地址。")
		workspaceControlInput(c, "connection-endpoint", &v.draft.Endpoint).Label("Edit 完整请求地址").FillWidth().Disabled(busy).
			Placeholder(connectionEndpointPlaceholder(v.draft.Protocol)).OnChange(func() {
			p.followConnectionCatalog()
			p.resetConnectionProbe()
		})
	})
}

func (v *modelConnectionsPane) manualModelProblem() string {
	if len(v.draft.Models) >= 128 {
		return "已达 128 个模型上限"
	}
	id := strings.TrimSpace(v.modelID)
	if len(id) > 256 || strings.ContainsAny(id, "\x00\r\n") {
		return "模型 ID 过长或含有无效字符（最多 256 字节）。"
	}
	for _, model := range v.draft.Models {
		if id == model.ID {
			return "已添加此模型"
		}
	}
	return ""
}

func (p *NativePage) commitManualModel() {
	v := &p.connections
	id := strings.TrimSpace(v.modelID)
	if v.saving || v.loading || id == "" || v.manualModelProblem() != "" {
		return
	}
	v.draft.Models = append(v.draft.Models, hub.ConnectionModel{ID: id, Name: strings.TrimSpace(v.modelName), Enabled: true})
	v.modelID, v.modelName = "", ""
	p.connectionScreen("review")
}

func (p *NativePage) connectionManualModels(c *ui.Context, busy bool) {
	v := &p.connections
	if v.screen == "manual" {
		inputLine := func(id, label, hint string, s *string) {
			ui.Column(c.Key(id + "-field")).FillWidth().Gap(6).Children(func() {
				settingsFieldLabel(c, label)
				inp := workspaceControlInput(c, id, s).Label("Edit " + label).Placeholder(hint).FillWidth().Disabled(busy).OnTextKey(func(k ui.TextKey) bool {
					if k.Mods != 0 || k.Key != ui.KeyEnter {
						return false
					}
					*s = k.Text()
					p.commitManualModel()
					k.SetText(*s)
					return true
				})
				if id == "connection-model-id" {
					inp.Ref(&v.manualFocus)
				}
			})
		}
		inputLine("connection-model-id", "模型 ID", "如 openai/gpt-5.4", &v.modelID)
		inputLine("connection-model-name", "显示名称", "可选", &v.modelName)
		if problem := v.manualModelProblem(); problem != "" {
			ui.Text(c, problem).Role(ui.RoleStatus).FontSize(13).TextColor(c.Theme().Warning)
		}
		return
	}
	for i := range v.draft.Models {
		model := &v.draft.Models[i]
		ui.Column(c.Key(model.ID)).FillWidth().Gap(2).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
				workspaceControlCheckbox(c, "enabled", &model.Enabled, model.ID).Label("Enable model " + model.ID).Disabled(busy).Grow(1).MinWidth(0).Tooltip(model.ID)
				workspaceIconAction(c, "remove-model", "Remove model "+model.ID, "trash-2").Tooltip("移除模型").Disabled(busy).OnClick(func() {
					v.removeDraftModel(i)
					if len(v.draft.Models) == 0 {
						p.connectionScreen("manual")
					}
				})
			})
			ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Padding(0, 0, 0, 26).Wrap().Children(func() {
				workspaceControlCheckbox(c, "images", &model.ImageCapable, "图像输入").Label("Image input declaration " + model.ID).Disabled(busy)
				protocol := model.Protocol
				if protocol == "" {
					protocol = v.draft.Protocol
				}
				if protocol == "gemini" || protocol == "openai_chat" {
					workspaceControlCheckbox(c, "audio", &model.AudioCapable, "音频").Label("Audio input declaration " + model.ID).Disabled(busy).Tooltip("OpenAI Chat 支持 WAV 和 MP3，Gemini 支持原生音频")
				}
				if protocol == "gemini" {
					workspaceControlCheckbox(c, "video", &model.VideoCapable, "视频").Label("Video input declaration " + model.ID).Disabled(busy)
				}
				ui.Box(c).Grow(1)
				p.buildConnectionContextWindow(c, model, busy)
			})
		})
	}
}

var connectionAuthChoices = []struct{ id, label string }{{"api_key", "API Key"}, {"none", "无需认证"}}

// buildConnectionIdentity is the 连接名称 | 认证方式 row of the custom, local
// and edit forms (designs 26/45). 无需认证 maps to Auth "none"; API Key keeps
// the existing rule that an empty key still saves without authentication.
func (p *NativePage) buildConnectionIdentity(c *ui.Context, busy bool) {
	v := &p.connections
	ui.Row(c.Key("connection-identity")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("name")).Basis(0).Grow(1).MinWidth(0).Children(func() {
			connectionTextField(c, "connection-name", "连接名称", &v.draft.Name, busy).Ref(&v.focus).OnChange(p.resetConnectionProbe)
		})
		ui.Column(c.Key("auth")).Basis(0).Grow(1).MinWidth(0).Gap(6).Children(func() {
			settingsFieldLabel(c, "认证方式")
			label, labels := connectionAuthChoices[0].label, make([]string, len(connectionAuthChoices))
			for i, choice := range connectionAuthChoices {
				labels[i] = choice.label
				if v.connectionNoAuth() == (choice.id == "none") {
					label = choice.label
				}
			}
			selector := workspaceControlSelect(c, "connection-auth", &label, labels).Label("Connection auth").FillWidth().Disabled(busy).OnChange(func() {
				for _, choice := range connectionAuthChoices {
					if choice.label == label && v.draft.Auth != choice.id {
						v.draft.Auth = choice.id
						v.hideConnectionKeys()
						p.resetConnectionProbe()
					}
				}
			})
			kit.Tooltip(c, selector, "选择无需认证时，请求不会附带 API Key。")
		})
	})
}

// buildConnectionNoAuth replaces the key block under 无需认证 and says what
// saving does to the keys an edited connection already has.
func (p *NativePage) buildConnectionNoAuth(c *ui.Context) {
	if entry, ok := p.editingConnection(); ok && p.connections.draft.ID != "" && entry.HasAPIKey {
		ui.Text(c, fmt.Sprintf("保存后会移除此连接已保存的 %d 个密钥。", max(len(entry.KeyHints), 1))).Role(ui.RoleStatus).
			FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Warning).Wrap()
	}
}

func (p *NativePage) buildConnectionHeaders(c *ui.Context, busy bool) {
	v := &p.connections
	if entry, ok := p.editingConnection(); ok && len(entry.HeaderNames) > 0 {
		ui.Text(c, "已保存："+strings.Join(entry.HeaderNames, ", ")).TextColor(c.Theme().TextMuted).FontSize(workspaceFontCaption)
	}
	workspaceControlCheckbox(c, "connection-replace-headers", &v.draft.ReplaceHeaders, "替换请求头").Label("Replace saved headers").Disabled(busy).OnChange(p.resetConnectionProbe)
	if !v.draft.ReplaceHeaders {
		return
	}
	for i := range v.headers {
		header := &v.headers[i]
		ui.Row(c.Key(i)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			workspaceControlInput(c, "name", &header.name).Label(fmt.Sprintf("Header name %d", i+1)).Placeholder("名称").Grow(1).MinWidth(0).Disabled(busy).OnChange(p.resetConnectionProbe)
			workspaceControlInput(c, "value", &header.value).Label(fmt.Sprintf("Header value %d", i+1)).Placeholder("值").Password().Grow(1).MinWidth(0).Disabled(busy).OnChange(p.resetConnectionProbe)
			workspaceIconAction(c, "remove", fmt.Sprintf("Remove header %d", i+1), "trash-2").Disabled(busy).OnClick(func() { v.headers = append(v.headers[:i], v.headers[i+1:]...); p.resetConnectionProbe() })
		})
	}
	connectionButton(c, "connection-header-add", "添加请求头", "plus", busy).Label("Add header").OnClick(func() { v.headers = append(v.headers, connectionHeaderDraft{}); p.resetConnectionProbe() })
}
