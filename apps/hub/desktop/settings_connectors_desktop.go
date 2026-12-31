//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const externalConnectorsTitle = "外部连接器"

type connectorBindingDraft struct {
	id             string
	chatID         string
	targetKind     string
	targetID       string
	ownerID        string
	allowedSenders string
	replyOnMention bool
	draftOnly      bool
}

type connectorFormDraft struct {
	id             string
	name           string
	platform       string
	appID          string
	botOpenID      string
	botName        string
	webhookBaseURL string
	secretRef      string
	enabled        bool
	bindings       []connectorBindingDraft
}

type externalConnectorsPane struct {
	selected        bool
	svc             *product.ConnectorService
	svcDir          string
	loaded          bool
	entries         []hub.IMConnector
	editing         bool
	draft           connectorFormDraft
	deleteConfirmID string
	problem         string
}

var connectorPlatformChoices = []struct{ id, label string }{
	{hub.IMPlatformFeishu, "飞书"},
	{hub.IMPlatformTelegram, "Telegram"},
}

var connectorTargetKindChoices = []struct{ id, label string }{
	{hub.ConnectorTargetBot, "Bot"},
	{hub.ConnectorTargetGroup, "群聊"},
	{hub.ConnectorTargetFactory, "工厂"},
	{hub.ConnectorTargetWorkspace, "工作区"},
}

func connectorPlatformLabel(platform string) string {
	for _, c := range connectorPlatformChoices {
		if c.id == platform {
			return c.label
		}
	}
	return platform
}

func connectorTargetKindLabel(kind string) string {
	for _, c := range connectorTargetKindChoices {
		if c.id == kind {
			return c.label
		}
	}
	return kind
}

func (p *NativePage) connectorsAvailable() bool {
	if p.connections.connectors.svc != nil {
		return true
	}
	return strings.TrimSpace(p.api().DataDirectory()) != ""
}

func (p *NativePage) ensureConnectorsService() (*product.ConnectorService, error) {
	v := &p.connections.connectors
	if v.svc != nil {
		return v.svc, nil
	}
	dir := strings.TrimSpace(p.api().DataDirectory())
	if dir == "" {
		return nil, nil
	}
	svc, err := product.NewConnectorService(filepath.Join(dir, "connectors.json"))
	if err != nil {
		return nil, err
	}
	v.svc = svc
	v.svcDir = dir
	return svc, nil
}

func (p *NativePage) reloadConnectors() {
	v := &p.connections.connectors
	svc, err := p.ensureConnectorsService()
	if err != nil {
		v.problem = err.Error()
		return
	}
	if svc == nil {
		v.entries = nil
		v.loaded = true
		return
	}
	v.entries = svc.List()
	v.loaded = true
	v.problem = ""
}

func (p *NativePage) startConnectorCreate() {
	v := &p.connections.connectors
	v.editing = true
	v.deleteConfirmID = ""
	v.problem = ""
	v.draft = connectorFormDraft{
		platform: hub.IMPlatformFeishu,
		enabled:  false,
		bindings: []connectorBindingDraft{{
			targetKind:     hub.ConnectorTargetBot,
			replyOnMention: true,
		}},
	}
}

func (p *NativePage) startConnectorEdit(entry hub.IMConnector) {
	v := &p.connections.connectors
	v.editing = true
	v.deleteConfirmID = ""
	v.problem = ""
	bindings := make([]connectorBindingDraft, 0, len(entry.Bindings))
	for _, b := range entry.Bindings {
		bindings = append(bindings, connectorBindingDraft{
			id:             b.ID,
			chatID:         b.ChatID,
			targetKind:     b.TargetKind,
			targetID:       b.TargetID,
			ownerID:        b.OwnerID,
			allowedSenders: strings.Join(b.AllowedSenders, ", "),
			replyOnMention: b.ReplyOnMention,
			draftOnly:      b.DraftOnly,
		})
	}
	v.draft = connectorFormDraft{
		id:             entry.ID,
		name:           entry.Name,
		platform:       entry.Platform,
		appID:          entry.AppID,
		botOpenID:      entry.BotOpenID,
		botName:        entry.BotName,
		webhookBaseURL: entry.WebhookBaseURL,
		secretRef:      entry.SecretRef,
		enabled:        entry.Enabled,
		bindings:       bindings,
	}
}

