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
	open           bool
	scope          hub.CompanionExperienceScope
	companionID    string
	companionName  string
	loaded         bool
	busy           bool
	items          []hub.CompanionExperienceItem
	problem        string
	adding         bool
	kind           hub.CompanionExperienceKind
	title          string
	content        string
	groupAllowed   bool
	deleteID       string
	deleteRevision uint64
	// Group shared-spec mounting cache.
	sharedGroupID string
	sharedSpecs   []hub.CompanionExperienceItem
	linkedIDs     map[string]bool
}

func (p *NativePage) companionExperienceService() bool {
	if p == nil || p.api().Operations == nil {
		return false
	}
	return p.api().Operations.CompanionExperienceEnabled()
}

func (p *NativePage) openWorkspaceCompanionExperience(profile hub.CompanionProfile) {
	v := &p.companions
	e := &v.experience
	e.open = true
	e.scope = hub.CompanionScopePersonal
	e.companionID = profile.ID
	e.companionName = profile.Name
	e.adding = false
	e.deleteID, e.deleteRevision = "", 0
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
	e.deleteID, e.deleteRevision = "", 0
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
		items, err := p.api().Operations.ListCompanionExperience(p.ctx, hub.LocalCompanionOwner, scope, compID, false)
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
		specs, err := p.api().Operations.ListCompanionExperience(p.ctx, hub.LocalCompanionOwner, hub.CompanionScopeShared, "", false)
		var linked []string
		if err == nil {
			linked, err = p.api().Operations.ListGroupSharedSpecIDs(p.ctx, hub.LocalCompanionOwner, groupID)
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
		err := p.api().Operations.SetGroupSharedSpecLinked(p.ctx, hub.LocalCompanionOwner, groupID, itemID, linked)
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
		_, err := p.api().Operations.SaveCompanionExperience(p.ctx, item)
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
		_, err := p.api().Operations.SetCompanionExperienceStatus(p.ctx, hub.LocalCompanionOwner, item.ID, item.Revision, next)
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
		_, err := p.api().Operations.SetCompanionExperienceGroupAllowed(p.ctx, hub.LocalCompanionOwner, item.ID, item.Revision, !item.GroupAllowed)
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
		err := p.api().Operations.DeleteCompanionExperience(p.ctx, hub.LocalCompanionOwner, item.ID, item.Revision)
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

	addItem := func() {
		workspaceControlAction(c, "exp-add", addLabel, "plus", "primary", false, func() {
			e.adding = true
			e.deleteID, e.deleteRevision = "", 0
			e.problem = ""
		}, e.busy || !p.companionExperienceService()).Tooltip(addTip).Label(addLabel).AlignSelf(ui.Center)
	}
	if e.adding {
		title = addLabel
	}
	ui.Row(c.Key("exp-header")).FillWidth().Height(workspaceBotHeaderHeight).Padding(0, theme.Space6).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		if e.adding {
			kit.NavBackButton(c, kit.NavBackProps{
				Key:      "exp-add-back",
				Label:    "Back to experience list",
				Tooltip:  "返回列表 (Esc)",
				IconOnly: true,
				OnClick:  func() { e.adding = false; e.problem = "" },
			})
		} else if !isShared {
			kit.NavBackButton(c, kit.NavBackProps{
				Key:      "exp-back",
				Label:    "Back to companion",
				Tooltip:  "返回 (Esc)",
				IconOnly: true,
				OnClick:  func() { e.open = false },
			})
		}
		kit.Text(c, title, kit.TextProps{Role: kit.RoleHeading, Strong: true, SingleLine: true, Key: "title"}).Grow(1).MinWidth(0)
		if !e.adding {
			workspaceIconAction(c, "exp-refresh", "刷新", "refresh-cw").Tooltip("刷新").Disabled(e.busy).OnClick(p.reloadWorkspaceCompanionExperience)
			if len(e.items) > 0 {
				addItem()
			}
		}
	})

	ui.Scroll(c.Key("exp-scroll")).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c.Key("exp-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space2, theme.Space6, theme.Space6).Children(func() {
			ui.Column(c.Key("exp-body")).FillWidth().MaxWidth(680).Gap(theme.Space4).Children(func() {
				if e.problem != "" {
					kit.Text(c, e.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "exp-problem"}).Role(ui.RoleStatus)
				}
				if !p.companionExperienceService() {
					kit.Text(c, "当前存储未启用经验库", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "exp-unavail"})
					return
				}
				if e.adding {
					ui.Column(c.Key("exp-form")).FillWidth().AlignSelf(ui.Center).MaxWidth(560).Gap(theme.Space6).Children(func() {
						if !isShared {
							kindLabel := "工作经验"
							if e.kind == hub.CompanionKindSummary {
								kindLabel = "工作总结"
							}
							workspaceControlSelect(c, "exp-kind", &kindLabel, []string{"工作经验", "工作总结"}).FillWidth().Disabled(e.busy).
								Label("Experience kind").OnChange(func() {
								if kindLabel == "工作总结" {
									e.kind = hub.CompanionKindSummary
								} else {
									e.kind = hub.CompanionKindExperience
								}
							})
						}
						kit.Field(c, kit.FieldProps{Key: "exp-title-field", Title: "标题"}, func() {
							workspaceControlInput(c, "exp-title", &e.title).Label("Experience title").FillWidth().Disabled(e.busy)
						})
						kit.Field(c, kit.FieldProps{Key: "exp-content-field", Title: "内容", Hint: addTip}, func() {
							workspaceControlTextArea(c, "exp-content", &e.content).Label("Experience content").Height(148).FillWidth().Disabled(e.busy)
						})
						if !isShared {
							workspaceControlCheckbox(c, "exp-group-allowed", &e.groupAllowed, "可带入项目群聊（仅通用方法论）").
								Disabled(e.busy)
						}
						ui.Row(c.Key("exp-form-actions")).FillWidth().Wrap().Gap(theme.Space2).Justify(ui.End).Children(func() {
							kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", Kind: kit.Ghost, Disabled: e.busy, OnClick: func() { e.adding = false }})
							kit.Button(c, "存为草稿", kit.ButtonProps{Key: "draft", Kind: kit.Secondary, Disabled: e.busy, OnClick: func() { p.saveNewCompanionExperience(false) }})
							kit.Button(c, "保存并确认", kit.ButtonProps{Key: "confirm", Kind: kit.Primary, Disabled: e.busy, OnClick: func() { p.saveNewCompanionExperience(true) }})
						})
					})
					return
				}
				if len(e.items) == 0 {
					if e.busy {
						p.workspaceLoadingIcon(c, 16, t.TextMuted)
						return
					}
					empty := "暂无个人经验或工作总结"
					if isShared {
						empty = "暂无公共规范"
					}
					kit.EmptyState(c, kit.EmptyStateProps{Key: "exp-empty", Icon: kiticon.Book, Title: empty, Action: addItem})
					return
				}
				for i, item := range e.items {
					item := item
					if i > 0 {
						ui.Box(c.Key("exp-div-" + item.ID)).FillWidth().Height(1).Background(divider)
					}
					statusLabel, statusTone := "草稿", kit.BadgeWarning
					if item.Status == hub.CompanionExpConfirmed {
						statusLabel, statusTone = "已确认", kit.BadgeSuccess
					} else if item.Status == hub.CompanionExpArchived {
						statusLabel, statusTone = "已归档", kit.BadgeNeutral
					}
					ui.Column(c.Key("exp-item:"+item.ID)).FillWidth().Padding(theme.Space3, 0).Gap(theme.Space2).Children(func() {
						ui.Row(c.Key("top")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							kit.Text(c, item.Title, kit.TextProps{Role: kit.RoleSubtitle, Strong: true, Key: "title"}).Grow(1).MinWidth(0)
							kit.Badge(c, statusLabel, kit.BadgeProps{Tone: statusTone, Key: "status"})
						})
						if !isShared {
							kind, scope := "工作经验", "仅限私聊"
							if item.Kind == hub.CompanionKindSummary {
								kind = "工作总结"
							}
							if item.GroupAllowed {
								scope = "可带入群"
							}
							kit.Text(c, kind+" · "+scope, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
						}
						ui.Text(c, item.Content).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap()
						ui.Row(c.Key("actions")).FillWidth().Wrap().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							if e.deleteID == item.ID && e.deleteRevision == item.Revision {
								workspaceControlButton(c, "cancel-delete", "取消", "ghost", e.busy).OnClick(func() { e.deleteID, e.deleteRevision = "", 0 })
								workspaceControlButton(c, "confirm-delete", "确认删除", "danger", e.busy).OnClick(func() { p.deleteCompanionExperienceItem(item) })
								return
							}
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
							ui.Spacer(c)
							kit.IconButton(c, kiticon.Trash, "Review delete "+item.Title, kit.IconButtonProps{Key: "delete", Tooltip: "删除…", Disabled: e.busy, OnClick: func() { e.deleteID, e.deleteRevision = item.ID, item.Revision }})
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
	ui.Column(c.Key("group-shared-specs")).FillWidth().Gap(theme.Space2).Children(func() {
		kit.Text(c, fmt.Sprintf("挂载的公共规范（%d）", len(e.linkedIDs)), kit.TextProps{Role: kit.RoleCaption, Strong: true, Key: "title"})
		for _, spec := range e.sharedSpecs {
			spec := spec
			checked := e.linkedIDs[spec.ID]
			workspaceControlCheckbox(c, "mount-spec-"+spec.ID, &checked, spec.Title).Disabled(p.companions.group.Deleted || p.workspaceCompanionGroupRunning()).
				OnChange(func() {
					p.toggleGroupSharedSpec(groupID, spec.ID, checked)
				})
		}
	})
}
