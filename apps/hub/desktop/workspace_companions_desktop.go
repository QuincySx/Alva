//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type workspaceCompanionState struct {
	busy, running, stopping                        bool
	groupReloadPending                             bool
	pendingPrivateRead                             func()
	loaded                                         bool
	archive                                        hub.CompanionArchive
	memberHistory                                  string
	archiveProblem                                 string
	historyWarning                                 string
	messageBefore, roundBefore                     string
	moreMessages, moreRounds                       bool
	profiles                                       []hub.CompanionProfile
	groups                                         []hub.CompanionGroup
	profile                                        hub.CompanionProfile
	group                                          hub.CompanionGroup
	groupDraft                                     hub.CompanionGroup
	groupEpoch                                     uint64
	selected, kind, editor, problem, query, prompt string
	approved, deleteConfirm                        bool
	members                                        map[string]bool
	mentions                                       map[string]bool
	messages                                       []hub.CompanionMessage
	rounds                                         []hub.CompanionRound
	conversation                                   hub.CompanionConversation
	scope                                          uint64
	skillSource, skillName                         string
	skillGroupAllowed                              bool
	skillCatalog                                   []product.ComposerCatalogEntry
	approvedProfiles                               []hub.CompanionProfile
	roundReviews                                   map[string]product.CompanionRoundReview
	roundApprovals                                 map[string]uint64
	terminationRound                               string
	knowledge                                      workspaceCompanionKnowledgeState
	experience                                     workspaceCompanionExperienceState
}

// openWorkspaceBotUnified opens the single unified Alva Bot workspace containing
// the overview console ("总控台"), partners ("智能体"), and groups ("群聊").
func (p *NativePage) openWorkspaceBotUnified() {
	if p.api().Companions() == nil {
		p.openWorkspaceBot()
		return
	}
	p.setPane("companions")
	if !p.companions.loaded {
		p.reloadWorkspaceCompanions()
	}
	if p.api().Teams() != nil && p.companions.selected == "" && p.companions.editor == "" {
		p.companions.kind = "overview"
		p.reloadWorkspaceBot()
	}
}

func (p *NativePage) openWorkspaceCompanions() {
	p.setPane("companions")
	if !p.companions.loaded {
		p.reloadWorkspaceCompanions()
	}
}

func (p *NativePage) openNewWorkspaceCompanion() {
	p.setPane("companions")
	if !p.companions.loaded {
		p.reloadWorkspaceCompanions()
	}
	p.newWorkspaceCompanion()
}

func (p *NativePage) openNewWorkspaceCompanionGroup() {
	p.setPane("companions")
	if !p.companions.loaded {
		p.reloadWorkspaceCompanions()
	}
	p.newWorkspaceCompanionGroup()
}

