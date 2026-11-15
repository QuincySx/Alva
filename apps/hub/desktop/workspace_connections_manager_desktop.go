// INPUT: Redacted connection snapshot, its explicit model declarations and page-local filter/search/collapse state.
// OUTPUT: Two-column connection manager: top-down connection list + detected-local-CLI block with a pinned add action, zero-connection empty state, not-selectable/keyless notices, access summary and grouped enable/disable model list.
// POS: [L7 Hub UI] Read-mostly view; every change goes through the existing revision-checked save/enable/delete handlers.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

var connectionModelFilters = []string{"全部", "已启用", "未启用"}

// connectionModelGroups splits models by their enabled state after the
// segment filter and search text. Names are never interpreted: no vendor or
// family is inferred, only the stored declarations are used.
func connectionModelGroups(models []hub.ConnectionModel, filter, query string) (enabled, disabled []hub.ConnectionModel) {
	query = strings.ToLower(strings.TrimSpace(query))
	for _, model := range models {
		if query != "" && !strings.Contains(strings.ToLower(model.ID+" "+model.Name), query) {
			continue
		}
		switch {
		case model.Enabled && filter != "未启用":
			enabled = append(enabled, model)
		case !model.Enabled && filter != "已启用":
			disabled = append(disabled, model)
		}
	}
	return enabled, disabled
}

func connectionAvatar(c *ui.Context, name string, size float32) {
	t := c.Theme()
	ui.Box(c).Size(size, size).Shrink(0).Radius(8).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Justify(ui.Center).
		DrawOver(func(painter *ui.Painter, r ui.Rect) { painter.Stroke(r, t.Border, 8, 1) }).Children(func() {
		ui.Text(c, connectionInitial(name)).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).TextColor(t.TextMuted)
	})
}

// connectionAccessSummary is the 密钥 row text: the redacted name of the key in
// use and the count of backups, never key text.
func connectionAccessSummary(entry hub.ModelConnection) string {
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
	text := connectionKeyName(hint, 0) + " 使用中"
	if count > 1 {
		text += fmt.Sprintf(" · 备用 %d 个（额度用完或限流时接替）", count-1)
	}
	return text
}

// saveConnectionModelEnabled persists one model's enabled flag through the
// ordinary revision-checked save; keys and headers stay untouched.
func (p *NativePage) saveConnectionModelEnabled(entry hub.ModelConnection, modelID string, enabled bool) {
	v := &p.connections
	if p.Service.Connections == nil || v.saving || v.loading || v.readFailed {
		return
	}
	update := hub.ConnectionUpdate{ID: entry.ID, ExpectedRevision: entry.Revision, Name: entry.Name, Protocol: entry.Protocol,
		Endpoint: entry.Endpoint, CatalogURL: entry.CatalogURL, Auth: entry.Auth, Enabled: entry.Enabled,
		Models: append([]hub.ConnectionModel(nil), entry.Models...)}
	for i := range update.Models {
		if update.Models[i].ID == modelID {
			update.Models[i].Enabled = enabled
		}
	}
	v.saving, v.problem = true, ""
	go func() {
		_, err := p.Service.Connections.Save(p.ctx, update)
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				v.problem = connectionOperationError(err)
				return
			}
			p.observeConnections()
		})
	}()
}

