//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceCompanionExperienceState struct {
	open         bool
	scope        hub.CompanionExperienceScope
	companionID  string
	companionName string
	loaded       bool
	busy         bool
	items        []hub.CompanionExperienceItem
	problem      string
	adding       bool
	kind         hub.CompanionExperienceKind
	title        string
	content      string
	groupAllowed bool
	// Group shared-spec mounting cache.
	sharedGroupID string
	sharedSpecs   []hub.CompanionExperienceItem
	linkedIDs     map[string]bool
}

func (p *NativePage) companionExperienceService() bool {
	return p != nil && p.Service != nil && p.Service.CompanionExperienceEnabled()
}

func (p *NativePage) openWorkspaceCompanionExperience(profile hub.CompanionProfile) {
	v := &p.companions
	e := &v.experience
	e.open = true
	e.scope = hub.CompanionScopePersonal
	e.companionID = profile.ID
	e.companionName = profile.Name
	e.adding = false
	e.problem = ""
	e.kind = hub.CompanionKindExperience
	e.groupAllowed = false
	p.reloadWorkspaceCompanionExperience()
}

func (p *NativePage) openWorkspaceSharedSpecs() {
	v := &p.companions
	e := &v.experience
	v.kind = "shared"
	v.editor = ""
	v.selected = ""
	v.knowledge.open = false
	e.open = true
	e.scope = hub.CompanionScopeShared
	e.companionID = ""
	e.companionName = "公共规范"
	e.adding = false
	e.problem = ""
	e.kind = hub.CompanionKindSpec
	e.groupAllowed = false
	p.reloadWorkspaceCompanionExperience()
}

func (p *NativePage) reloadWorkspaceCompanionExperience() {
	e := &p.companions.experience
	if !p.companionExperienceService() {
		e.loaded = true
		e.items = nil
		e.problem = ""
		return
	}
	scope, compID := e.scope, e.companionID
	e.busy = true
	e.problem = ""
	go func() {
		items, err := p.Service.ListCompanionExperience(p.ctx, hub.LocalCompanionOwner, scope, compID, false)
		p.dispatch(func() {
			e.busy = false
			e.loaded = true
			if e.scope != scope || e.companionID != compID {
				return
			}
			if err != nil {
				e.problem = err.Error()
				return
			}
			e.items = items
		})
	}()
}

func (p *NativePage) reloadGroupSharedSpecs(groupID string) {
	e := &p.companions.experience
	if !p.companionExperienceService() || groupID == "" {
		e.sharedGroupID = groupID
		e.sharedSpecs = nil
		e.linkedIDs = nil
		return
	}
	go func() {
		specs, err := p.Service.ListCompanionExperience(p.ctx, hub.LocalCompanionOwner, hub.CompanionScopeShared, "", false)
		var linked []string
		if err == nil {
			linked, err = p.Service.ListGroupSharedSpecIDs(p.ctx, hub.LocalCompanionOwner, groupID)
		}
		p.dispatch(func() {
			if err != nil {
				return
			}
			e.sharedGroupID = groupID
			e.sharedSpecs = nil
			for _, it := range specs {
				if it.Status == hub.CompanionExpConfirmed {
					e.sharedSpecs = append(e.sharedSpecs, it)
				}
			}
			e.linkedIDs = make(map[string]bool, len(linked))
			for _, id := range linked {
				e.linkedIDs[id] = true
			}
		})
	}()
}

func (p *NativePage) toggleGroupSharedSpec(groupID, itemID string, linked bool) {
	if !p.companionExperienceService() || groupID == "" || itemID == "" {
		return
	}
	e := &p.companions.experience
	go func() {
		err := p.Service.SetGroupSharedSpecLinked(p.ctx, hub.LocalCompanionOwner, groupID, itemID, linked)
		p.dispatch(func() {
			if err != nil {
				p.companions.knowledge.problem = err.Error()
				return
			}
			if e.linkedIDs == nil {
				e.linkedIDs = map[string]bool{}
			}
			if linked {
				e.linkedIDs[itemID] = true
			} else {
				delete(e.linkedIDs, itemID)
			}
		})
	}()
}