func (p *NativePage) openWorkspaceCompanionByID(id string, edit bool) {
	if id == "" || p.api().Companions() == nil {
		p.openWorkspaceCompanions()
		return
	}
	p.setPane("companions")
	for _, prof := range p.companions.profiles {
		if prof.ID == id {
			p.selectWorkspaceCompanion(prof)
			if edit {
				p.companions.editor = "profile"
			}
			return
		}
	}
	v := &p.companions
	if v.busy {
		return
	}
	v.busy = true
	go func() {
		profiles, err := p.api().Companions().List(p.ctx, hub.LocalCompanionOwner)
		var groups []hub.CompanionGroup
		if err == nil {
			groups, err = p.api().Companions().Groups(p.ctx, hub.LocalCompanionOwner)
		}
		p.finishCompanionWork(func() {
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.profiles, v.groups, v.loaded = profiles, groups, true
			for _, prof := range profiles {
				if prof.ID == id {
					p.selectWorkspaceCompanion(prof)
					if edit {
						v.editor = "profile"
					}
					return
				}
			}
		})
	}()
}
func (p *NativePage) reloadWorkspaceCompanions() {
	v := &p.companions
	if v.busy || p.api().Companions() == nil {
		return
	}
	v.busy = true
	go func() {
		profiles, err := p.api().Companions().List(p.ctx, hub.LocalCompanionOwner)
		var archive hub.CompanionArchive
		var archiveErr error
		var groups []hub.CompanionGroup
		if err == nil {
			groups, err = p.api().Companions().Groups(p.ctx, hub.LocalCompanionOwner)
		}
		if err == nil {
			archive, archiveErr = p.api().Companions().Archive(p.ctx, hub.LocalCompanionOwner)
		}
		p.finishCompanionWork(func() {
			defer func() {
				if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
			}()
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.profiles, v.groups, v.loaded = profiles, groups, true
			v.archiveProblem = ""
			if archiveErr == nil {
				v.archive = archive
			} else if errors.Is(archiveErr, engine.ErrUnsupported) {
				v.archive = hub.CompanionArchive{}
				v.archiveProblem = "当前存储不支持已删除历史浏览"
			} else {
				v.archiveProblem = archiveErr.Error()
			}
			v.problem = ""
		})
	}()
}
func (p *NativePage) selectWorkspaceCompanion(profile hub.CompanionProfile) {
	v := &p.companions
	profile.Skills = append([]hub.CompanionSkill(nil), profile.Skills...)
	v.profile = profile
	v.group = hub.CompanionGroup{}
	v.groupDraft = hub.CompanionGroup{}
	v.groupEpoch++
	v.kind = "profile"
	v.memberHistory = ""
	v.selected = profile.ID
	v.editor = ""
	v.conversation = hub.CompanionConversation{}
	p.clearWorkspaceCompanionGroupHistory()
	v.problem = ""
	v.approved = false
	v.deleteConfirm = false
	v.prompt = ""
	v.knowledge.reset()
	v.experience.open = false
	p.loadWorkspaceCompanionPrivate(profile.ID, p.generation)
}
func (p *NativePage) selectWorkspaceCompanionGroup(group hub.CompanionGroup) {
	v := &p.companions
	group.Members = append([]string(nil), group.Members...)
	v.group = group
	v.groupDraft = hub.CompanionGroup{}
	v.groupEpoch++
	v.profile = hub.CompanionProfile{}
	v.kind = "group"
	v.memberHistory = ""
	v.selected = group.ID
	v.editor = ""
	v.conversation = hub.CompanionConversation{}
	p.clearWorkspaceCompanionGroupHistory()
	v.scope = group.ScopeRevision
	v.mentions = make(map[string]bool)
	v.approved = false
	v.approvedProfiles = nil
	v.deleteConfirm = false
	v.prompt = ""
	v.knowledge.reset()
	p.loadWorkspaceCompanionGroup()
}
func (p *NativePage) clearWorkspaceCompanionGroupHistory() {
	v := &p.companions
	v.memberHistory = ""
	v.messages, v.rounds = nil, nil
	v.messageBefore, v.roundBefore = "", ""
	v.moreMessages, v.moreRounds = false, false
	v.roundReviews, v.roundApprovals = nil, nil
	v.terminationRound = ""
	v.historyWarning = ""
}
func (p *NativePage) selectWorkspaceCompanionGroupScope(scope uint64) {
	v := &p.companions
	v.scope = scope
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.problem = ""
	p.loadWorkspaceCompanionGroup()
}
func (p *NativePage) loadWorkspaceCompanionGroup() {
	v := &p.companions
	if v.group.ID == "" {
		return
	}
	if v.busy {
		v.groupReloadPending = true
		return
	}
	v.groupReloadPending = false
	v.busy = true
	id, scope, epoch := v.group.ID, v.scope, v.groupEpoch
	go func() {
		messages, err := p.api().Companions().MessagePage(p.ctx, hub.LocalCompanionOwner, id, scope, hub.CompanionHistoryQuery{Limit: 256})
		var rounds hub.CompanionRoundPage
		if err == nil {
			rounds, err = p.api().Companions().RoundPage(p.ctx, hub.LocalCompanionOwner, id, scope, hub.CompanionHistoryQuery{Limit: 32})
		}
		historyWarning := ""
		if errors.Is(err, engine.ErrUnsupported) {
			// The same provider's original bounded observation remains available for
			// owner-bound Stop/review. It must never claim complete historical access.
			messages = hub.CompanionMessagePage{}
			rounds = hub.CompanionRoundPage{}
			messages.Messages, err = p.api().Companions().Messages(p.ctx, hub.LocalCompanionOwner, id, scope, 256)
			if err == nil {
				rounds.Rounds, err = p.api().Companions().Rounds(p.ctx, hub.LocalCompanionOwner, id, scope, 32)
			}
			historyWarning = "当前存储仅提供最近 256 条消息 / 32 轮；不支持加载更早历史"
		}
		reviews := make(map[string]product.CompanionRoundReview)
		if err == nil {
			for _, r := range rounds.Rounds {
				if companionRoundUnresolved(r.Status) {
					review, e := p.api().ReviewCompanionRound(p.ctx, hub.LocalCompanionOwner, r.ID)
					if e != nil {
						err = e
						break
					}
					reviews[r.ID] = review
				}
			}
		}
		p.finishCompanionWork(func() {
			// A completed operation needs a read started after its real owner
			// returned. An earlier observer snapshot cannot satisfy that refresh.
			if v.groupReloadPending {
				p.loadWorkspaceCompanionGroup()
				return
			}
			if v.group.ID != id || v.scope != scope || v.groupEpoch != epoch {
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.messages, v.rounds = messages.Messages, rounds.Rounds
			v.messageBefore, v.moreMessages = messages.NextBefore, messages.HasMore
			v.roundBefore, v.moreRounds = rounds.NextBefore, rounds.HasMore
			v.roundReviews = reviews
			v.historyWarning = historyWarning
			v.problem = ""
		})
	}()
}
func (p *NativePage) newWorkspaceCompanion() {
	v := &p.companions
	v.group, v.groupDraft = hub.CompanionGroup{}, hub.CompanionGroup{}
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.kind = "profile"
	v.selected = ""
	v.editor = "profile"
	v.profile = hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Target: p.api().DefaultTarget(), Enabled: true, PermissionPolicy: hub.PermissionAsk}
	v.conversation = hub.CompanionConversation{}
	v.problem = ""
	v.deleteConfirm = false
	v.knowledge.reset()
	v.experience.open = false
}
func (p *NativePage) newWorkspaceCompanionGroup() {
	v := &p.companions
	v.group = hub.CompanionGroup{}
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.kind = "group"
	v.selected = ""
	v.editor = "group"
	v.groupDraft = hub.CompanionGroup{OwnerID: hub.LocalCompanionOwner, Enabled: true, ReplyMode: "mentions", ReplyLimit: 3, Workspace: p.workspace}
	v.members = make(map[string]bool)
	v.mentions = make(map[string]bool)
	v.approved = false
	v.approvedProfiles = nil
	v.problem = ""
	v.deleteConfirm = false
	v.knowledge.reset()
	v.experience.open = false
}
func (p *NativePage) saveWorkspaceCompanion() {
	v := &p.companions
	if v.busy {
		return
	}
	v.busy = true
	profile, epoch := v.profile, v.groupEpoch
	go func() {
		saved, err := p.api().SaveCompanionProfile(p.ctx, profile, profile.Revision)
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.kind != "profile" || v.editor != "profile" || v.profile.ID != profile.ID {
				if err == nil {
					p.reloadWorkspaceCompanions()
				} else if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.profile = saved
			v.approved = false
			v.approvedProfiles = nil
			v.selected = saved.ID
			v.editor = ""
			v.problem = ""
			p.reloadWorkspaceCompanions()
		})
	}()
}
func (p *NativePage) saveWorkspaceCompanionGroup() {
	v := &p.companions
	if v.busy || v.editor != "group" {
		return
	}
	g, epoch := v.groupDraft, v.groupEpoch
	g.Members = nil
	for _, profile := range v.profiles {
		if v.members[profile.ID] {
			g.Members = append(g.Members, profile.ID)
		}
	}
	v.busy = true
	go func() {
		saved, err := p.api().SaveCompanionGroup(p.ctx, g, g.Revision)
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.editor != "group" || v.groupDraft.ID != g.ID {
				if err == nil {
					p.reloadWorkspaceCompanions()
				} else if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			scopeChanged := v.group.ID != saved.ID || v.group.ScopeRevision != saved.ScopeRevision
			v.group = saved
			v.groupDraft = hub.CompanionGroup{}
			v.members = nil
			v.approved = false
			v.approvedProfiles = nil
			v.mentions = make(map[string]bool)
			v.selected = saved.ID
			v.editor = ""
			v.problem = ""
			if scopeChanged {
				v.scope = saved.ScopeRevision
				v.groupEpoch++
				p.clearWorkspaceCompanionGroupHistory()
				v.groupReloadPending = true
			}
			p.reloadWorkspaceCompanions()
		})
	}()
}
func (p *NativePage) openWorkspaceCompanionChat() {
	v := &p.companions
	if v.busy {
		return
	}
	v.busy = true
	id, approved, epoch, generation := v.profile.ID, v.approved, v.groupEpoch, p.generation
	go func() {
		conversation, err := p.api().OpenCompanion(p.ctx, hub.LocalCompanionOwner, id, approved)
		p.finishCompanionWork(func() {
			if v.profile.ID != id || v.kind != "profile" || v.groupEpoch != epoch {
				if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.conversation = conversation
			if p.pane != "companions" || p.generation != generation {
				return
			}
			p.selectSession(conversation.SessionID)
			p.pane = "companions"
		})
	}()
}
func (p *NativePage) sendWorkspaceCompanion() {
	v := &p.companions
	if v.busy || v.conversation.SessionID == "" {
		return
	}
	v.busy = true
	id, prompt, approved := v.profile.ID, v.prompt, v.approved
	snapshots := append([]hub.CompanionProfile(nil), v.approvedProfiles...)
	go func() {
		_, err := p.api().SubmitCompanion(context.Background(), hub.LocalCompanionOwner, id, prompt, approved, snapshots...)
		p.finishCompanionWork(func() {
			if err != nil {
				v.problem = err.Error()
				return
			}
			if v.profile.ID == id && v.prompt == prompt {
				v.prompt = ""
			}
			v.problem = ""
			p.poll()
		})
	}()
}
func (p *NativePage) runWorkspaceCompanionGroup() {
	v := &p.companions
	if v.busy || v.running {
		return
	}
	g, prompt, approved := v.group, v.prompt, v.approved
	snapshots := append([]hub.CompanionProfile(nil), v.approvedProfiles...)
	var members []string
	if g.ReplyMode == "mentions" {
		for _, id := range g.Members {
			if v.mentions[id] {
				members = append(members, id)
			}
		}
	}
	v.running = true
	v.problem = ""
	go func() {
		_, err := p.api().RunCompanionGroup(context.Background(), hub.LocalCompanionOwner, g.ID, g.Revision, prompt, members, approved, snapshots...)
		p.dispatch(func() {
			v.running = false
			v.stopping = false
			if v.group.ID != g.ID {
				return
			}
			if err != nil {
				v.problem = err.Error()
			} else if v.prompt == prompt {
				v.prompt = ""
			}
			p.loadWorkspaceCompanionGroup()
		})
	}()
}
func (p *NativePage) stopWorkspaceCompanionGroup() {
	v := &p.companions
	if v.stopping {
		return
	}
	var target hub.CompanionRound
	for _, r := range v.rounds {
		if companionRoundUnresolved(r.Status) && r.OperationID != "" {
			target = r
			break
		}
	}
	if target.ID == "" {
		p.loadWorkspaceCompanionGroup()
		return
	}
	v.stopping = true
	go func() {
		err := p.api().StopCompanionGroup(context.Background(), hub.LocalCompanionOwner, target.GroupID, target.ID, target.Revision, target.OperationID)
		p.dispatch(func() {
			v.stopping = false
			if err != nil {
				v.problem = err.Error()
			}
			p.loadWorkspaceCompanionGroup()
		})
	}()
}

func (p *NativePage) workspaceCompanionGroupRunning() bool {
	if p.companions.running {
		return true
	}
	for _, r := range p.companions.rounds {
		if companionRoundUnresolved(r.Status) {
			return true
		}
	}
	return false
}
func (p *NativePage) editWorkspaceCompanionGroup() {
	v := &p.companions
	v.editor = "group"
	v.groupDraft = v.group
	v.groupDraft.Members = append([]string(nil), v.group.Members...)
	v.members = make(map[string]bool)
	for _, id := range v.group.Members {
		v.members[id] = true
	}
}
func (p *NativePage) cancelWorkspaceCompanionGroup() {
	v := &p.companions
	v.groupDraft = hub.CompanionGroup{}
	v.members = nil
	v.editor = ""
	v.problem = ""
}
func (p *NativePage) deleteWorkspaceCompanion() {
	v := &p.companions
	if v.busy {
		return
	}
	v.busy = true
	kind, id, epoch := v.kind, v.selected, v.groupEpoch
	profile, group := v.profile, v.group
	go func() {
		var err error
		if kind == "profile" {
			err = p.api().Companions().Delete(p.ctx, hub.LocalCompanionOwner, id, profile.Revision)
		} else {
			err = p.api().Companions().DeleteGroup(p.ctx, hub.LocalCompanionOwner, id, group.Revision)
		}
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.kind != kind || v.selected != id {
				if err == nil {
					p.reloadWorkspaceCompanions()
				} else if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.selected = ""
			v.editor = ""
			v.deleteConfirm = false
			p.reloadWorkspaceCompanions()
		})
	}()
}
func (p *NativePage) toggleWorkspaceCompanion() {
	v := &p.companions
	if v.busy {
		return
	}
	v.busy = true
	kind, id, epoch := v.kind, v.selected, v.groupEpoch
	profile, group := v.profile, v.group
	go func() {
		var err error
		if kind == "profile" {
			profile.Enabled = !profile.Enabled
			profile, err = p.api().SaveCompanionProfile(p.ctx, profile, profile.Revision)
		} else {
			group.Enabled = !group.Enabled
			group, err = p.api().SaveCompanionGroup(p.ctx, group, group.Revision)
		}
		p.finishCompanionWork(func() {
			if v.groupEpoch != epoch || v.kind != kind || v.selected != id {
				if err == nil {
					p.reloadWorkspaceCompanions()
				} else if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			if kind == "profile" {
				v.profile = profile
			} else {
				v.group = group
			}
			p.reloadWorkspaceCompanions()
		})
	}()
}

// resolvedCompanionWorkspace returns the canonical workspace already assigned
// to an agent's active private session when Profile.Workspace was left empty.
func (p *NativePage) resolvedCompanionWorkspace(profile hub.CompanionProfile, sessionID string) string {
	if strings.TrimSpace(profile.Workspace) != "" {
		return profile.Workspace
	}
	if sessionID == "" {
		return ""
	}
	if p.detail.Session.ID == sessionID && strings.TrimSpace(p.detail.Session.Workspace) != "" {
		return p.detail.Session.Workspace
	}
	for _, s := range p.sessions {
		if s.ID == sessionID && strings.TrimSpace(s.Workspace) != "" {
			return s.Workspace
		}
	}
	return ""
}

func companionInitial(name string) string {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return "?"
	}
	r := []rune(trimmed)
	return strings.ToUpper(string(r[0]))
}

