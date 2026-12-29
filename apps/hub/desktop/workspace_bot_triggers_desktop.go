//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceQuickPrompt struct {
	Key    string
	Label  string
	Prompt string
}

type workspaceBotTriggerState struct {
	loaded          bool
	busy            bool
	adding          bool
	items           []hub.BotTrigger
	problem         string
	notice          string
	kind            hub.BotTriggerKind
	targetKind      hub.BotTriggerTargetKind
	targetID        string
	title           string
	prompt          string
	intervalMinutes string
	createdSecret   string
	createdTitle    string
	deleteID        string
	deleteRevision  uint64
}

var (
	workspaceBotTriggerStatesMu sync.Mutex
	workspaceBotTriggerStates   = map[*NativePage]*workspaceBotTriggerState{}
)

func (p *NativePage) botTriggerState() *workspaceBotTriggerState {
	workspaceBotTriggerStatesMu.Lock()
	defer workspaceBotTriggerStatesMu.Unlock()
	if s, ok := workspaceBotTriggerStates[p]; ok {
		return s
	}
	s := &workspaceBotTriggerState{
		kind:            hub.BotTriggerSchedule,
		targetKind:      hub.BotTriggerTargetCompanion,
		intervalMinutes: "60",
	}
	workspaceBotTriggerStates[p] = s
	if p != nil && p.ctx != nil {
		context.AfterFunc(p.ctx, func() {
			workspaceBotTriggerStatesMu.Lock()
			if cur, ok := workspaceBotTriggerStates[p]; ok {
				cur.createdSecret = ""
				delete(workspaceBotTriggerStates, p)
			}
			workspaceBotTriggerStatesMu.Unlock()
		})
	}
	return s
}

func (p *NativePage) botTriggersAvailable() bool {
	if p == nil || p.api().Operations == nil {
		return false
	}
	return p.api().Operations.BotTriggersEnabled()
}

func (p *NativePage) openWorkspaceBotTriggers() {
	if !p.botTriggersAvailable() {
		return
	}
	v := &p.companions
	v.kind = "triggers"
	v.editor = ""
	v.selected = ""
	v.problem = ""
	v.experience.open = false
	v.knowledge.open = false
	p.setPane("companions")
	if !v.loaded {
		p.reloadWorkspaceCompanions()
	}
	p.reloadWorkspaceBotTriggers()
}

func (p *NativePage) reloadWorkspaceBotTriggers() {
	s := p.botTriggerState()
	if !p.botTriggersAvailable() || s.busy {
		return
	}
	s.busy = true
	s.problem = ""
	ctx := p.botContext()
	go func() {
		items, err := p.api().Operations.ListBotTriggers(ctx, hub.LocalCompanionOwner)
		p.dispatch(func() {
			s.busy = false
			s.loaded = true
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.items = items
		})
	}()
}