func (p *NativePage) saveConnectorDraft() {
	v := &p.connections.connectors
	svc, err := p.ensureConnectorsService()
	if err != nil {
		v.problem = err.Error()
		return
	}
	if svc == nil {
		v.problem = "连接器存储不可用"
		return
	}

	bindings := make([]hub.ConnectorRouteBinding, 0, len(v.draft.bindings))
	for _, b := range v.draft.bindings {
		if strings.TrimSpace(b.chatID) == "" && strings.TrimSpace(b.targetID) == "" && strings.TrimSpace(b.ownerID) == "" && strings.TrimSpace(b.allowedSenders) == "" {
			continue
		}
		var senders []string
		for _, part := range strings.Split(b.allowedSenders, ",") {
			if s := strings.TrimSpace(part); s != "" {
				senders = append(senders, s)
			}
		}
		bindings = append(bindings, hub.ConnectorRouteBinding{
			ID:             strings.TrimSpace(b.id),
			ChatID:         strings.TrimSpace(b.chatID),
			TargetKind:     strings.TrimSpace(b.targetKind),
			TargetID:       strings.TrimSpace(b.targetID),
			OwnerID:        strings.TrimSpace(b.ownerID),
			AllowedSenders: senders,
			ReplyOnMention: b.replyOnMention,
			DraftOnly:      b.draftOnly,
		})
	}

	_, err = svc.Save(hub.IMConnector{
		ID:             strings.TrimSpace(v.draft.id),
		Name:           strings.TrimSpace(v.draft.name),
		Platform:       strings.TrimSpace(v.draft.platform),
		Enabled:        v.draft.enabled,
		AppID:          strings.TrimSpace(v.draft.appID),
		BotOpenID:      strings.TrimSpace(v.draft.botOpenID),
		BotName:        strings.TrimSpace(v.draft.botName),
		WebhookBaseURL: strings.TrimSpace(v.draft.webhookBaseURL),
		SecretRef:      strings.TrimSpace(v.draft.secretRef),
		Bindings:       bindings,
	})
	if err != nil {
		v.problem = err.Error()
		return
	}
	v.editing = false
	v.problem = ""
	v.entries = svc.List()
	v.loaded = true
}

func (p *NativePage) toggleConnectorEnabled(entry hub.IMConnector) {
	v := &p.connections.connectors
	svc, err := p.ensureConnectorsService()
	if err != nil {
		v.problem = err.Error()
		return
	}
	if svc == nil {
		return
	}
	if _, err := svc.SetEnabled(entry.ID, !entry.Enabled); err != nil {
		v.problem = err.Error()
		return
	}
	v.problem = ""
	v.entries = svc.List()
}

func (p *NativePage) deleteConnector(id string) {
	v := &p.connections.connectors
	svc, err := p.ensureConnectorsService()
	if err != nil {
		v.problem = err.Error()
		return
	}
	if svc == nil {
		return
	}
	if err := svc.Delete(id); err != nil {
		v.problem = err.Error()
		return
	}
	v.deleteConfirmID = ""
	v.problem = ""
	v.entries = svc.List()
}

func (p *NativePage) buildExternalConnectors(c *ui.Context) {
	v := &p.connections.connectors
	if !v.loaded {
		p.reloadConnectors()
	}
	t := c.Theme()
	ui.Scroll(c.Key("external-connectors-scroll")).Label("External connectors viewport").FillWidth().Grow(1).MinHeight(0).Children(func() {
		ui.Column(c).Label("External connectors").FillWidth().Shrink(0).MinWidth(0).Padding(0, theme.Space2, theme.Space3, 0).Gap(theme.Space3).Children(func() {
			ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, externalConnectorsTitle).Role(ui.RoleHeading).Level(2).FontSize(workspaceFontHeading).
					FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal).Grow(1).MinWidth(0).SingleLine()
				if !v.editing {
					workspaceControlIconButton(c, "connector-add", "添加连接器", "plus", "primary", false).
						Label("Add external connector").OnClick(p.startConnectorCreate)
				}
			})
			if v.problem != "" {
				ui.Text(c, v.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
			}
			if v.editing {
				p.buildExternalConnectorForm(c)
				return
			}
			if len(v.entries) == 0 {
				ui.Text(c, "暂无外部连接器").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.TextMuted)
				return
			}
			for i, entry := range v.entries {
				if i > 0 {
					kit.Divider(c, false).Shrink(0)
				}
				p.buildExternalConnectorRow(c, entry)
			}
		})
	})
}