func companionAgentAvatar(c *ui.Context, key, name string, size float32) ui.Element {
	pl := theme.Of(c)
	fontSize := float32(11)
	if size >= 30 {
		fontSize = 13
	}
	return ui.Box(c.Key(key)).Size(size, size).Shrink(0).Center().Radius(theme.RadiusPill).
		Background(theme.UI(pl.AccentSoft)).Children(func() {
		ui.Text(c, companionInitial(name)).FontSize(fontSize).FontWeight(theme.FontWeightStrong).TextColor(theme.UI(pl.Accent)).SingleLine()
	})
}

func companionGroupAvatar(c *ui.Context, key string, size float32) ui.Element {
	pl := theme.Of(c)
	return ui.Box(c.Key(key)).Size(size, size).Shrink(0).Center().Radius(theme.RadiusCtrl).
		Background(theme.UI(pl.Subtle)).Children(func() {
		kit.Icon(c, kiticon.Users, kit.IconProps{Small: size < 30, Tone: kit.ToneSecondary})
	})
}

func companionRoundActionButton(c *ui.Context, key string, iconName kiticon.Name, label, tip string, danger, disabled bool, onClick func()) ui.Element {
	pl := theme.Of(c)
	fill, fg := theme.UI(pl.Text), theme.UI(pl.Surface)
	if danger {
		fill, fg = theme.UI(pl.Danger), theme.UI(pl.Surface)
	}
	if disabled {
		fill, fg = theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	}
	btn := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tip).
		Size(theme.ControlHeight, theme.ControlHeight).Padding(0).Radius(theme.RadiusPill).
		AlignItems(ui.Center).Justify(ui.Center).Shrink(0).
		Background(fill).TextColor(fg).Disabled(disabled)
	btn.Children(func() {
		kit.Icon(c, iconName, kit.IconProps{Small: true}).TextColor(fg)
	})
	if onClick != nil && !disabled {
		btn.OnClick(onClick)
	}
	return btn
}

func (p *NativePage) buildWorkspaceCompanions(c *ui.Context) {
	v := &p.companions
	t := c.Theme()
	pl := theme.Of(c)
	if p.api().Companions() == nil {
		ui.Text(c, "伙伴服务不可用")
		return
	}

	workspaceMainSurface(c, "companion-surface", "Companion workspace").Children(func() {
		ui.Row(c.Key("companion-module-row")).Fill().Gap(0).Children(func() {
			// Flat 208px roster (no outer gray card block; separated by 1px hairline).
			ui.Column(c.Key("companion-roster")).Width(208).Shrink(0).FillHeight().Gap(0).Children(func() {
				// 52px Roster header.
				ui.Row(c.Key("roster-header")).FillWidth().Height(52).Padding(0, 12).Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "Bot").FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).SingleLine()
					kit.IconButton(c, kiticon.Refresh, "Refresh companions", kit.IconButtonProps{
						Key:     "companion-refresh",
						Tooltip: "刷新伙伴与群聊",
						Busy:    v.busy,
						OnClick: func() {
							p.reloadWorkspaceCompanions()
							if p.api().Teams() != nil {
								p.reloadWorkspaceBot()
							}
						},
					}).AlignSelf(ui.Center)
				})

				// Search + grouped list.
				ui.Column(c.Key("roster-body")).FillWidth().Grow(1).MinHeight(0).Padding(0, 12).Gap(10).Children(func() {
					if v.archiveProblem != "" {
						ui.Text(c, v.archiveProblem).Label("Companion archive unavailable").FontSize(11).TextColor(t.TextMuted).Wrap()
					}
					kit.Input(c, &v.query, kit.InputProps{
						Key:         "companion-search",
						Label:       "Search companions and groups",
						Placeholder: "搜索伙伴和群聊…",
						Leading:     kiticon.Search,
						OnClear:     func() { v.query = "" },
					})

					ui.Scroll(c.Key("companion-roster-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
						ui.Column(c.Key("companion-roster-list")).FillWidth().Gap(4).Children(func() {
							if p.api().Teams() != nil {
								selected := v.kind == "overview" && v.editor == ""
								bg := theme.UI(pl.Transparent)
								fg := t.Text
								weight := theme.FontWeightRegular
								if selected {
									bg = theme.UI(pl.AccentSoft)
									fg = theme.UI(pl.Accent)
									weight = theme.FontWeightStrong
								}
								pendingCount := len(p.botState().overview.PendingInteractions)
								overviewRow := ui.ButtonBase(c.Key("bot-overview-nav")).Label("总控台").
									FillWidth().Padding(5, 8).Gap(8).Radius(theme.RadiusCtrl).
									AlignItems(ui.Center).Justify(ui.Start).Background(bg).
									Disabled(v.busy || v.running)
								overviewRow.OnClick(func() {
									v.kind = "overview"
									v.editor = ""
									v.selected = ""
									v.problem = ""
									v.experience.open = false
									v.knowledge.open = false
									p.reloadWorkspaceBot()
								})
								overviewRow.Children(func() {
									ui.Icon(c, workspaceIcon("bot")).Size(16, 16).TextColor(fg).Shrink(0)
									ui.Text(c, "总控台").FontSize(theme.FontSizeBody).FontWeight(weight).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
									if pendingCount > 0 {
										kit.Badge(c, fmt.Sprintf("%d", pendingCount), kit.BadgeProps{Tone: kit.BadgeWarning, Key: "pending"})
									}
								})
								ui.Box(c.Key("roster-overview-gap")).Height(6).FillWidth()
							}
							q := strings.ToLower(strings.TrimSpace(v.query))
							allProfiles := append(append([]hub.CompanionProfile(nil), v.profiles...), v.archive.Profiles...)
							allGroups := append(append([]hub.CompanionGroup(nil), v.groups...), v.archive.Groups...)

							ui.Text(c, "智能体").FontSize(11).TextColor(t.TextMuted).Padding(0, 4)
							for _, profile := range allProfiles {
								profile := profile
								if q != "" && !strings.Contains(strings.ToLower(profile.Name), q) {
									continue
								}
								name := profile.Name
								label := "Open companion " + profile.Name
								if profile.Deleted {
									name += " · 已删除历史"
									label = "Open archived companion " + profile.Name
								} else if !profile.Enabled {
									name += " · 已停用"
								}
								selected := v.selected == profile.ID && v.kind == "profile"
								bg := theme.UI(pl.Transparent)
								fg := t.Text
								weight := theme.FontWeightRegular
								if selected {
									bg = theme.UI(pl.AccentSoft)
									fg = theme.UI(pl.Accent)
									weight = theme.FontWeightStrong
								}
								row := ui.ButtonBase(c.Key("companion-"+profile.ID)).Label(label).
									FillWidth().Padding(4, 8).Gap(8).Radius(theme.RadiusCtrl).
									AlignItems(ui.Center).Justify(ui.Start).Background(bg).
									Disabled(v.busy || v.running)
								row.OnClick(func() { p.selectWorkspaceCompanion(profile) })
								row.Children(func() {
									companionAgentAvatar(c, "av-"+profile.ID, profile.Name, 24)
									ui.Text(c, name).FontSize(theme.FontSizeBody).FontWeight(weight).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
								})
							}

							ui.Box(c.Key("roster-section-gap")).Height(8).FillWidth()
							ui.Text(c, "群聊").FontSize(11).TextColor(t.TextMuted).Padding(0, 4)
							for _, g := range allGroups {
								g := g
								if q != "" && !strings.Contains(strings.ToLower(g.Name), q) {
									continue
								}
								name := g.Name
								label := "Open group " + g.Name
								if g.Deleted {
									name += " · 已删除历史"
									label = "Open archived group " + g.Name
								} else if !g.Enabled {
									name += " · 已停用"
								}
								selected := v.selected == g.ID && v.kind == "group"
								bg := theme.UI(pl.Transparent)
								fg := t.Text
								weight := theme.FontWeightRegular
								if selected {
									bg = theme.UI(pl.AccentSoft)
									fg = theme.UI(pl.Accent)
									weight = theme.FontWeightStrong
								}
								row := ui.ButtonBase(c.Key("group-"+g.ID)).Label(label).
									FillWidth().Padding(4, 8).Gap(8).Radius(theme.RadiusCtrl).
									AlignItems(ui.Center).Justify(ui.Start).Background(bg).
									Disabled(v.busy || v.running)
								row.OnClick(func() { p.selectWorkspaceCompanionGroup(g) })
								row.Children(func() {
									companionGroupAvatar(c, "gav-"+g.ID, 24)
									ui.Text(c, name).FontSize(theme.FontSizeBody).FontWeight(weight).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
								})
							}
							if p.companionExperienceService() {
								ui.Box(c.Key("roster-shared-gap")).Height(8).FillWidth()
								selected := v.kind == "shared" && v.experience.open
								bg := theme.UI(pl.Transparent)
								fg := t.Text
								weight := theme.FontWeightRegular
								if selected {
									bg = theme.UI(pl.AccentSoft)
									fg = theme.UI(pl.Accent)
									weight = theme.FontWeightStrong
								}
								sharedRow := ui.ButtonBase(c.Key("companion-shared-specs")).Label("公共规范").
									FillWidth().Padding(4, 8).Gap(8).Radius(theme.RadiusCtrl).
									AlignItems(ui.Center).Justify(ui.Start).Background(bg).
									Disabled(v.busy || v.running)
								sharedRow.OnClick(p.openWorkspaceSharedSpecs)
								sharedRow.Children(func() {
									kit.Icon(c, kiticon.Book, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "i"})
									ui.Text(c, "公共规范").FontSize(theme.FontSizeBody).FontWeight(weight).TextColor(fg).SingleLine().Grow(1).MinWidth(0)
								})
							}
						})
					})
				})

				// Bottom lightweight Ghost 32px actions.
				ui.Column(c.Key("roster-actions")).FillWidth().Padding(12).Gap(4).Children(func() {
					kit.Button(c, "新建智能体", kit.ButtonProps{
						Key:      "companion-new",
						Kind:     kit.Ghost,
						Icon:     kiticon.Plus,
						Disabled: v.busy || v.running,
						OnClick:  p.newWorkspaceCompanion,
					}).Label("New companion").FillWidth().Justify(ui.Start)
					kit.Button(c, "新建群聊", kit.ButtonProps{
						Key:      "group-new",
						Kind:     kit.Ghost,
						Icon:     kiticon.Users,
						Disabled: v.busy || v.running,
						OnClick:  p.newWorkspaceCompanionGroup,
					}).Label("New companion group").FillWidth().Justify(ui.Start)
				})
			})

			// 1px subtle vertical hairline divider.
			ui.Box(c.Key("companion-roster-divider")).Width(1).FillHeight().Background(t.Border.Alpha(.6))

			// Right detail / editor pane.
			ui.Column(c.Key("companion-detail")).Grow(1).MinWidth(0).FillHeight().Gap(0).Children(func() {
				if v.problem != "" {
					ui.Row(c.Key("companion-error-bar")).FillWidth().Padding(8, 16).Background(theme.UI(pl.DangerBg)).Children(func() {
						ui.Text(c, v.problem).Label("Companion operation error").FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap().FillWidth()
					})
				}
				if v.editor == "profile" {
					p.buildWorkspaceCompanionProfile(c)
					return
				}
				if v.editor == "group" {
					p.buildWorkspaceCompanionGroupEditor(c)
					return
				}
				if v.experience.open {
					p.buildWorkspaceCompanionExperience(c)
					return
				}
				if v.kind == "group" && v.knowledge.open && v.group.ID != "" {
					p.buildWorkspaceCompanionKnowledge(c)
					return
				}
				if v.kind == "overview" && p.api().Teams() != nil {
					p.buildWorkspaceBot(c)
					return
				}
				if v.selected == "" {
					ui.Column(c.Key("companion-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(8).Children(func() {
						kit.Icon(c, kiticon.Users, kit.IconProps{Tone: kit.ToneSecondary})
						ui.Text(c, "选择智能体或群聊").FontSize(workspaceFontSubtitle).TextColor(t.TextMuted)
					})
					return
				}
				p.buildWorkspaceCompanionHeader(c)
				if v.kind == "group" {
					p.buildWorkspaceCompanionGroupChat(c)
				} else {
					p.buildWorkspaceCompanionChat(c)
				}
			})
		})
	})
}