func (p *NativePage) createWorkspaceBotTrigger() {
	s := p.botTriggerState()
	if !p.botTriggersAvailable() || s.busy {
		return
	}
	title := strings.TrimSpace(s.title)
	prompt := strings.TrimSpace(s.prompt)
	targetID := strings.TrimSpace(s.targetID)
	if title == "" || prompt == "" {
		s.problem = "请填写名称和执行指令"
		return
	}
	if targetID == "" {
		if s.targetKind == hub.BotTriggerTargetCompanion && len(p.companions.profiles) > 0 {
			targetID = p.companions.profiles[0].ID
		} else if s.targetKind == hub.BotTriggerTargetGroup && len(p.companions.groups) > 0 {
			targetID = p.companions.groups[0].ID
		}
	}
	if targetID == "" {
		s.problem = "请选择目标伙伴或群聊"
		return
	}
	trig := hub.BotTrigger{
		OwnerID:    hub.LocalCompanionOwner,
		Kind:       s.kind,
		TargetKind: s.targetKind,
		TargetID:   targetID,
		Title:      title,
		Prompt:     prompt,
	}
	kind := s.kind
	if kind == hub.BotTriggerSchedule {
		mins, err := strconv.ParseInt(strings.TrimSpace(s.intervalMinutes), 10, 64)
		if err != nil || mins < hub.MinBotScheduleMinutes || mins > hub.MaxBotScheduleMinutes {
			s.problem = fmt.Sprintf("定时间隔需为 %d–%d 分钟", hub.MinBotScheduleMinutes, hub.MaxBotScheduleMinutes)
			return
		}
		trig.IntervalMinutes = mins
	}
	s.busy = true
	s.problem = ""
	s.notice = ""
	ctx := p.botContext()
	go func() {
		var (
			created   hub.BotTrigger
			rawSecret string
			err       error
		)
		if kind == hub.BotTriggerWebhook {
			created, rawSecret, err = p.api().Operations.CreateBotWebhookTrigger(ctx, hub.LocalCompanionOwner, trig.TargetKind, trig.TargetID, trig.Title, trig.Prompt)
		} else {
			created, err = p.api().Operations.CreateBotTrigger(ctx, trig)
		}
		p.dispatch(func() {
			s.busy = false
			if err != nil {
				rawSecret = ""
				s.problem = err.Error()
				return
			}
			s.adding = false
			s.title = ""
			s.prompt = ""
			if rawSecret != "" {
				s.createdSecret = rawSecret
				s.createdTitle = created.Title
				s.notice = ""
			} else {
				s.notice = "已创建定时扫描"
			}
			p.reloadWorkspaceBotTriggers()
		})
	}()
}

func (p *NativePage) setWorkspaceBotTriggerEnabled(trig hub.BotTrigger, enabled bool) {
	s := p.botTriggerState()
	if !p.botTriggersAvailable() || s.busy {
		return
	}
	s.busy = true
	s.problem = ""
	s.notice = ""
	ctx := p.botContext()
	go func() {
		_, err := p.api().Operations.SetBotTriggerEnabled(ctx, hub.LocalCompanionOwner, trig.ID, trig.Revision, enabled, enabled)
		p.dispatch(func() {
			s.busy = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			p.reloadWorkspaceBotTriggers()
		})
	}()
}

func (p *NativePage) deleteWorkspaceBotTrigger(trig hub.BotTrigger) {
	s := p.botTriggerState()
	if !p.botTriggersAvailable() || s.busy {
		return
	}
	s.busy = true
	s.problem = ""
	s.notice = ""
	ctx := p.botContext()
	go func() {
		err := p.api().Operations.DeleteBotTrigger(ctx, hub.LocalCompanionOwner, trig.ID, trig.Revision)
		p.dispatch(func() {
			s.busy = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			p.reloadWorkspaceBotTriggers()
		})
	}()
}

func (p *NativePage) botTriggerTargetName(trig hub.BotTrigger) string {
	if trig.TargetKind == hub.BotTriggerTargetCompanion {
		for _, prof := range p.companions.profiles {
			if prof.ID == trig.TargetID {
				return "伙伴 · " + prof.Name
			}
		}
		return "伙伴 · " + trig.TargetID
	}
	for _, g := range p.companions.groups {
		if g.ID == trig.TargetID {
			return "群聊 · " + g.Name
		}
	}
	return "群聊 · " + trig.TargetID
}