func (p *NativePage) saveNewCompanionExperience(confirmNow bool) {
	e := &p.companions.experience
	if !p.companionExperienceService() || e.busy {
		return
	}
	title := strings.TrimSpace(e.title)
	content := strings.TrimSpace(e.content)
	if title == "" || content == "" {
		e.problem = "请填写标题和内容"
		return
	}
	status := hub.CompanionExpDraft
	if confirmNow {
		status = hub.CompanionExpConfirmed
	}
	kind := e.kind
	if e.scope == hub.CompanionScopeShared {
		kind = hub.CompanionKindSpec
	} else if kind == "" {
		kind = hub.CompanionKindExperience
	}
	item := hub.CompanionExperienceItem{
		OwnerID:      hub.LocalCompanionOwner,
		Scope:        e.scope,
		CompanionID:  e.companionID,
		Kind:         kind,
		Status:       status,
		GroupAllowed: e.scope == hub.CompanionScopePersonal && e.groupAllowed,
		Title:        title,
		Content:      content,
	}
	e.busy = true
	e.problem = ""
	go func() {
		_, err := p.Service.SaveCompanionExperience(p.ctx, item)
		p.dispatch(func() {
			e.busy = false
			if err != nil {
				e.problem = err.Error()
				return
			}
			e.adding = false
			e.title = ""
			e.content = ""
			e.groupAllowed = false
			p.reloadWorkspaceCompanionExperience()
		})
	}()
}

func (p *NativePage) updateCompanionExperienceStatus(item hub.CompanionExperienceItem, next hub.CompanionExperienceStatus) {
	e := &p.companions.experience
	if !p.companionExperienceService() || e.busy {
		return
	}
	e.busy = true
	go func() {
		_, err := p.Service.SetCompanionExperienceStatus(p.ctx, hub.LocalCompanionOwner, item.ID, item.Revision, next)
		p.dispatch(func() {
			e.busy = false
			if err != nil {
				e.problem = err.Error()
				return
			}
			p.reloadWorkspaceCompanionExperience()
		})
	}()
}

func (p *NativePage) toggleCompanionExperienceGroupAllowed(item hub.CompanionExperienceItem) {
	e := &p.companions.experience
	if !p.companionExperienceService() || e.busy {
		return
	}
	e.busy = true
	go func() {
		_, err := p.Service.SetCompanionExperienceGroupAllowed(p.ctx, hub.LocalCompanionOwner, item.ID, item.Revision, !item.GroupAllowed)
		p.dispatch(func() {
			e.busy = false
			if err != nil {
				e.problem = err.Error()
				return
			}
			p.reloadWorkspaceCompanionExperience()
		})
	}()
}

func (p *NativePage) deleteCompanionExperienceItem(item hub.CompanionExperienceItem) {
	e := &p.companions.experience
	if !p.companionExperienceService() || e.busy {
		return
	}
	e.busy = true
	go func() {
		err := p.Service.DeleteCompanionExperience(p.ctx, hub.LocalCompanionOwner, item.ID, item.Revision)
		p.dispatch(func() {
			e.busy = false
			if err != nil {
				e.problem = err.Error()
				return
			}
			p.reloadWorkspaceCompanionExperience()
		})
	}()
}