func (p *NativePage) buildWorkspaceCompanionHeader(c *ui.Context) {
	v := &p.companions
	t := c.Theme()
	pl := theme.Of(c)
	name := v.profile.Name
	enabled := v.profile.Enabled
	isGroup := v.kind == "group"
	if isGroup {
		name = v.group.Name
		enabled = v.group.Enabled
	}
	deleted := v.profile.Deleted || v.group.Deleted

	ui.Row(c.Key("companion-header")).FillWidth().Height(52).Padding(0, 16).Gap(8).AlignItems(ui.Center).Children(func() {
		if isGroup {
			companionGroupAvatar(c, "hdr-gav", 32)
		} else {
			companionAgentAvatar(c, "hdr-av", name, 32)
		}
		ui.Text(c, name).FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
		if deleted {
			workspacePluginChip(c, "hdr-deleted", "已删除历史（只读）", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
			if isGroup {
				kit.IconButton(c, kiticon.Book, "Open group knowledge", kit.IconButtonProps{
					Key:     "group-knowledge-ro",
					Tooltip: "群组知识库",
					OnClick: func() { p.openWorkspaceCompanionKnowledge("") },
				}).AlignSelf(ui.Center)
			}
		} else {
			if !enabled {
				workspacePluginChip(c, "hdr-disabled", "已停用", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
			}
			if isGroup {
				kit.IconButton(c, kiticon.Book, "Open group knowledge", kit.IconButtonProps{
					Key:     "group-knowledge",
					Tooltip: "项目知识",
					OnClick: func() { p.openWorkspaceCompanionKnowledge("") },
				}).AlignSelf(ui.Center)
				kit.IconButton(c, kiticon.Refresh, "Refresh companion group messages", kit.IconButtonProps{
					Key:     "group-refresh",
					Tooltip: "刷新群消息",
					Busy:    v.busy,
					OnClick: p.loadWorkspaceCompanionGroup,
				}).AlignSelf(ui.Center)
			} else if p.companionExperienceService() {
				kit.Button(c, "经验与总结", kit.ButtonProps{
					Key:     "companion-experience",
					Kind:    kit.Ghost,
					Icon:    kiticon.Book,
					Tooltip: "个人工作经验与总结",
					OnClick: func() { p.openWorkspaceCompanionExperience(v.profile) },
				}).Label("经验与总结")
			}
			editLabel := "配置"
			if isGroup {
				editLabel = "设置"
			}
			blocked := v.busy || p.workspaceCompanionGroupRunning()
			kit.Button(c, editLabel, kit.ButtonProps{
				Key:      "companion-edit",
				Kind:     kit.Ghost,
				Icon:     kiticon.Sliders,
				Disabled: blocked,
				OnClick: func() {
					if isGroup {
						p.editWorkspaceCompanionGroup()
					} else {
						v.editor = "profile"
					}
				},
			}).Label("Edit companion or group").AlignSelf(ui.Center)

			toggleLabel := "停用"
			if !enabled {
				toggleLabel = "启用"
			}
			kit.IconButton(c, kiticon.More, "More companion actions", kit.IconButtonProps{
				Key:      "companion-more",
				Tooltip:  "更多操作",
				Disabled: blocked,
			}).AlignSelf(ui.Center).Menu(func(m *ui.Menu) {
				if m.Item(toggleLabel).Chosen() {
					p.toggleWorkspaceCompanion()
				}
				m.Separator()
				if m.Item("删除").Chosen() {
					v.deleteConfirm = true
				}
			})
		}
	})
	ui.Box(c.Key("companion-header-divider")).FillWidth().Height(1).Background(t.Border.Alpha(.6))

	if v.deleteConfirm && !deleted {
		ui.Row(c.Key("companion-delete-confirm-bar")).FillWidth().Padding(8, 16).Gap(8).AlignItems(ui.Center).
			Background(theme.UI(pl.Subtle)).Children(func() {
			ui.Text(c, "移除名册项；已有会话和历史仍保留。").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Grow(1).Wrap()
			kit.Button(c, "确认删除", kit.ButtonProps{
				Key:      "companion-delete-confirm",
				Kind:     kit.Danger,
				Disabled: v.busy,
				OnClick:  p.deleteWorkspaceCompanion,
			}).Label("Confirm companion deletion")
			kit.Button(c, "取消", kit.ButtonProps{
				Key:     "companion-delete-cancel",
				Kind:    kit.Secondary,
				OnClick: func() { v.deleteConfirm = false },
			})
		})
		ui.Box(c.Key("companion-delete-divider")).FillWidth().Height(1).Background(t.Border.Alpha(.6))
	}
}

func (p *NativePage) buildWorkspaceCompanionProfile(c *ui.Context) {
	v := &p.companions
	t := c.Theme()

	// 52px Editor header with explicit back button.
	ui.Row(c.Key("profile-editor-header")).FillWidth().Height(52).Padding(0, 24).Gap(12).AlignItems(ui.Center).Children(func() {
		kit.IconButton(c, kiticon.ChevronLeft, "Back to companion", kit.IconButtonProps{
			Key:      "profile-back",
			Tooltip:  "返回",
			Disabled: v.busy,
			OnClick:  p.cancelWorkspaceCompanionProfile,
		}).AlignSelf(ui.Center)
		ui.Text(c, "智能体配置").FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
	})
	ui.Box(c.Key("profile-editor-header-divider")).FillWidth().Height(1).Background(t.Border.Alpha(.6))

	// Independently scrolling 680px max-width form.
	ui.Scroll(c.Key("profile-editor-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("profile-editor-viewport")).FillWidth().AlignItems(ui.Center).Padding(24).Children(func() {
			ui.Column(c.Key("profile-editor-form")).FillWidth().MaxWidth(680).Gap(24).Children(func() {
				// Identity fields.
				ui.Column(c.Key("profile-identity")).FillWidth().Gap(16).Children(func() {
					ui.Column(c.Key("profile-name-field")).FillWidth().Gap(8).Children(func() {
						ui.Text(c, "名字").FontSize(theme.FontSizeBody).TextColor(t.Text)
						workspaceControlInput(c, "companion-name", &v.profile.Name).Label("Companion name").FillWidth().Disabled(v.busy)
					})
					ui.Column(c.Key("profile-role-field")).FillWidth().Gap(8).Children(func() {
						ui.Text(c, "职责与做事方式").FontSize(theme.FontSizeBody).TextColor(t.Text)
						workspaceControlTextArea(c, "companion-role", &v.profile.Role).Label("Companion role").FillWidth().Height(96).Disabled(v.busy)
					})
				})

				// Side-by-side Model/Account & Execution Permission.
				ui.Row(c.Key("profile-route-row")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("profile-target-field")).Grow(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, "模型与账号").FontSize(theme.FontSizeBody).TextColor(t.Text)
						labels := []string{}
						targets := p.api().AvailableTargets()
						selected := ""
						for _, target := range targets {
							label := workspaceTargetLabel(target) + " · " + target.AccountSource + " · " + target.BillingRoute
							labels = append(labels, label)
							if hub.RouteKey(target) == hub.RouteKey(v.profile.Target) {
								selected = label
							}
						}
						workspaceControlSelect(c, "companion-target", &selected, labels).Label("Companion model and Agent").FillWidth().Disabled(v.busy).OnChange(func() {
							for i, label := range labels {
								if label == selected {
									v.profile.Target = targets[i]
								}
							}
						})
					})
					ui.Column(c.Key("profile-policy-field")).Grow(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, "执行权限").FontSize(theme.FontSizeBody).TextColor(t.Text)
						policy := "每次询问"
						if v.profile.PermissionPolicy == hub.PermissionAuto {
							policy = "自动批准低风险"
						}
						workspaceControlSelect(c, "companion-policy", &policy, []string{"每次询问", "自动批准低风险"}).Label("Companion permission policy").FillWidth().Disabled(v.busy).OnChange(func() {
							v.profile.PermissionPolicy = hub.PermissionAsk
							if policy == "自动批准低风险" {
								v.profile.PermissionPolicy = hub.PermissionAuto
							}
						})
					})
				})

				// Workspace field: echo resolved canonical workspace from active session when Profile.Workspace is empty.
				lockedWS := v.conversation.SessionID != ""
				resolvedWS := p.resolvedCompanionWorkspace(v.profile, v.conversation.SessionID)
				pl := theme.Of(c)
				ui.Column(c.Key("profile-workspace-field")).FillWidth().Gap(8).Children(func() {
					ui.Row(c.Key("profile-workspace-label-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "智能体文件夹").FontSize(theme.FontSizeBody).TextColor(t.Text).Grow(1)
						ui.Text(c, "首次会话建立后固定").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
					})
					if lockedWS && resolvedWS != "" {
						ui.Row(c.Key("companion-workspace")).Label("Companion workspace").
							FillWidth().Height(theme.ControlHeight).Padding(0, 10).
							Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Border(1, theme.UI(pl.Border)).
							AlignItems(ui.Center).Tooltip(resolvedWS).Children(func() {
							ui.Text(c, resolvedWS).FontSize(theme.FontSizeBody).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
						})
					} else {
						workspaceControlInput(c, "companion-workspace", &v.profile.Workspace).Label("Companion workspace").
							Placeholder("留空创建此智能体的独立文件夹").FillWidth().Disabled(v.busy || lockedWS)
					}
				})

				p.buildWorkspaceCompanionSkills(c, resolvedWS)
			})
		})
	})

	// Sticky bottom Save/Cancel bar.
	ui.Box(c.Key("profile-footer-divider")).FillWidth().Height(1).Background(t.Border.Alpha(.6))
	ui.Row(c.Key("profile-footer")).FillWidth().Justify(ui.Center).Padding(12, 24, 16).Children(func() {
		ui.Row(c.Key("profile-footer-actions")).FillWidth().MaxWidth(680).Justify(ui.End).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Button(c, "取消", kit.ButtonProps{
				Key:      "companion-cancel",
				Kind:     kit.Secondary,
				Disabled: v.busy,
				OnClick:  p.cancelWorkspaceCompanionProfile,
			}).Label("Cancel companion profile")
			kit.Button(c, "保存配置", kit.ButtonProps{
				Key:      "companion-save",
				Kind:     kit.Primary,
				Disabled: v.busy,
				OnClick:  p.saveWorkspaceCompanion,
			}).Label("Save companion profile")
		})
	})
}