func (p *NativePage) buildWorkspaceBotTriggers(c *ui.Context) {
	s := p.botTriggerState()
	if !s.loaded && !s.busy {
		p.reloadWorkspaceBotTriggers()
	}
	t := c.Theme()
	pl := theme.Of(c)
	divider := t.Border.Alpha(.55)

	ui.Column(c.Key("bot-triggers-view")).Label("触发器管理").Grow(1).FillWidth().MinHeight(0).Gap(0).Children(func() {
		newTrigger := func() {
			workspaceControlAction(c, "triggers-new", "新建触发器", "plus", "primary", false, func() {
				s.adding = true
				s.problem, s.notice = "", ""
				s.deleteID, s.deleteRevision = "", 0
				if s.targetID == "" {
					if len(p.companions.profiles) > 0 {
						s.targetKind, s.targetID = hub.BotTriggerTargetCompanion, p.companions.profiles[0].ID
					} else if len(p.companions.groups) > 0 {
						s.targetKind, s.targetID = hub.BotTriggerTargetGroup, p.companions.groups[0].ID
					}
				}
			}, s.busy).Label("New bot trigger").AlignSelf(ui.Center)
		}
		ui.Row(c.Key("triggers-header")).FillWidth().Height(workspaceBotHeaderHeight).Shrink(0).Padding(0, theme.Space6).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			if s.adding {
				kit.NavBackButton(c, kit.NavBackProps{
					Key:      "triggers-add-back",
					Label:    "Back to triggers list",
					Tooltip:  "返回触发器列表 (Esc)",
					IconOnly: true,
					OnClick:  func() { s.adding = false; s.problem = "" },
				})
				kit.Text(c, "新建触发器", kit.TextProps{Role: kit.RoleHeading, Strong: true})
				return
			}
			kit.Text(c, "触发器", kit.TextProps{Role: kit.RoleHeading, Strong: true})
			kit.Text(c, fmt.Sprint(len(s.items)), kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary}).Grow(1)
			kit.IconButton(c, kiticon.Refresh, "Refresh bot triggers", kit.IconButtonProps{Key: "triggers-refresh", Tooltip: "刷新", Busy: s.busy, OnClick: p.reloadWorkspaceBotTriggers}).AlignSelf(ui.Center)
			if len(s.items) > 0 && s.createdSecret == "" {
				newTrigger()
			}
		})

		ui.Scroll(c.Key("triggers-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c.Key("triggers-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space2, theme.Space6, theme.Space6).Children(func() {
				ui.Column(c.Key("triggers-body")).FillWidth().MaxWidth(680).Gap(theme.Space4).Children(func() {
					if s.problem != "" {
						kit.Text(c, s.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "triggers-problem"}).Role(ui.RoleStatus)
					} else if s.notice != "" {
						kit.Text(c, s.notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "triggers-notice"}).Role(ui.RoleStatus)
					}

					// One-time Webhook secret banner.
					if s.createdSecret != "" {
						ui.Column(c.Key("webhook-secret-once")).Label("One-time webhook secret").FillWidth().
							Padding(theme.Space3, theme.Space4).Gap(theme.Space2).Radius(theme.RadiusCard).
							Background(theme.UI(pl.WarningBg)).Children(func() {
							ui.Row(c.Key("ws-hdr")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
								kit.Icon(c, kiticon.Warning, kit.IconProps{Small: true, Tone: kit.ToneWarning, Key: "i"})
								kit.Text(c, "Webhook 签名密钥（仅显示一次）："+s.createdTitle, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneWarning, Strong: true, SingleLine: true, Key: "t"}).Grow(1)
							})
							ui.Row(c.Key("ws-val-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
								ui.Box(c.Key("ws-val")).Grow(1).MinWidth(0).Padding(6, 10).Radius(theme.RadiusCtrl).
									Background(theme.UI(pl.Surface)).Children(func() {
									kit.Text(c, s.createdSecret, kit.TextProps{Role: kit.RoleMono, SingleLine: true, Key: "secret"})
								})
								kit.Button(c, "复制密钥", kit.ButtonProps{
									Key:  "webhook-secret-copy",
									Kind: kit.Secondary,
									OnClick: func() {
										c.WriteClipboard(s.createdSecret)
										s.notice = "已复制密钥"
									},
								})
								kit.Button(c, "已保存", kit.ButtonProps{
									Key:  "webhook-secret-dismiss",
									Kind: kit.Ghost,
									OnClick: func() {
										s.createdSecret = ""
										s.createdTitle = ""
										s.notice = ""
									},
								})
							})
						})
					}

					// Creating a trigger is separate from managing existing approvals.
					if s.adding {
						p.buildWorkspaceBotTriggerForm(c, s)
						return
					}

					// Existing triggers list (flat hairline-divided rows).
					if len(s.items) == 0 {
						if !s.busy && s.createdSecret == "" {
							kit.EmptyState(c, kit.EmptyStateProps{Icon: kiticon.Clock, Key: "triggers-empty", Title: "暂无触发器", Action: newTrigger})
						}
						return
					}
					ui.Column(c.Key("triggers-list")).FillWidth().Gap(0).Children(func() {
						for i, trig := range s.items {
							trig := trig
							if i > 0 {
								ui.Box(c.Key("t-div-" + trig.ID)).FillWidth().Height(1).Background(divider)
							}
							statusLabel, statusTone := "已暂停", kit.BadgeNeutral
							if trig.LastStatus == "route_changed" {
								statusLabel, statusTone = "路由变更", kit.BadgeWarning
							} else if trig.Enabled {
								statusLabel, statusTone = "已启用", kit.BadgeSuccess
							}
							meta := p.botTriggerTargetName(trig)
							if trig.Kind == hub.BotTriggerSchedule {
								meta += " · " + scheduleInterval(trig.IntervalMinutes)
							} else {
								meta += " · Webhook " + trig.SecretHint
							}
							ui.Row(c.Key("trig:"+trig.ID)).Label("Trigger "+trig.Title).FillWidth().
								Padding(theme.Space3, theme.Space1).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {

								ui.Column(c.Key("meta")).Grow(1).MinWidth(0).Gap(2).Children(func() {
									kit.Text(c, trig.Title, kit.TextProps{Role: kit.RoleBody, Strong: true, SingleLine: true, Key: "title"})
									kit.Text(c, meta, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "sub"})
									if trig.LastError != "" {
										kit.Text(c, trig.LastError, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "err"}).Wrap().FillWidth()
									}
								})
								if s.deleteID == trig.ID && s.deleteRevision == trig.Revision {
									workspaceControlButton(c, "trig-cancel-delete-"+trig.ID, "取消", "ghost", s.busy).Label("Cancel trigger deletion").OnClick(func() { s.deleteID, s.deleteRevision = "", 0 })
									workspaceControlButton(c, "trig-confirm-delete-"+trig.ID, "确认删除", "danger", s.busy).Label("Confirm delete trigger " + trig.Title).OnClick(func() { p.deleteWorkspaceBotTrigger(trig) })
									return
								}
								kit.Badge(c, statusLabel, kit.BadgeProps{Tone: statusTone, Key: "status"})
								if trig.Enabled {
									workspaceControlButton(c, "trig-pause-"+trig.ID, "暂停", "ghost", s.busy).Label("Pause trigger " + trig.Title).AlignSelf(ui.Center).OnClick(func() { p.setWorkspaceBotTriggerEnabled(trig, false) })
								} else {
									workspaceControlButton(c, "trig-enable-"+trig.ID, "启用", "secondary", s.busy).Label("Enable trigger " + trig.Title).AlignSelf(ui.Center).Tooltip("确认当前执行目标与计费路径并启用").OnClick(func() { p.setWorkspaceBotTriggerEnabled(trig, true) })
								}
								kit.IconButton(c, kiticon.Trash, "Review delete trigger "+trig.Title, kit.IconButtonProps{Key: "trig-del-" + trig.ID, Disabled: s.busy, Tooltip: "删除触发器…", OnClick: func() { s.deleteID, s.deleteRevision = trig.ID, trig.Revision }}).AlignSelf(ui.Center)
							})
						}
					})
				})
			})
		})
	})
}