func (p *NativePage) buildExternalConnectorRow(c *ui.Context, entry hub.IMConnector) {
	v := &p.connections.connectors
	t := c.Theme()
	statusText, statusTone := "已停用", kit.BadgeNeutral
	if entry.Revoked {
		statusText, statusTone = "已吊销", kit.BadgeDanger
	} else if entry.Enabled {
		statusText, statusTone = "已启用", kit.BadgeSuccess
	}
	var meta []string
	meta = append(meta, connectorPlatformLabel(entry.Platform))
	if entry.AppID != "" {
		meta = append(meta, entry.AppID)
	}
	if entry.BotName != "" {
		meta = append(meta, entry.BotName)
	}
	meta = append(meta, fmt.Sprintf("%d 条路由", len(entry.Bindings)))

	ui.Column(c.Key("connector-row-"+entry.ID)).Label("Connector "+entry.Name).FillWidth().Gap(theme.Space1).Padding(theme.Space1, 0).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
					ui.Text(c, entry.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).SingleLine()
					kit.Badge(c, statusText, kit.BadgeProps{Tone: statusTone})
				})
				ui.Text(c, strings.Join(meta, " · ")).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
			})
			toggleLabel := "启用"
			if entry.Enabled {
				toggleLabel = "停用"
			}
			workspaceControlButton(c, "connector-toggle-"+entry.ID, toggleLabel, "ghost", entry.Revoked).
				Label("Toggle connector " + entry.Name).OnClick(func() { p.toggleConnectorEnabled(entry) })
			workspaceControlButton(c, "connector-edit-"+entry.ID, "编辑", "ghost", entry.Revoked).
				Label("Edit connector " + entry.Name).OnClick(func() { p.startConnectorEdit(entry) })
			workspaceControlIconButton(c, "connector-delete-"+entry.ID, "删除", "trash-2", "ghost", false).
				Label("Delete connector " + entry.Name).OnClick(func() { v.deleteConfirmID = entry.ID })
		})
		if v.deleteConfirmID == entry.ID {
			ui.Row(c.Key("connector-delete-confirm-row")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				ui.Text(c, "删除后绑定立即失效").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger).Grow(1).MinWidth(0)
				workspaceControlButton(c, "connector-delete-cancel-"+entry.ID, "取消", "secondary", false).
					Label("Cancel delete connector " + entry.Name).OnClick(func() { v.deleteConfirmID = "" })
				workspaceControlButton(c, "connector-delete-confirm-"+entry.ID, "确认删除", "danger", false).
					Label("Confirm delete connector " + entry.Name).OnClick(func() { p.deleteConnector(entry.ID) })
			})
		}
	})
}