func (p *NativePage) buildWorkspaceCompanionSkills(c *ui.Context, effectiveWorkspace string) {
	v := &p.companions
	t := c.Theme()
	ui.Column(c.Key("profile-skills-field")).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "Skills 来源").FontSize(theme.FontSizeBody).TextColor(t.Text)
		for i, ref := range v.profile.Skills {
			i, ref := i, ref
			ui.Row(c.Key("skill-ref-"+ref.Name)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, ref.Name+" · 固定 "+ref.SHA256[:12]).FontSize(workspaceFontCaption).Grow(1).Wrap()
				share := ref.GroupAllowed
				workspaceControlCheckbox(c, "companion-skill-share-"+ref.Name, &share, "允许在群使用").Label("Share companion Skill " + ref.Name).Disabled(v.busy).OnChange(func() { v.profile.Skills[i].GroupAllowed = share })
				workspaceControlButton(c, "companion-skill-remove-"+ref.Name, "移除", "ghost", v.busy).Label("Remove companion Skill " + ref.Name).OnClick(func() { v.profile.Skills = append(v.profile.Skills[:i], v.profile.Skills[i+1:]...) })
			})
		}
		sources := []string{}
		sourceIDs := []string{}
		for _, session := range p.sessions {
			if effectiveWorkspace != "" && session.Workspace == effectiveWorkspace {
				sources = append(sources, session.Title)
				sourceIDs = append(sourceIDs, session.ID)
			}
		}
		sourceLabel := "选择工作区中的会话"
		if len(sources) == 0 {
			sourceLabel = "没有可用的来源任务"
		}
		for i, id := range sourceIDs {
			if id == v.skillSource {
				sourceLabel = sources[i]
			}
		}
		workspaceControlSelect(c, "companion-skill-source", &sourceLabel, sources).Label("Companion Skill source session").FillWidth().Disabled(v.busy || len(sources) == 0).
			Tooltip("选择同一工作区的任务，查找已启用的项目 Skills。").OnChange(func() {
			for i, label := range sources {
				if label == sourceLabel {
					v.skillSource = sourceIDs[i]
					p.loadWorkspaceCompanionSkills()
				}
			}
		})
		for _, entry := range v.skillCatalog {
			entry := entry
			workspaceControlButton(c, "companion-skill-add-"+entry.ID, "添加 "+entry.Name, "secondary", v.busy || !entry.Available).Label("Add companion Skill " + entry.Name).OnClick(func() { p.pinWorkspaceCompanionSkill(entry.Name) })
		}
	})
}

func (p *NativePage) loadWorkspaceCompanionSkills() {
	v := &p.companions
	source := v.skillSource
	if source == "" || v.busy {
		return
	}
	v.busy = true
	go func() {
		page, err := p.api().ComposerCatalog(p.ctx, source, product.ComposerCatalogQuery{Kind: product.ComposerSkillEntry, Limit: 100})
		p.finishCompanionWork(func() {
			if err != nil {
				v.problem = err.Error()
				return
			}
			if v.skillSource == source {
				v.skillCatalog = page.Entries
			}
		})
	}()
}

func (p *NativePage) pinWorkspaceCompanionSkill(name string) {
	v := &p.companions
	if v.busy {
		return
	}
	v.busy = true
	source := v.skillSource
	go func() {
		ref, err := p.api().PinCompanionSkill(p.ctx, source, name, false)
		p.finishCompanionWork(func() {
			if err != nil {
				v.problem = err.Error()
				return
			}
			for _, old := range v.profile.Skills {
				if old.Name == ref.Name {
					return
				}
			}
			v.profile.Skills = append(v.profile.Skills, ref)
		})
	}()
}