func (p *NativePage) buildWorkspaceCompanionExperience(c *ui.Context) {
	e := &p.companions.experience
	t := c.Theme()
	pl := theme.Of(c)
	isShared := e.scope == hub.CompanionScopeShared
	divider := t.Border.Alpha(.55)
	title := e.companionName + " · 经验与总结"
	addLabel := "记录经验"
	addTip := "沉淀个人工作经验或总结；勾选“可带入群聊”且已确认后才会进入项目群"
	if isShared {
		title = "公共规范"
		addLabel = "新建规范"
		addTip = "仅存跨项目非敏感流程规范；证书私钥与密钥请勿写入"
	}

	ui.Row(c.Key("exp-header")).FillWidth().Height(52).Padding(0, theme.Space6).Gap(theme.Space3).AlignItems(ui.Center).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, divider, 0)
		}).Children(func() {
		if !isShared {
			kit.IconButton(c, kiticon.ChevronLeft, "Back to companion", kit.IconButtonProps{
				Key:     "exp-back",
				Tooltip: "返回",
				OnClick: func() { e.open = false },
			})
		}
		kit.Text(c, title, kit.TextProps{Role: kit.RoleSubtitle, Strong: true, SingleLine: true, Key: "title"}).Grow(1).MinWidth(0)
		kit.Button(c, addLabel, kit.ButtonProps{
			Key:      "exp-add",
			Kind:     kit.Primary,
			Icon:     kiticon.Plus,
			Tooltip:  addTip,
			Disabled: e.busy || !p.companionExperienceService(),
			OnClick: func() {
				e.adding = true
				e.problem = ""
			},
		})
		workspaceIconAction(c, "exp-refresh", "刷新", "refresh-cw").
			Tooltip("刷新").Disabled(e.busy).OnClick(p.reloadWorkspaceCompanionExperience)
	})

	ui.Scroll(c.Key("exp-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c.Key("exp-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space6).Children(func() {
			ui.Column(c.Key("exp-body")).FillWidth().MaxWidth(680).Gap(theme.Space4).Children(func() {
				if e.problem != "" {
					kit.Text(c, e.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "exp-problem"}).Role(ui.RoleStatus)
				}
				if !p.companionExperienceService() {
					kit.Text(c, "当前存储未启用经验库", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "exp-unavail"})
					return
				}
				if e.adding {
					ui.Column(c.Key("exp-form")).FillWidth().Padding(theme.Space4).Gap(theme.Space3).
						Radius(theme.RadiusCard).Background(theme.UI(pl.Subtle)).Border(1, theme.UI(pl.Border)).Children(func() {
						if !isShared {
							kindLabel := "工作经验"
							if e.kind == hub.CompanionKindSummary {
								kindLabel = "工作总结"
							}
							workspaceControlSelect(c, "exp-kind", &kindLabel, []string{"工作经验", "工作总结"}).
								Label("Experience kind").OnChange(func() {
								if kindLabel == "工作总结" {
									e.kind = hub.CompanionKindSummary
								} else {
									e.kind = hub.CompanionKindExperience
								}
							})
						}
						workspaceControlInput(c, "exp-title", &e.title).Placeholder("标题").FillWidth().Disabled(e.busy)
						workspaceControlTextArea(c, "exp-content", &e.content).Placeholder("内容").Height(96).FillWidth().Disabled(e.busy)
						if !isShared {
							workspaceControlCheckbox(c, "exp-group-allowed", &e.groupAllowed, "可带入项目群聊（仅通用方法论）").
								Disabled(e.busy)
						}
						ui.Row(c.Key("exp-form-actions")).FillWidth().Gap(theme.Space2).Justify(ui.End).Children(func() {
							kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", Kind: kit.Ghost, Disabled: e.busy, OnClick: func() { e.adding = false }})
							kit.Button(c, "存为草稿", kit.ButtonProps{Key: "draft", Kind: kit.Secondary, Disabled: e.busy, OnClick: func() { p.saveNewCompanionExperience(false) }})
							kit.Button(c, "保存并确认", kit.ButtonProps{Key: "confirm", Kind: kit.Primary, Disabled: e.busy, OnClick: func() { p.saveNewCompanionExperience(true) }})
						})
					})
				}
				if len(e.items) == 0 && !e.adding {
					ui.Row(c.Key("exp-empty")).FillWidth().MinHeight(72).AlignItems(ui.Center).Children(func() {
						empty := "暂无个人经验或工作总结"
						if isShared {
							empty = "暂无公共规范"
						}
						kit.Text(c, empty, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "text"})
					})
					return
				}
				for i, item := range e.items {
					item := item
					if i > 0 {
						ui.Box(c.Key("exp-div-"+item.ID)).FillWidth().Height(1).Background(divider)
					}
					statusLabel, statusTone := "草稿", kit.BadgeWarning
					if item.Status == hub.CompanionExpConfirmed {
						statusLabel, statusTone = "已确认", kit.BadgeSuccess
					} else if item.Status == hub.CompanionExpArchived {
						statusLabel, statusTone = "已归档", kit.BadgeNeutral
					}
					ui.Column(c.Key("exp-item:"+item.ID)).FillWidth().Padding(theme.Space3, 0).Gap(theme.Space2).Children(func() {
						ui.Row(c.Key("top")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							kit.Badge(c, statusLabel, kit.BadgeProps{Tone: statusTone, Key: "status"})
							if !isShared {
								kindText := "经验"
								if item.Kind == hub.CompanionKindSummary {
									kindText = "总结"
								}
								kit.Badge(c, kindText, kit.BadgeProps{Tone: kit.BadgeNeutral, Key: "kind"})
								scopeText, scopeTone := "仅限私聊", kit.BadgeNeutral
								if item.GroupAllowed {
									scopeText, scopeTone = "可带入群", kit.BadgeAccent
								}
								kit.Badge(c, scopeText, kit.BadgeProps{Tone: scopeTone, Key: "scope"})
							}
							kit.Text(c, item.Title, kit.TextProps{Role: kit.RoleBody, Strong: true, SingleLine: true, Key: "title"}).Grow(1).MinWidth(0)
						})
						ui.Text(c, item.Content).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
						ui.Row(c.Key("actions")).FillWidth().Gap(theme.Space2).Justify(ui.End).Children(func() {
							if item.Status == hub.CompanionExpDraft {
								kit.Button(c, "确认生效", kit.ButtonProps{Key: "confirm", Kind: kit.Secondary, Disabled: e.busy, OnClick: func() {
									p.updateCompanionExperienceStatus(item, hub.CompanionExpConfirmed)
								}})
							}
							if !isShared {
								toggleLabel := "允许带入群"
								if item.GroupAllowed {
									toggleLabel = "改为仅私聊"
								}
								kit.Button(c, toggleLabel, kit.ButtonProps{Key: "toggle-group", Kind: kit.Ghost, Disabled: e.busy, OnClick: func() {
									p.toggleCompanionExperienceGroupAllowed(item)
								}})
							}
							kit.Button(c, "归档", kit.ButtonProps{Key: "archive", Kind: kit.Ghost, Disabled: e.busy, OnClick: func() {
								p.updateCompanionExperienceStatus(item, hub.CompanionExpArchived)
							}})
							kit.Button(c, "删除", kit.ButtonProps{Key: "delete", Kind: kit.Danger, Disabled: e.busy, OnClick: func() {
								p.deleteCompanionExperienceItem(item)
							}})
						})
					})
				}
			})
		})
	})
}

func (p *NativePage) buildGroupSharedSpecsMount(c *ui.Context, groupID string) {
	if !p.companionExperienceService() || groupID == "" {
		return
	}
	e := &p.companions.experience
	if e.sharedGroupID != groupID {
		e.sharedGroupID = groupID
		p.reloadGroupSharedSpecs(groupID)
	}
	if len(e.sharedSpecs) == 0 {
		return
	}
	pl := theme.Of(c)
	ui.Column(c.Key("group-shared-specs")).FillWidth().Padding(theme.Space3).Gap(theme.Space2).
		Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Border(1, theme.UI(pl.Border)).Children(func() {
		kit.Text(c, fmt.Sprintf("挂载的公共规范（%d）", len(e.linkedIDs)), kit.TextProps{Role: kit.RoleCaption, Strong: true, Key: "title"})
		for _, spec := range e.sharedSpecs {
			spec := spec
			checked := e.linkedIDs[spec.ID]
			workspaceControlCheckbox(c, "mount-spec-"+spec.ID, &checked, spec.Title).
				OnChange(func() {
					p.toggleGroupSharedSpec(groupID, spec.ID, checked)
				})
		}
	})
}