func (p *NativePage) buildConnectionManager(c *ui.Context) {
	v := &p.connections
	t := c.Theme()
	ui.Row(c).Label("Connection manager").Fill().Gap(12).Children(func() {
		// Top-down: 我的连接 → 检测到本机 CLI, scrolling together; the remaining
		// height stays below them and 添加连接 is pinned at the bottom.
		ui.Column(c).Label("Connection list").Width(208).FillHeight().Shrink(0).Padding(12).Gap(8).Background(t.Surface).Children(func() {
			ui.Scroll(c.Key("connections-list")).Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c).FillWidth().Gap(16).Children(func() {
					ui.Column(c).Label("My connections").FillWidth().Gap(8).Children(func() {
						ui.Text(c, "我的连接").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
						for _, entry := range v.entries {
							connectionListRow(c, entry, entry.ID == v.selected).Disabled(v.saving).
								OnClick(func() { v.selected, v.deleteReview, v.problem = entry.ID, false, "" })
						}
						if len(v.entries) == 0 && !v.loading {
							ui.Text(c, "尚未添加连接").FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted)
						}
					})
					p.buildLocalEngines(c)
				})
			})
			workspaceControlIconButton(c, "connection-list-add", "添加连接", "plus", "secondary", v.loading || v.saving || v.readFailed).
				FillWidth().Label("添加连接").OnClick(p.startConnectionCreate)
		})
		ui.Column(c).Label("Connection models").Grow(1).MinWidth(0).FillHeight().Padding(16).Gap(16).Background(t.Surface).Children(func() {
			entry, ok := p.selectedConnection()
			if !ok {
				if len(v.entries) == 0 && !v.loading && !v.readFailed {
					p.buildConnectionEmpty(c)
				}
				return
			}
			p.buildConnectionDetailHeader(c, entry)
			for _, notice := range connectionNotices(entry) {
				connectionNotice(c, notice)
			}
			p.buildConnectionAccess(c, entry)
			p.buildConnectionModelList(c, entry)
		})
	})
}

func (p *NativePage) startConnectionCreate() {
	v := &p.connections
	v.mode, v.deleteReview, v.problem = "sources", false, ""
}

// buildConnectionEmpty fills the detail pane before any connection exists.
func (p *NativePage) buildConnectionEmpty(c *ui.Context) {
	v := &p.connections
	t := c.Theme()
	ui.Column(c).Label("No connections").Grow(1).FillWidth().MinHeight(0).Gap(12).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
		ui.Box(c).Size(40, 40).Radius(8).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Justify(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon("plug")).Size(workspaceIconSize, workspaceIconSize).TextColor(t.TextMuted)
		})
		ui.Text(c, "还没有模型连接").FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5)
		ui.Text(c, "添加 OpenAI、Anthropic 等服务的 API Key 后，启用的模型会出现在输入框的模型选择里。").
			FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).MaxWidth(420).TextAlign(ui.Center).Wrap()
		if p.Service.LocalEngines != nil {
			ui.Text(c, "已安装 Codex 等命令行工具？也可以用左侧「检测到本机 CLI」直接连接，无需 API Key。").
				FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).MaxWidth(420).TextAlign(ui.Center).Wrap()
		}
		workspaceControlIconButton(c, "connection-empty-add", "添加连接", "plus", "primary", v.loading || v.saving || v.readFailed).
			Label("Add first connection").AlignSelf(ui.Center).OnClick(p.startConnectionCreate)
	})
}

// connectionNotices explains, from the saved connection alone, why its models
// would not appear in model selection or why its requests would likely fail.
// Nothing is blocked: saving already succeeded and these only point to the fix.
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
		notices = append(notices, "此连接已停用，它的模型不会出现在模型选择里。点「启用连接」后才能使用。")
	case len(entry.Models) == 0:
		notices = append(notices, "还没有添加模型，此连接不会出现在模型选择里。点「添加模型」获取模型目录，并启用至少一个模型。")
	case enabled == 0:
		notices = append(notices, "还没有启用的模型，此连接不会出现在模型选择里。在下方列表打开至少一个模型的开关。")
	}
	if preset, ok := connectionPresetForEndpoint(entry.Endpoint); ok && !entry.HasAPIKey {
		notices = append(notices, "未设置 API Key，发往 "+preset.name+" 的请求很可能会失败。点「编辑连接」补填密钥。")
	}
	return notices
}

func connectionNotice(c *ui.Context, text string) {
	t := c.Theme()
	ui.Row(c).Label("Connection notice").FillWidth().Padding(12).Gap(8).Radius(8).Background(workspacePalette(c).subtle).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, workspaceIcon("triangle-alert")).Size(workspaceIconSize, workspaceIconSize).Shrink(0).TextColor(t.Warning)
		ui.Text(c, text).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0).Wrap()
	})
}