func (p *NativePage) buildWorkspaceCompanionGroupEditor(c *ui.Context) {
	v := &p.companions
	t := c.Theme()

	// 52px Editor header with explicit back button.
	ui.Row(c.Key("group-editor-header")).FillWidth().Height(52).Padding(0, 24).Gap(12).AlignItems(ui.Center).Children(func() {
		kit.IconButton(c, kiticon.ChevronLeft, "Back to companion group", kit.IconButtonProps{
			Key:      "group-back",
			Tooltip:  "返回",
			Disabled: v.busy,
			OnClick:  p.cancelWorkspaceCompanionGroup,
		}).AlignSelf(ui.Center)
		ui.Text(c, "群设置").FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
	})
	ui.Box(c.Key("group-editor-header-divider")).FillWidth().Height(1).Background(t.Border.Alpha(.6))

	// Independently scrolling 680px max-width form.
	ui.Scroll(c.Key("group-editor-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("group-editor-viewport")).FillWidth().AlignItems(ui.Center).Padding(24).Children(func() {
			ui.Column(c.Key("group-editor-form")).FillWidth().MaxWidth(680).Gap(24).Children(func() {
				// Group name.
				ui.Column(c.Key("group-name-field")).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "群名称").FontSize(theme.FontSizeBody).TextColor(t.Text)
					workspaceControlInput(c, "companion-group-name", &v.groupDraft.Name).Label("Companion group name").FillWidth().Disabled(v.busy)
				})

				// Members compact Wrap row.
				ui.Column(c.Key("group-members-field")).FillWidth().Gap(8).Children(func() {
					ui.Row(c.Key("group-members-label-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "群成员").FontSize(theme.FontSizeBody).TextColor(t.Text).Grow(1)
						ui.Text(c, "按名册顺序发言").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
					})
					ui.Row(c.Key("group-members-wrap")).FillWidth().Gap(16).Wrap().AlignItems(ui.Center).Children(func() {
						for _, profile := range v.profiles {
							profile := profile
							selected := v.members[profile.ID]
							disabled := v.busy || (!profile.Enabled && !selected)
							workspaceControlCheckbox(c, "group-member-"+profile.ID, &selected, profile.Name).
								Label("Group member " + profile.Name).Disabled(disabled).
								OnChange(func() { v.members[profile.ID] = selected })
						}
					})
				})

				// Side-by-side Reply Mode & Reply Limit.
				ui.Row(c.Key("group-reply-row")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("group-reply-mode-field")).Grow(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, "响应方式").FontSize(theme.FontSizeBody).TextColor(t.Text)
						mode := "仅 @ 的伙伴"
						if v.groupDraft.ReplyMode == "all" {
							mode = "所有成员"
						}
						workspaceControlSelect(c, "group-reply-mode", &mode, []string{"仅 @ 的伙伴", "所有成员"}).Label("Group reply policy").FillWidth().Disabled(v.busy).OnChange(func() {
							v.groupDraft.ReplyMode = "mentions"
							if mode == "所有成员" {
								v.groupDraft.ReplyMode = "all"
							}
						})
					})
					ui.Column(c.Key("group-reply-limit-field")).Grow(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, "回复上限").FontSize(theme.FontSizeBody).TextColor(t.Text)
						limit := fmt.Sprint(v.groupDraft.ReplyLimit)
						workspaceControlSelect(c, "group-reply-limit", &limit, []string{"1", "2", "3", "4", "8", "16"}).Label("Group reply limit").FillWidth().Disabled(v.busy).OnChange(func() { fmt.Sscan(limit, &v.groupDraft.ReplyLimit) })
					})
				})

				// Group workspace field.
				ui.Column(c.Key("group-workspace-field")).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "群聊文件夹").FontSize(theme.FontSizeBody).TextColor(t.Text)
					workspace := workspaceControlInput(c, "group-workspace", &v.groupDraft.Workspace).
						Label("Group workspace").Placeholder("留空创建本群独立文件夹").FillWidth().Disabled(v.busy)
					kit.Tooltip(c, workspace, "更换成员或工作区将另开群记录，旧记录仍可查看。")
				})

				// Saved-group knowledge management entry (30).
				if v.group.ID != "" {
					ui.Row(c.Key("group-knowledge-field")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Text(c, "群组知识库").FontSize(theme.FontSizeBody).TextColor(t.Text).Grow(1)
						kit.Button(c, "管理知识库", kit.ButtonProps{
							Key:      "group-manage-knowledge",
							Kind:     kit.Secondary,
							Icon:     kiticon.Book,
							Disabled: v.busy,
							OnClick:  func() { p.openWorkspaceCompanionKnowledge("group") },
						}).Label("Manage group knowledge")
					})
				}
			})
		})
	})

	// Sticky bottom Save/Cancel bar.
	ui.Box(c.Key("group-footer-divider")).FillWidth().Height(1).Background(t.Border.Alpha(.6))
	ui.Row(c.Key("group-footer")).FillWidth().Justify(ui.Center).Padding(12, 24, 16).Children(func() {
		ui.Row(c.Key("group-footer-actions")).FillWidth().MaxWidth(680).Justify(ui.End).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Button(c, "取消", kit.ButtonProps{
				Key:      "group-cancel",
				Kind:     kit.Secondary,
				Disabled: v.busy,
				OnClick:  p.cancelWorkspaceCompanionGroup,
			}).Label("Cancel companion group")
			kit.Button(c, "保存群聊", kit.ButtonProps{
				Key:      "group-save",
				Kind:     kit.Primary,
				Disabled: v.busy,
				OnClick:  p.saveWorkspaceCompanionGroup,
			}).Label("Save companion group")
		})
	})
}

func (p *NativePage) buildWorkspaceCompanionChat(c *ui.Context) {
	v := &p.companions
	t := c.Theme()
	pl := theme.Of(c)
	id := p.selected
	executionID, _ := p.api().Turns().Active(id)

	ui.Column(c.Key("private-body")).Grow(1).MinHeight(0).FillWidth().Padding(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("private-reading-col")).Grow(1).MinHeight(0).FillWidth().MaxWidth(960).Gap(12).Children(func() {
			if v.profile.Deleted {
				if v.conversation.SessionID == "" {
					ui.Text(c, "此伙伴没有已保存的私聊记录").TextColor(t.TextMuted)
				} else if p.selected == v.conversation.SessionID {
					p.chat.BuildMessages(c)
					if p.workspaceComposerRunning() {
						kit.Button(c, "停止已有执行", kit.ButtonProps{
							Key:      "companion-stop-" + id + "-" + executionID,
							Kind:     kit.Danger,
							Icon:     kiticon.Stop,
							Disabled: executionID == "" || p.modelStopping(),
							OnClick:  func() { p.stopExecution(id, executionID) },
						}).Label("Stop companion execution")
					}
				} else {
					kit.Button(c, "查看私聊记录", kit.ButtonProps{
						Key:     "companion-observe-private",
						Kind:    kit.Secondary,
						OnClick: func() { p.selectSession(v.conversation.SessionID); p.pane = "companions" },
					})
				}
				return
			}

			if v.conversation.SessionID == "" {
				ui.Column(c.Key("private-cold-open")).FillWidth().Grow(1).Gap(12).Children(func() {
					if strings.TrimSpace(v.profile.Role) != "" {
						ui.Text(c, v.profile.Role).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Text).Wrap().FillWidth()
					}
					p.buildWorkspaceCompanionApproval(c, v.profile.Target)
					kit.Button(c, "打开会话", kit.ButtonProps{
						Key:      "companion-open-chat",
						Kind:     kit.Primary,
						Disabled: v.busy || !v.profile.Enabled || !v.approved,
						OnClick:  p.openWorkspaceCompanionChat,
					}).Label("Open companion private conversation")
				})
				return
			}

			// Transcript area (single-bot identity lives in the 52px header only).
			ui.Column(c.Key("private-transcript-wrap")).FillWidth().Grow(1).MinHeight(0).Gap(8).Children(func() {
				if p.selected == v.conversation.SessionID {
					p.buildApprovals(c)
					p.buildQuestions(c)
					p.chat.BuildMessages(c)
				} else {
					kit.Button(c, "查看私聊记录", kit.ButtonProps{
						Key:     "companion-observe-private",
						Kind:    kit.Secondary,
						OnClick: func() { p.selectSession(v.conversation.SessionID); p.pane = "companions" },
					})
				}
			})

			// Bottom Composer-matching input bar (single borderless surface, matching main chat).
			ui.Column(c.Key("private-compose-area")).FillWidth().Gap(6).Children(func() {
				p.buildWorkspaceCompanionApproval(c, v.profile.Target)
				composerBorder := theme.UI(pl.ComposerBorder).Alpha(.85)
				composerShadow := ui.RGBA(15, 23, 42, .06)
				if t.Dark {
					composerBorder = ui.RGBA(255, 255, 255, .10)
					composerShadow = ui.RGBA(0, 0, 0, .28)
				}
				ui.Column(c.Key("private-composer-card")).FillWidth().Padding(12, 14, 10, 14).Gap(6).
					Radius(theme.RadiusCard).Background(theme.UI(pl.ComposerSurface)).Border(1, composerBorder).
					Shadow(0, 2, 10, -2, composerShadow).Children(func() {
					ui.TextAreaBase(c.Key("companion-prompt"), &v.prompt).
						Label("Companion message").
						Placeholder("和"+v.profile.Name+"说说要做的事…").
						FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Text).
						Background(ui.Transparent).Padding(2, 0).FocusRing(false).
						Height(64).FillWidth().Disabled(v.busy)
					ui.Row(c.Key("private-composer-controls")).FillWidth().Justify(ui.End).AlignItems(ui.Center).Children(func() {
						if p.selected == v.conversation.SessionID && p.workspaceComposerRunning() {
							companionRoundActionButton(c, "companion-stop-"+id+"-"+executionID, kiticon.Stop,
								"Stop companion execution", "停止", true, executionID == "" || p.modelStopping(),
								func() { p.stopExecution(id, executionID) })
						} else {
							companionRoundActionButton(c, "companion-send", kiticon.ArrowUp,
								"Send companion message", "发送", false,
								v.busy || !v.approved || !v.profile.Enabled || strings.TrimSpace(v.prompt) == "",
								p.sendWorkspaceCompanion)
						}
					})
				})
			})
		})
	})
}

func (p *NativePage) buildWorkspaceCompanionApproval(c *ui.Context, target hub.Target) {
	v := &p.companions
	routeText := fmt.Sprintf("本次使用 %s · %s · %s", workspaceTargetLabel(target), target.AccountSource, target.BillingRoute)
	workspaceControlCheckbox(c, "companion-route-approved", &v.approved, routeText).
		Label("Approve companion account and billing route").
		Disabled(v.busy || v.running).
		OnChange(func() {
			v.approvedProfiles = nil
			if v.approved {
				v.approvedProfiles = []hub.CompanionProfile{v.profile}
			}
		})
}

