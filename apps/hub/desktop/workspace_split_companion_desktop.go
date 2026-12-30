//go:build desktop

package hubdesktop

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

const splitChatBotPrefix = "split-chat-bot:"

func splitNewChatURI(id string) string {
	if id == "" {
		return ""
	}
	return splitChatBotPrefix + id
}

func (p *NativePage) openCompanionInSplitChat(tab *hub.WorkspaceTab, profile hub.CompanionProfile) {
	if tab == nil || tab.Kind != splitChatPanelKind || profile.ID == "" {
		return
	}
	p.detachSplitChat()
	v := &p.splitChat
	v.ownerID, v.tabID, v.newBot = p.selected, tab.ID, profile.ID
	d := v.drafts[v.draftKey()]
	v.prompt, v.problem = d.prompt, d.problem
	if uri := splitNewChatURI(profile.ID); tab.URI != uri {
		tab.URI, tab.Title = uri, "Bot · "+profile.Name
		p.changedWorkspaceResources()
	}
	bots := p.rawAPI().Companions()
	if bots == nil {
		v.readProblem = "Bot 服务不可用。"
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel, v.loading = cancel, true
	epoch := v.epoch
	go func() {
		defer cancel()
		// Resolve the current profile without opening a session or accepting a
		// billing route. A saved tab only identifies the intended recipient.
		profiles, err := bots.List(ctx, hub.LocalCompanionOwner)
		var current hub.CompanionProfile
		if err == nil {
			for _, item := range profiles {
				if item.ID == profile.ID && item.Enabled && !item.Deleted {
					current = item
					break
				}
			}
			if current.ID == "" {
				err = hub.ErrCompanionDisabled
			}
		}
		var conversation hub.CompanionConversation
		if err == nil {
			conversation, err = bots.Conversation(ctx, hub.LocalCompanionOwner, current.ID, "", 0)
			if errors.Is(err, hub.ErrNotFound) {
				err = nil
			}
		}
		p.dispatch(func() {
			if v.epoch != epoch {
				return
			}
			v.cancel, v.loading = nil, false
			if err != nil {
				v.readProblem = "无法打开该 Bot，请检查是否已停用。"
				return
			}
			v.binding.Profile = current
			if conversation.SessionID != "" {
				active := p.workspaceActiveResource()
				if active == nil || active.ID != v.tabID {
					return
				}
				draft, problem := v.prompt, v.problem
				delete(v.drafts, v.draftKey())
				v.prompt, v.problem = "", ""
				p.selectSplitChatSession(active, conversation.SessionID, current.Name)
				if draft != "" {
					v.prompt, v.problem = draft, problem
				}
			}
		})
	}()
}

func (p *NativePage) sendSplitCompanion(prompt string) {
	v := &p.splitChat
	profile := v.binding.Profile
	if !v.approved || profile.ID == "" || profile.Deleted || !profile.Enabled || !p.companionRouteReady(profile.Target) || v.readProblem != "" {
		return
	}
	key, api := v.draftKey(), p.rawAPI()
	p.stopSplitChatObserver()
	v.sending, v.problem = true, ""
	go func() {
		result := submitPrivateBot(p.ctx, api, profile, key.session, prompt)
		err, current := result.err, result.current
		p.dispatch(func() {
			active := v.draftKey() == key
			if active {
				v.approved = false
			}
			p.finishSplitChatSend(key, prompt, result.conversation.SessionID, err)
			if !active {
				return
			}
			if errors.Is(err, hub.ErrCompanionConflict) {
				if current.ID == "" || !current.Enabled || current.Deleted {
					v.readProblem = "Bot 已停用或不可用，请重新选择。"
					return
				}
				if current.Workspace != profile.Workspace {
					v.readProblem = "Bot 的项目已变化，请重新选择。"
					return
				}
				v.binding.Profile = current
				v.problem = "Bot 配置已变化，请重新确认。"
			}
			if result.lookupErr != nil {
				v.readProblem = privateBotLookupProblem
			}
		})
	}()
}

func (p *NativePage) buildSplitBotStart(c *ui.Context) {
	v := &p.splitChat
	profile := v.binding.Profile
	ui.Column(c.Key("split-bot-new")).FillWidth().Grow(1).MinHeight(0).Justify(ui.Center).AlignItems(ui.Center).Gap(8).Padding(16).Children(func() {
		if v.loading {
			p.workspaceLoadingIcon(c, 16, c.Theme().TextMuted)
			return
		}
		if profile.ID == "" {
			return
		}
		companionAgentAvatar(c, "split-avatar", profile.Name, 42)
		kit.Text(c, profile.Name, kit.TextProps{Role: kit.RoleHeading, Strong: true, SingleLine: true, Key: "bot-name"}).MaxWidthPercent(100)
		if summary := companionRoleSummary(profile); summary != "" {
			kit.Text(c, summary, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "bot-role"}).MaxWidthPercent(94).TextAlign(ui.Center).Wrap()
		}
	})
}