func (p *NativePage) buildConnectionDetailHeader(c *ui.Context, entry hub.ModelConnection) {
	v := &p.connections
	t := c.Theme()
	locked := v.saving || v.loading || v.readFailed
	ui.Row(c).FillWidth().Gap(12).AlignItems(ui.Center).Children(func() {
		connectionAvatar(c, entry.Name, 40)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, entry.Name).FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5).SingleLine()
			ui.Text(c, connectionProtocolLabel(entry.Protocol)+" · ALVA 使用").FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
		})
		if entry.Enabled {
			connectionPill(c, "已连接", true)
		} else {
			connectionPill(c, "已停用", false)
		}
		workspaceControlButton(c, "connection-edit", "编辑连接", "secondary", locked).Label("Edit connection").OnClick(func() { p.editConnection(entry) })
		label := "启用连接"
		if entry.Enabled {
			label = "禁用连接"
		}
		workspaceControlButton(c, "connection-toggle", label, "secondary", locked).Label("Toggle connection enabled").OnClick(func() { p.changeConnectionEnabled(entry) })
		workspaceIconAction(c, "connection-delete", "Delete connection", "trash-2").Disabled(locked).OnClick(func() {
			v.deleteReview, v.deleteID, v.deleteRevision = true, entry.ID, entry.Revision
		})
	})
	if v.deleteReview {
		ui.Text(c, "删除连接将移除其模型和凭据，之后无法再选择；现有会话记录保留。").TextColor(t.Danger)
		ui.Row(c).Gap(8).Children(func() {
			workspaceControlButton(c, "connection-delete-cancel", "取消删除", "secondary", v.saving).Label("Cancel delete connection").OnClick(func() { v.deleteReview = false })
			workspaceControlButton(c, "connection-delete-confirm", "确认删除", "danger", v.saving).Label("Confirm delete connection").OnClick(func() { p.deleteConnection(entry) })
		})
	}
}

func (p *NativePage) buildConnectionAccess(c *ui.Context, entry hub.ModelConnection) {
	t := c.Theme()
	rows := [][2]string{{"密钥", connectionAccessSummary(entry)}, {"端点", entry.Endpoint}}
	ui.Column(c).Label("Connection access").FillWidth().Children(func() {
		for i, row := range rows {
			ui.Box(c).FillWidth().Height(1).Background(t.Border)
			ui.Row(c.Key(row[0])).FillWidth().MinHeight(36).Gap(16).AlignItems(ui.Center).Children(func() {
				ui.Text(c, row[0]).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Width(72).Shrink(0)
				ui.Text(c, row[1]).FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0).SingleLine()
			})
			if i == len(rows)-1 {
				ui.Box(c).FillWidth().Height(1).Background(t.Border)
			}
		}
	})
}