func (p *NativePage) buildWorkspaceCompanionGroupChat(c *ui.Context) {
	v := &p.companions
	t := c.Theme()
	pl := theme.Of(c)
	running := p.workspaceCompanionGroupRunning()

	ui.Column(c.Key("group-body")).Grow(1).MinHeight(0).FillWidth().Padding(16).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("group-reading-col")).Grow(1).MinHeight(0).FillWidth().MaxWidth(960).Gap(12).Children(func() {
			// Optional scope / pagination bar when applicable.
			if v.group.ScopeRevision > 1 || v.moreMessages || v.moreRounds || v.historyWarning != "" {
				ui.Row(c.Key("group-meta-bar")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
					if v.group.ScopeRevision > 1 {
						scopes := []string{}
						current := fmt.Sprint(v.scope)
						for i := uint64(1); i <= v.group.ScopeRevision; i++ {
							scopes = append(scopes, fmt.Sprint(i))
						}
						workspaceControlSelect(c, "group-scope", &current, scopes).Label("Group history scope").Disabled(v.busy || running).OnChange(func() {
							var scope uint64
							fmt.Sscan(current, &scope)
							p.selectWorkspaceCompanionGroupScope(scope)
						})
					}
					if v.moreMessages {
						kit.Button(c, "加载更早消息", kit.ButtonProps{
							Key:      "group-older-messages",
							Kind:     kit.Secondary,
							Disabled: v.busy || running,
							OnClick:  func() { p.loadOlderWorkspaceCompanionHistory(false) },
						}).Label("Load older companion messages")
					}
					if v.moreRounds {
						kit.Button(c, "加载更早回合", kit.ButtonProps{
							Key:      "group-older-rounds",
							Kind:     kit.Secondary,
							Disabled: v.busy || running,
							OnClick:  func() { p.loadOlderWorkspaceCompanionHistory(true) },
						}).Label("Load older companion rounds")
					}
					if v.historyWarning != "" {
						ui.Text(c, v.historyWarning).Label("Companion group pagination unavailable").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
					}
				})
			}

			if v.memberHistory != "" {
				ui.Row(c.Key("group-member-history-bar")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, "成员原始记录").FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).Grow(1)
					kit.Button(c, "返回群记录", kit.ButtonProps{
						Key:     "group-member-back",
						Kind:    kit.Secondary,
						OnClick: func() { v.memberHistory = "" },
					}).Label("Back to companion group messages")
				})
				if p.selected == v.memberHistory {
					if !v.group.Deleted {
						p.buildApprovals(c)
						p.buildQuestions(c)
					}
					p.chat.BuildMessages(c)
				} else {
					ui.Text(c, "正在读取成员原始记录…").TextColor(t.TextMuted)
				}
				return
			}

			// Group transcript: user bubble right-aligned, member messages with 24px Avatar + Author name.
			ui.Scroll(c.Key("group-transcript-scroll")).Label("Companion group conversation").Grow(1).MinHeight(0).FillWidth().Children(func() {
				ui.Column(c.Key("group-transcript-list")).FillWidth().Gap(16).Children(func() {
					if len(v.messages) == 0 && v.problem == "" {
						ui.Text(c, "本群还没有消息").FontSize(workspaceFontBody).TextColor(t.TextMuted)
					}
					for _, m := range v.messages {
						m := m
						if m.CompanionID == "" {
							ui.Row(c.Key(m.ID)).FillWidth().Justify(ui.End).Children(func() {
								ui.Column(c.Key("ub-"+m.ID)).Padding(8, 12).Radius(theme.RadiusCard).Background(theme.UI(pl.Subtle)).MaxWidth(680).Children(func() {
									ui.Text(c, m.Text).FontSize(15).LineHeight(1.55).TextColor(t.Text).Wrap()
								})
							})
						} else {
							ui.Column(c.Key(m.ID)).FillWidth().Gap(6).Children(func() {
								ui.Row(c.Key("mh-"+m.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
									companionAgentAvatar(c, "mav-"+m.ID, m.Author, 24)
									ui.Text(c, m.Author).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
									if !v.group.Deleted && !running {
										kit.IconButton(c, kiticon.More, "Group message actions "+m.ID, kit.IconButtonProps{
											Key:      "msg-more-" + m.ID,
											Tooltip:  "更多操作",
											Disabled: v.knowledge.busy,
										}).AlignSelf(ui.Center).Menu(func(menu *ui.Menu) {
											if menu.Item("保存为候选").Chosen() {
												p.proposeWorkspaceCompanionKnowledgeMessage(m)
											}
										})
									}
								})
								ui.Text(c, m.Text).FontSize(15).LineHeight(1.55).TextColor(t.Text).Wrap().FillWidth()
							})
						}
					}
					if v.knowledge.notice != "" && !v.knowledge.open {
						ui.Row(c.Key("group-knowledge-inline-notice")).FillWidth().Children(func() {
							workspacePluginChip(c, "group-kn-notice", v.knowledge.notice, theme.UI(pl.SuccessBg), theme.UI(pl.Success))
						})
					}
					for _, r := range v.rounds {
						r := r
						ui.Column(c.Key("round-"+r.ID)).FillWidth().Gap(6).Children(func() {
							ui.Row(c.Key("round-meta-"+r.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, "本轮状态："+r.Status).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
								if len(r.KnowledgeCitations) > 0 {
									workspacePluginChip(c, "round-kcite-"+r.ID,
										fmt.Sprintf("已引用 %d 条群组知识", len(r.KnowledgeCitations)),
										theme.UI(pl.Subtle), theme.UI(pl.Secondary)).
										Tooltip(companionRoundKnowledgeTooltip(r))
								}
							})
							if r.Error != "" {
								ui.Text(c, r.Error).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
							}
							if !v.group.Deleted {
								p.buildWorkspaceCompanionRoundRecovery(c, r)
							}
							if len(r.Members) > 0 {
								ui.Row(c.Key("round-members-"+r.ID)).FillWidth().Gap(8).Wrap().Children(func() {
									for _, member := range r.Members {
										member := member
										kit.Button(c, companionMemberHistoryLabel(member.Profile.Name, v.group.Deleted), kit.ButtonProps{
											Key:  "group-observe-" + r.ID + member.CompanionID,
											Kind: kit.Ghost,
											OnClick: func() {
												v.memberHistory = member.SessionID
												p.selectSession(member.SessionID)
												p.pane = "companions"
											},
										}).Label("Observe group member " + member.SessionID)
									}
								})
							}
						})
					}
					if p.selected != "" && !v.group.Deleted {
						for _, r := range v.rounds {
							for _, member := range r.Members {
								if member.SessionID == p.selected {
									p.buildApprovals(c)
									p.buildQuestions(c)
								}
							}
						}
					}
				})
			})

			if v.group.Deleted {
				return
			}
			if v.scope != v.group.ScopeRevision {
				ui.Text(c, "正在查看旧成员范围；新消息仅发往当前范围。").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
				return
			}

			// Compact bottom compose area: inline member selection + route on same row, approval checkbox, Composer card.
			ui.Column(c.Key("group-compose-area")).FillWidth().Gap(4).Children(func() {
				ui.Scroll(c.Key("group-mentions-scroll")).Label("Group mention list").FillWidth().MaxHeight(136).Shrink(0).Children(func() {
					ui.Column(c.Key("group-participants-list")).FillWidth().Gap(0).Children(func() {
						for _, id := range v.group.Members {
							id := id
							var profile hub.CompanionProfile
							name := id
							for _, prof := range v.profiles {
								if prof.ID == id {
									profile = prof
									name = prof.Name
									break
								}
							}
							routeText := ""
							if profile.ID != "" {
								routeText = workspaceTargetLabel(profile.Target) + " · " + profile.Target.AccountSource + " · " + profile.Target.BillingRoute
							}
							ui.Row(c.Key("group-part-"+id)).FillWidth().MinHeight(32).Gap(8).AlignItems(ui.Center).Children(func() {
								if v.group.ReplyMode == "mentions" {
									selected := v.mentions[id]
									workspaceControlCheckbox(c, "group-mention-"+id, &selected, name).
										Label("Mention companion " + name).Tooltip(name).
										Disabled(running || v.busy).
										OnChange(func() { v.mentions[id] = selected })
								} else {
									companionAgentAvatar(c, "gpav-"+id, name, 20)
									ui.Text(c, name).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
								}
								if routeText != "" {
									ui.Text(c, routeText).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
								}
							})
						}
					})
				})

				workspaceControlCheckbox(c, "group-route-approved", &v.approved, "确认本轮伙伴的账号与计费路由").
					Label("Approve group accounts and billing routes").
					Disabled(running || v.busy).
					OnChange(func() {
						v.approvedProfiles = nil
						if v.approved {
							for _, id := range v.group.Members {
								for _, profile := range v.profiles {
									if profile.ID == id {
										v.approvedProfiles = append(v.approvedProfiles, profile)
									}
								}
							}
						}
					})

				composerBorder := theme.UI(pl.ComposerBorder).Alpha(.85)
				composerShadow := ui.RGBA(15, 23, 42, .06)
				if t.Dark {
					composerBorder = ui.RGBA(255, 255, 255, .10)
					composerShadow = ui.RGBA(0, 0, 0, .28)
				}
				ui.Column(c.Key("group-composer-card")).FillWidth().Padding(12, 14, 10, 14).Gap(6).
					Radius(theme.RadiusCard).Background(theme.UI(pl.ComposerSurface)).Border(1, composerBorder).
					Shadow(0, 2, 10, -2, composerShadow).Children(func() {
					ui.TextAreaBase(c.Key("group-prompt"), &v.prompt).
						Label("Companion group message").
						Placeholder("和本轮伙伴一起讨论…").
						FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Text).
						Background(ui.Transparent).Padding(2, 0).FocusRing(false).
						Height(64).FillWidth().Disabled(running || v.busy)
					ui.Row(c.Key("group-composer-controls")).FillWidth().Justify(ui.End).AlignItems(ui.Center).Children(func() {
						if running {
							companionRoundActionButton(c, "group-stop", kiticon.Stop,
								"Stop companion group round", "停止本轮", true, v.stopping,
								p.stopWorkspaceCompanionGroup)
						} else {
							companionRoundActionButton(c, "group-send", kiticon.ArrowUp,
								"Send companion group round", "发送", false,
								v.busy || !v.group.Enabled || !v.approved || strings.TrimSpace(v.prompt) == "",
								p.runWorkspaceCompanionGroup)
						}
					})
				})
			})
		})
	})
}