func (p *NativePage) buildExternalConnectorForm(c *ui.Context) {
	v := &p.connections.connectors
	d := &v.draft
	t := c.Theme()

	ui.Column(c.Key("connector-form")).Label("External connector form").FillWidth().Gap(theme.Space3).Children(func() {
		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("name")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
				settingsFieldLabel(c, "名称")
				workspaceControlInput(c, "connector-name", &d.name).Label("Edit connector name").Placeholder("飞书工作群 / Telegram Bot").FillWidth()
			})
			ui.Column(c.Key("platform")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
				settingsFieldLabel(c, "平台")
				ui.Row(c).Gap(theme.Space1).Children(func() {
					for _, choice := range connectorPlatformChoices {
						kind := "secondary"
						if d.platform == choice.id {
							kind = "primary"
						}
						workspaceControlButton(c, "connector-platform-"+choice.id, choice.label, kind, false).
							Label("Select platform " + choice.label).OnClick(func() { d.platform = choice.id })
					}
				})
			})
		})

		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("app-id")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
				settingsFieldLabel(c, "App ID")
				workspaceControlInput(c, "connector-app-id", &d.appID).Label("Edit connector app ID").Placeholder("cli_xxx").FillWidth()
			})
			ui.Column(c.Key("bot-name")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
				settingsFieldLabel(c, "Bot 名称")
				workspaceControlInput(c, "connector-bot-name", &d.botName).Label("Edit connector bot name").Placeholder("Alva").FillWidth()
			})
		})

		ui.Row(c).FillWidth().Gap(theme.Space3).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("bot-open-id")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
				settingsFieldLabel(c, "Bot OpenID")
				workspaceControlInput(c, "connector-bot-open-id", &d.botOpenID).Label("Edit connector bot open ID").Placeholder("ou_xxx").FillWidth()
			})
			ui.Column(c.Key("secret-ref")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
				settingsFieldLabel(c, "凭据引用")
				workspaceControlInput(c, "connector-secret-ref", &d.secretRef).Label("Edit connector secret ref").Placeholder("keychain:feishu-ops").FillWidth()
			})
		})

		workspaceControlCheckbox(c, "connector-enabled", &d.enabled, "启用连接器").Label("Toggle connector enabled")

		kit.Divider(c, false).Shrink(0)
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			ui.Text(c, "路由绑定").FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).Grow(1).MinWidth(0)
			workspaceControlIconButton(c, "connector-binding-add", "添加路由", "plus", "ghost", false).
				Label("Add connector route binding").OnClick(func() {
				d.bindings = append(d.bindings, connectorBindingDraft{
					targetKind:     hub.ConnectorTargetBot,
					replyOnMention: true,
				})
			})
		})

		for i := range d.bindings {
			idx := i
			b := &d.bindings[idx]
			ui.Column(c.Key(fmt.Sprintf("connector-binding-%d", idx))).FillWidth().Gap(theme.Space2).Padding(theme.Space2, 0).
				DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Line(r.X, r.Y+r.H-1, r.X+r.W, r.Y+r.H-1, 1, t.Border.Alpha(.45))
				}).Children(func() {
				ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					ui.Column(c.Key("chat")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
						settingsFieldLabel(c, "会话 ID")
						workspaceControlInput(c, "chat-id", &b.chatID).Label(fmt.Sprintf("Edit binding chat ID %d", idx+1)).Placeholder("oc_xxx / -100xxx").FillWidth()
					})
					ui.Column(c.Key("target-id")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
						settingsFieldLabel(c, "目标 ID")
						workspaceControlInput(c, "target-id", &b.targetID).Label(fmt.Sprintf("Edit binding target ID %d", idx+1)).Placeholder("bot-1 / factory-1").FillWidth()
					})
					workspaceIconAction(c, "remove-binding", fmt.Sprintf("Remove binding %d", idx+1), "trash-2").OnClick(func() {
						d.bindings = append(d.bindings[:idx], d.bindings[idx+1:]...)
					})
				})
				ui.Row(c).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
					settingsFieldLabel(c, "目标类型")
					for _, choice := range connectorTargetKindChoices {
						kind := "ghost"
						if b.targetKind == choice.id {
							kind = "primary"
						}
						workspaceControlButton(c, fmt.Sprintf("target-kind-%d-%s", idx, choice.id), choice.label, kind, false).
							Label(fmt.Sprintf("Select binding %d target %s", idx+1, choice.id)).OnClick(func() { b.targetKind = choice.id })
					}
				})
				ui.Row(c).FillWidth().Gap(theme.Space2).AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("owner")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
						settingsFieldLabel(c, "Owner ID")
						workspaceControlInput(c, "owner-id", &b.ownerID).Label(fmt.Sprintf("Edit binding owner ID %d", idx+1)).Placeholder("ou_owner / 42").FillWidth()
					})
					ui.Column(c.Key("senders")).Basis(0).Grow(1).MinWidth(0).Gap(4).Children(func() {
						settingsFieldLabel(c, "允许发送者")
						workspaceControlInput(c, "allowed-senders", &b.allowedSenders).Label(fmt.Sprintf("Edit binding allowed senders %d", idx+1)).Placeholder("id1, id2").FillWidth()
					})
				})
				ui.Row(c).Gap(theme.Space3).Children(func() {
					workspaceControlCheckbox(c, "mention", &b.replyOnMention, "仅 @ 触发").Label(fmt.Sprintf("Toggle binding reply on mention %d", idx+1))
					workspaceControlCheckbox(c, "draft", &b.draftOnly, "仅草稿").Label(fmt.Sprintf("Toggle binding draft only %d", idx+1))
				})
			})
		}

		ui.Row(c).FillWidth().Gap(theme.Space2).Justify(ui.End).Children(func() {
			workspaceControlButton(c, "connector-cancel", "取消", "secondary", false).
				Label("Cancel connector edit").OnClick(func() {
				v.editing = false
				v.problem = ""
			})
			workspaceControlButton(c, "connector-save", "保存", "primary", false).
				Label("Save external connector").OnClick(p.saveConnectorDraft)
		})
	})
}