func (p *NativePage) buildConnectionModelList(c *ui.Context, entry hub.ModelConnection) {
	v := &p.connections
	t := c.Theme()
	locked := v.saving || v.loading || v.readFailed
	active := 0
	for _, model := range entry.Models {
		if model.Enabled {
			active++
		}
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "模型").FontSize(workspaceFontSubtitle).FontWeight(600).LineHeight(1.5)
		ui.Text(c, fmt.Sprintf("已启用 %d / %d", active, len(entry.Models))).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
		ui.Box(c).Grow(1)
		workspaceControlIconButton(c, "connection-add-model", "添加模型", "plus", "secondary", locked).Label("Edit connection models").OnClick(func() { p.editConnection(entry) })
	})
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Row(c).Label("Model filter").Gap(4).Padding(2).Radius(8).Background(workspacePalette(c).subtle).Children(func() {
			for _, filter := range connectionModelFilters {
				on := v.modelFilter == filter || v.modelFilter == "" && filter == "全部"
				kind := "ghost"
				if on {
					kind = "secondary"
				}
				workspaceControlButton(c, "model-filter-"+filter, filter, kind).Label("Model filter " + filter).Checked(on).OnClick(func() { v.modelFilter = filter })
			}
		})
		ui.Box(c).Grow(1)
		workspaceControlInput(c, "connection-model-search", &v.modelQuery).Label("Search connection models").Placeholder("搜索模型").Width(240)
	})
	filter := v.modelFilter
	if filter == "" {
		filter = "全部"
	}
	enabled, disabled := connectionModelGroups(entry.Models, filter, v.modelQuery)
	ui.Scroll(c.Key("connection-model-list")).Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Gap(4).Children(func() {
			if len(entry.Models) == 0 {
				ui.Text(c, "尚未添加模型").TextColor(t.TextMuted)
			} else if len(enabled)+len(disabled) == 0 {
				ui.Text(c, "没有匹配的模型").TextColor(t.TextMuted)
			}
			for _, group := range []struct {
				title  string
				models []hub.ConnectionModel
			}{{"已启用", enabled}, {"未启用", disabled}} {
				if len(group.models) == 0 {
					continue
				}
				folded := v.collapsed[group.title]
				icon := "chevron-down"
				if folded {
					icon = "chevron-right"
				}
				workspaceAction(c, "group-"+group.title, fmt.Sprintf("%s %d", group.title, len(group.models)), icon, false).Label("Model group " + group.title).
					Checked(!folded).Height(32).OnClick(func() {
					if v.collapsed == nil {
						v.collapsed = map[string]bool{}
					}
					v.collapsed[group.title] = !v.collapsed[group.title]
				})
				if folded {
					continue
				}
				for _, model := range group.models {
					p.buildConnectionModelRow(c, entry, model, locked)
				}
			}
		})
	})
}

func (p *NativePage) buildConnectionModelRow(c *ui.Context, entry hub.ModelConnection, model hub.ConnectionModel, locked bool) {
	t := c.Theme()
	name := model.Name
	if name == "" {
		name = model.ID
	}
	on := model.Enabled
	ui.Row(c.Key(model.ID)).FillWidth().MinHeight(48).Gap(8).Padding(4, 4).AlignItems(ui.Center).Children(func() {
		connectionAvatar(c, name, 32)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).SingleLine()
			if model.Name != "" && model.Name != model.ID {
				ui.Text(c, model.ID).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted).SingleLine()
			}
		})
		if model.ImageCapable {
			connectionPill(c, "视觉", false)
		}
		workspaceIconAction(c, "settings", "Model settings "+model.ID, "sliders-horizontal").Disabled(locked).OnClick(func() { p.editConnection(entry) })
		workspaceControlSwitch(c, "enabled", &on, locked).Label("Enable model " + model.ID).OnChange(func() {
			p.saveConnectionModelEnabled(entry, model.ID, on)
		})
	})
}

func connectionListRow(c *ui.Context, entry hub.ModelConnection, selected bool) ui.Element {
	t := c.Theme()
	b := ui.ButtonBase(c.Key(entry.ID)).Label("Connection "+entry.Name).FillWidth().MinWidth(0).Height(56).
		Padding(0, 8).Gap(8).Radius(8).AlignItems(ui.Center).Justify(ui.Start).Selected(selected)
	if selected {
		b.Background(workspacePalette(c).subtle)
	} else if b.Hovered() {
		b.Background(t.SurfaceHover)
	}
	muted := t.TextMuted
	title := t.Text
	if !entry.Enabled {
		title = muted
	}
	b.Children(func() {
		connectionAvatar(c, entry.Name, 32)
		ui.Column(c).Grow(1).MinWidth(0).Children(func() {
			ui.Text(c, entry.Name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.5).SingleLine().TextColor(title)
			sub := "未设置密钥"
			if entry.HasAPIKey {
				hint := ""
				if len(entry.KeyHints) > 0 {
					hint = entry.KeyHints[0]
				}
				sub = connectionKeyName(hint, 0)
			}
			sub += fmt.Sprintf(" · %d 个模型", len(entry.Models))
			if !entry.Enabled {
				sub = "已停用 · " + sub
			}
			ui.Text(c, sub).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(muted).SingleLine()
		})
		if selected {
			ui.Icon(c, workspaceIcon("check")).Size(16, 16).Shrink(0).TextColor(t.Accent)
		}
	})
	return b
}