func (p *NativePage) buildWorkspaceBotTriggerForm(c *ui.Context, s *workspaceBotTriggerState) {
	type targetRef struct {
		kind hub.BotTriggerTargetKind
		id   string
	}
	target := targetRef{s.targetKind, s.targetID}
	var targets []kit.Option[targetRef]
	selected := false
	addTarget := func(kind hub.BotTriggerTargetKind, id, label string) {
		ref := targetRef{kind, id}
		selected = selected || ref == target
		targets = append(targets, kit.Option[targetRef]{Value: ref, Label: label})
	}
	for _, prof := range p.companions.profiles {
		addTarget(hub.BotTriggerTargetCompanion, prof.ID, "伙伴 · "+prof.Name)
	}
	for _, g := range p.companions.groups {
		addTarget(hub.BotTriggerTargetGroup, g.ID, "群聊 · "+g.Name)
	}
	placeholder := "选择伙伴或群聊"
	if len(targets) == 0 {
		placeholder = "请先新建伙伴或群聊"
	}
	ui.Column(c.Key("trigger-create-form")).FillWidth().MaxWidth(560).AlignSelf(ui.Center).Gap(theme.Space6).Children(func() {
		ui.Row(c.Key("tf-title-row")).FillWidth().Gap(theme.Space4).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("tf-title")).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				kit.Text(c, "名称", kit.TextProps{Tone: kit.ToneSecondary})
				workspaceControlInput(c, "trigger-title", &s.title).Label("Trigger title").FillWidth().Disabled(s.busy)
			})
			ui.Column(c.Key("tf-kind")).Width(136).Shrink(0).Gap(theme.Space2).Children(func() {
				kit.Text(c, "触发方式", kit.TextProps{Tone: kit.ToneSecondary})
				kit.Select(c, &s.kind, []kit.Option[hub.BotTriggerKind]{{Value: hub.BotTriggerSchedule, Label: "定时扫描"}, {Value: hub.BotTriggerWebhook, Label: "Webhook"}}, kit.SelectProps{Label: "Trigger kind", Key: "trigger-kind", Disabled: s.busy}).FillWidth()
			})
		})
		ui.Row(c.Key("tf-target-row")).FillWidth().Gap(theme.Space4).AlignItems(ui.Start).Children(func() {
			ui.Column(c.Key("tf-target")).Grow(1).MinWidth(0).Gap(theme.Space2).Children(func() {
				kit.Text(c, "执行目标", kit.TextProps{Tone: kit.ToneSecondary})
				kit.Select(c, &target, targets, kit.SelectProps{Key: "trigger-target", Label: "Trigger target", Placeholder: placeholder, Disabled: s.busy || len(targets) == 0, PopupMaxHeight: 320}).FillWidth().OnChange(func() {
					s.targetKind, s.targetID = target.kind, target.id
				})
			})
			if s.kind == hub.BotTriggerSchedule {
				ui.Column(c.Key("tf-interval")).Width(136).Shrink(0).Gap(theme.Space2).Children(func() {
					kit.Text(c, "间隔（分钟）", kit.TextProps{Tone: kit.ToneSecondary})
					workspaceControlInput(c, "trigger-interval", &s.intervalMinutes).Label("Trigger interval minutes").Tooltip(fmt.Sprintf("%d–%d 分钟", hub.MinBotScheduleMinutes, hub.MaxBotScheduleMinutes)).FillWidth().Disabled(s.busy)
				})
			}
		})
		ui.Column(c.Key("tf-prompt")).FillWidth().Gap(theme.Space2).Children(func() {
			kit.Text(c, "执行指令", kit.TextProps{Tone: kit.ToneSecondary})
			workspaceControlTextArea(c, "trigger-prompt", &s.prompt).Label("Trigger prompt").FillWidth().Height(128).Disabled(s.busy)
		})
		ui.Row(c.Key("tf-actions")).FillWidth().Justify(ui.End).Gap(theme.Space2).Children(func() {
			workspaceControlButton(c, "trigger-cancel", "取消", "ghost", s.busy).OnClick(func() { s.adding = false; s.problem = "" })
			workspaceControlButton(c, "trigger-save", "创建并暂停", "primary", s.busy || !selected).Label("Save bot trigger").OnClick(p.createWorkspaceBotTrigger)
		})
	})
}

// Quick actions stage drafts only. They never start a turn.
func buildWorkspaceQuickPrompts(c *ui.Context, key string, items []workspaceQuickPrompt, onPick func(string)) {
	ui.Row(c.Key(key)).Wrap().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		for _, item := range items {
			kit.Button(c, item.Label, kit.ButtonProps{Key: item.Key, Kind: kit.Ghost, Tooltip: item.Prompt, OnClick: func() { onPick(item.Prompt) }})
		}
	})
}