// pollWorkspaceCompanions uses the existing observer clock; Build remains a
// cold projection and this page does not own a timer or execution cancellation.
func (p *NativePage) pollWorkspaceCompanions() {
	if p.companions.kind == "group" && !p.companions.busy && p.workspaceCompanionGroupRunning() {
		p.loadWorkspaceCompanionGroup()
	}
}

// Run the latest deferred selection only after the current owner and any
// roster refresh it scheduled have both released the busy flag.
func (p *NativePage) finishCompanionWork(apply func()) {
	p.dispatch(func() {
		v := &p.companions
		v.busy = false
		apply()
		if !v.busy && v.pendingPrivateRead != nil {
			read := v.pendingPrivateRead
			v.pendingPrivateRead = nil
			read()
		}
	})
}

func (p *NativePage) loadWorkspaceCompanionPrivate(id string, generation uint64) {
	v := &p.companions
	epoch := v.groupEpoch
	if v.busy {
		v.pendingPrivateRead = func() {
			if v.groupEpoch == epoch && v.kind == "profile" && v.profile.ID == id {
				p.loadWorkspaceCompanionPrivate(id, generation)
			}
		}
		return
	}
	v.busy = true
	go func() {
		conversation, err := p.api().Companions().Conversation(p.ctx, hub.LocalCompanionOwner, id, "", 0)
		p.finishCompanionWork(func() {
			if v.profile.ID != id || v.kind != "profile" || v.groupEpoch != epoch {
				if v.groupReloadPending {
					p.loadWorkspaceCompanionGroup()
				}
				return
			}
			if err != nil {
				if !errors.Is(err, hub.ErrNotFound) {
					v.problem = err.Error()
				}
				return
			}
			v.conversation = conversation
			if p.pane != "companions" || p.generation != generation {
				return
			}
			p.selectSession(conversation.SessionID)
			p.pane = "companions"
		})
	}()
}

func (p *NativePage) cancelWorkspaceCompanionProfile() {
	v := &p.companions
	for _, saved := range v.profiles {
		if saved.ID == v.profile.ID {
			v.profile = saved
			v.profile.Skills = append([]hub.CompanionSkill(nil), saved.Skills...)
			break
		}
	}
	v.editor = ""
	v.problem = ""
}

func companionRoundUnresolved(status string) bool {
	return status == "running" || status == "waiting" || status == "interrupted" || status == "unknown"
}

func (p *NativePage) buildWorkspaceCompanionRoundRecovery(c *ui.Context, r hub.CompanionRound) {
	if !companionRoundUnresolved(r.Status) {
		return
	}
	v := &p.companions
	review := v.roundReviews[r.ID]
	ui.Text(c, fmt.Sprintf("已投递 %d / %d 位伙伴", r.NextMember, len(r.Members))).Role(ui.RoleStatus).FontSize(workspaceFontCaption).Wrap()
	for _, member := range r.Members {
		ui.Text(c, member.Profile.Name+" · 固定 "+workspaceTargetLabel(member.Profile.Target)+" · "+member.Profile.Target.AccountSource+" · "+member.Profile.Target.BillingRoute).FontSize(11).TextColor(c.Theme().TextMuted).Wrap()
	}
	if review.Wait != nil && review.Wait.Status == engine.Waiting {
		ui.Text(c, "等待伙伴检查点").Role(ui.RoleStatus).Wrap()
	}
	if r.NextMember < len(r.Members) {
		member := r.Members[r.NextMember]
		workspaceControlButton(c, "group-checkpoint-"+r.ID, "审阅原伙伴的等待 / 放弃", "secondary", v.running || v.busy).Label("Review original group checkpoint " + r.ID).OnClick(func() { p.selectSession(member.SessionID); p.setPane("waits") })
	}
	if v.roundApprovals == nil {
		v.roundApprovals = make(map[string]uint64)
	}
	approved := v.roundApprovals[r.ID] == r.Revision
	workspaceControlCheckbox(c, "group-continue-approval-"+r.ID, &approved, "确认继续此轮固定伙伴、账号与计费路由").Label("Approve saved group round " + r.ID).Disabled(v.running || v.busy).OnChange(func() {
		if approved {
			v.roundApprovals[r.ID] = r.Revision
		} else {
			delete(v.roundApprovals, r.ID)
		}
	})
	ui.Row(c).Gap(8).Children(func() {
		workspaceControlButton(c, "group-continue-"+r.ID, "继续本群回合", "primary", v.running || v.busy || !approved).Label("Continue saved group round " + r.ID).
			Tooltip("从尚未完成的伙伴继续。").OnClick(func() { p.continueWorkspaceCompanionRound(r, review) })
		workspaceControlButton(c, "group-terminate-review-"+r.ID, "终止回合…", "secondary", v.running || v.busy).Label("Review group round termination " + r.ID).OnClick(func() { v.terminationRound = r.ID })
	})
	if v.terminationRound == r.ID {
		ui.Text(c, "终止不会撤销既有副作用；未知结果保留且不重放。若仍有原检查点，先在等待面板审阅并放弃，再确认终止。").Wrap()
		workspaceControlButton(c, "group-terminate-"+r.ID, "确认终止本轮", "danger", v.running || v.busy).Label("Confirm group round termination " + r.ID).OnClick(func() { p.terminateWorkspaceCompanionRound(r) })
	}
}

func (p *NativePage) continueWorkspaceCompanionRound(r hub.CompanionRound, review product.CompanionRoundReview) {
	v := &p.companions
	if v.running || v.busy {
		return
	}
	var target *product.WaitTarget
	if review.Wait != nil && review.Wait.Status == engine.Waiting {
		target = &product.WaitTarget{BranchID: review.Wait.BranchID, TurnID: review.Wait.TurnID, Revision: review.Wait.Snapshot.Revision}
	}
	v.running = true
	go func() {
		_, err := p.api().ContinueCompanionGroup(context.Background(), hub.LocalCompanionOwner, r.ID, r.Revision, target, true)
		p.dispatch(func() {
			v.running = false
			if err != nil {
				v.problem = err.Error()
			}
			p.loadWorkspaceCompanionGroup()
		})
	}()
}

func (p *NativePage) terminateWorkspaceCompanionRound(r hub.CompanionRound) {
	v := &p.companions
	if v.busy || v.running {
		return
	}
	v.busy = true
	go func() {
		_, err := p.api().TerminateCompanionGroup(p.ctx, hub.LocalCompanionOwner, r.ID, r.Revision, true)
		p.finishCompanionWork(func() {
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.terminationRound = ""
			p.loadWorkspaceCompanionGroup()
		})
	}()
}

// Older pages are queried from storage; appending a page never claims a Turn.
func (p *NativePage) loadOlderWorkspaceCompanionHistory(rounds bool) {
	v := &p.companions
	if v.busy || v.running || v.group.ID == "" {
		return
	}
	before, more := v.messageBefore, v.moreMessages
	if rounds {
		before, more = v.roundBefore, v.moreRounds
	}
	if !more || before == "" {
		return
	}
	id, scope, epoch := v.group.ID, v.scope, v.groupEpoch
	v.busy = true
	go func() {
		var messages hub.CompanionMessagePage
		var page hub.CompanionRoundPage
		var err error
		if rounds {
			page, err = p.api().Companions().RoundPage(p.ctx, hub.LocalCompanionOwner, id, scope, hub.CompanionHistoryQuery{Before: before, Limit: 32})
		} else {
			messages, err = p.api().Companions().MessagePage(p.ctx, hub.LocalCompanionOwner, id, scope, hub.CompanionHistoryQuery{Before: before, Limit: 256})
		}
		p.finishCompanionWork(func() {
			if v.groupReloadPending {
				p.loadWorkspaceCompanionGroup()
				return
			}
			if v.group.ID != id || v.scope != scope || v.groupEpoch != epoch {
				return
			}
			if err != nil {
				v.problem = err.Error()
				return
			}
			if rounds {
				v.rounds = append(v.rounds, page.Rounds...)
				v.roundBefore, v.moreRounds = page.NextBefore, page.HasMore
			} else {
				v.messages = append(messages.Messages, v.messages...)
				v.messageBefore, v.moreMessages = messages.NextBefore, messages.HasMore
			}
			v.problem = ""
		})
	}()
}

func companionMemberHistoryLabel(name string, archived bool) string {
	if archived {
		return "查看 " + name + " 的历史"
	}
	return "查看 " + name + " 的执行 / 审批"
}
