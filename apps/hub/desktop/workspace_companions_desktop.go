//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type companionDraftKey struct {
	profile, workspace, group string
	scope                     uint64
}

type companionDraft struct {
	prompt   string
	mentions map[string]bool
}

type workspaceCompanionState struct {
	draftKey                                       companionDraftKey
	drafts                                         map[companionDraftKey]companionDraft
	groupBillingOpen                               bool
	groupDetails                                   string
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
	panel                                          workspaceCompanionPanelState
	setup                                          workspacePrimarySetupState
	privatePanel                                   workspacePrivatePanelState
	userChoseOverview                              bool
	prevKind, prevSelected                         string
	prevProfile                                    hub.CompanionProfile
	prevGroup                                      hub.CompanionGroup
}

// Keep unsent text and mentions in this window, never approval or a model
// route. Historical group scopes and different project roots are distinct.
func (v *workspaceCompanionState) switchDraft(key companionDraftKey) {
	v.approved, v.approvedProfiles = false, nil
	if v.draftKey == key {
		return
	}
	if v.draftKey != (companionDraftKey{}) && (v.prompt != "" || len(v.mentions) != 0) {
		if v.drafts == nil {
			v.drafts = make(map[companionDraftKey]companionDraft)
		}
		v.drafts[v.draftKey] = companionDraft{v.prompt, v.mentions}
	}
	d := v.drafts[key]
	delete(v.drafts, key)
	v.draftKey, v.prompt, v.mentions = key, d.prompt, d.mentions
	if key.group != "" && v.mentions == nil {
		v.mentions = make(map[string]bool)
	}
}

func (v *workspaceCompanionState) clearSubmittedPrompt(key companionDraftKey, prompt string) {
	if key == v.draftKey {
		if v.prompt == prompt {
			v.prompt = ""
		}
	} else if d, ok := v.drafts[key]; ok && d.prompt == prompt {
		d.prompt = ""
		v.drafts[key] = d
	}
}

// bindCompanionSession binds an internal companion/member session while staying
// inside the companions pane without pushing a phantom chat route onto history.
func (p *NativePage) bindCompanionSession(id string) {
	prevNav := p.router.navigating
	p.router.navigating = true
	p.selectSession(id)
	p.pane = "companions"
	p.router.history.Replace(p.currentRoute())
	p.router.navigating = prevNav
}

func (p *NativePage) stashCompanionDraftOrigin() {
	v := &p.companions
	v.prevKind, v.prevSelected = v.kind, v.selected
	v.prevProfile, v.prevGroup = v.profile, v.group
	v.switchDraft(companionDraftKey{})
}

func (p *NativePage) restoreCompanionDraftOrigin() {
	v := &p.companions
	if v.prevSelected != "" {
		kind := v.prevKind
		v.prevKind, v.prevSelected = "", ""
		if kind == "group" {
			p.selectWorkspaceCompanionGroup(v.prevGroup)
		} else {
			p.selectWorkspaceCompanion(v.prevProfile)
		}
		return
	}
	if primary, ok := primaryCoordinatorCompanion(v.profiles); ok {
		p.selectWorkspaceCompanion(primary)
		return
	}
	if len(v.profiles) > 0 {
		p.selectWorkspaceCompanion(v.profiles[0])
		return
	}
	if len(v.groups) > 0 {
		p.selectWorkspaceCompanionGroup(v.groups[0])
		return
	}
	if p.api().Teams() != nil {
		v.kind = "overview"
	}
}

// openWorkspaceBotUnified opens the single unified Alva Bot workspace containing
// the primary coordinator Bot, role partners ("智能体"), groups ("群聊"), and
// control center ("总控台").
func (p *NativePage) openWorkspaceBotUnified() {
	if p.api().Companions() == nil {
		p.openWorkspaceBot()
		return
	}
	v := &p.companions
	p.setPane("companions")
	if !v.loaded {
		if v.selected == "" && v.editor == "" {
			if p.selected != "" && p.api().Teams() != nil {
				v.kind = "overview"
			} else {
				v.kind = "setup"
				p.ensurePrimaryBotSetupDraft(false)
			}
		}
		p.reloadWorkspaceCompanions()
		if p.api().Teams() != nil {
			p.reloadWorkspaceBot()
		}
		return
	}
	if v.selected == "" && v.editor == "" && !v.userChoseOverview {
		if primary, ok := primaryCoordinatorCompanion(v.profiles); ok {
			p.selectWorkspaceCompanion(primary)
			return
		}
		if !hasActiveCompanions(v.profiles) && p.selected == "" {
			p.openPrimaryBotSetup()
			return
		}
	}
	if p.api().Teams() != nil && v.selected == "" && v.editor == "" && v.kind != "setup" {
		v.kind = "overview"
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
			if p.pane == "companions" && v.selected == "" && v.editor == "" && !v.userChoseOverview {
				if primary, ok := primaryCoordinatorCompanion(v.profiles); ok {
					if v.kind == "" || v.kind == "setup" || v.kind == "overview" {
						p.selectWorkspaceCompanion(primary)
					}
				} else if !hasActiveCompanions(v.profiles) && p.selected == "" && (v.kind == "" || v.kind == "setup") {
					p.openPrimaryBotSetup()
				} else if v.kind == "setup" && hasActiveCompanions(v.profiles) {
					if p.api().Teams() != nil {
						v.kind = "overview"
						p.reloadWorkspaceBot()
					}
				}
			}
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
	v.userChoseOverview = false
	v.memberHistory = ""
	v.selected = profile.ID
	v.editor = ""
	v.conversation = hub.CompanionConversation{}
	p.clearWorkspaceCompanionGroupHistory()
	v.problem = ""
	v.deleteConfirm = false
	v.switchDraft(companionDraftKey{profile: profile.ID, workspace: profile.Workspace})
	v.knowledge.reset()
	v.experience.open = false
	v.privatePanel.bindProfile(profile.ID)
	p.loadWorkspaceCompanionPrivate(profile.ID, p.generation)
	if v.privatePanel.open {
		p.loadWorkspacePrivatePanel()
	}
}
func (p *NativePage) selectWorkspaceCompanionGroup(group hub.CompanionGroup) {
	v := &p.companions
	group.Members = append([]string(nil), group.Members...)
	v.group = group
	v.groupDraft = hub.CompanionGroup{}
	v.groupEpoch++
	v.profile = hub.CompanionProfile{}
	v.kind = "group"
	v.userChoseOverview = false
	v.memberHistory = ""
	v.selected = group.ID
	v.problem = ""
	v.editor = ""
	v.conversation = hub.CompanionConversation{}
	p.clearWorkspaceCompanionGroupHistory()
	v.scope = group.ScopeRevision
	v.switchDraft(companionDraftKey{group: group.ID, scope: v.scope})
	v.deleteConfirm = false
	v.knowledge.reset()
	v.panel.bindGroup(group.ID)
	p.loadWorkspaceCompanionGroup()
	p.loadWorkspaceGroupPanel(false)
}
func (p *NativePage) clearWorkspaceCompanionGroupHistory() {
	v := &p.companions
	v.groupBillingOpen, v.groupDetails = false, ""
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
	v.switchDraft(companionDraftKey{group: v.group.ID, scope: scope})
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.problem = ""
	p.loadWorkspaceCompanionGroup()
}
func (p *NativePage) loadWorkspaceCompanionGroup() {
	v := &p.companions
	if v.group.ID == "" || p.api().Companions() == nil {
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
		})
	}()
}
func (p *NativePage) newWorkspaceCompanion() {
	v := &p.companions
	p.stashCompanionDraftOrigin()
	v.group, v.groupDraft = hub.CompanionGroup{}, hub.CompanionGroup{}
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.kind = "profile"
	v.selected = ""
	v.editor = "profile"
	v.profile = hub.CompanionProfile{OwnerID: hub.LocalCompanionOwner, Target: p.api().NewTaskRoute().Target, Enabled: true, PermissionPolicy: hub.PermissionAsk}
	v.conversation = hub.CompanionConversation{}
	v.problem = ""
	v.deleteConfirm = false
	v.knowledge.reset()
	v.experience.open = false
}
func (p *NativePage) newWorkspaceCompanionGroup() {
	v := &p.companions
	p.stashCompanionDraftOrigin()
	v.group = hub.CompanionGroup{}
	v.groupEpoch++
	p.clearWorkspaceCompanionGroupHistory()
	v.kind = "group"
	v.selected = ""
	v.editor = "group"
	v.groupDraft = hub.CompanionGroup{OwnerID: hub.LocalCompanionOwner, Enabled: true, ReplyMode: "mentions", ReplyLimit: 3, ContextMode: hub.CompanionContextAuto, Workspace: p.workspace}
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
	if v.profile.Enabled && !p.companionRouteReady(v.profile.Target) {
		v.problem = "请先选择可用模型"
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
			v.switchDraft(companionDraftKey{profile: saved.ID, workspace: saved.Workspace})
			v.selected = saved.ID
			v.editor = ""
			v.problem = ""
			p.reloadWorkspaceCompanions()
		})
	}()
}

// Keep the relay order in the draft. The profile roster may have a different
// order, especially for groups created by the companion tool.
func (v *workspaceCompanionState) setGroupMember(id string, selected bool) {
	if v.busy || v.editor != "group" {
		return
	}
	i := slices.Index(v.groupDraft.Members, id)
	if selected && i < 0 {
		v.groupDraft.Members = append(v.groupDraft.Members, id)
	} else if !selected && i >= 0 {
		v.groupDraft.Members = slices.Delete(v.groupDraft.Members, i, i+1)
	}
}

func (p *NativePage) saveWorkspaceCompanionGroup() {
	v := &p.companions
	if v.busy || v.editor != "group" {
		return
	}
	g, epoch := v.groupDraft, v.groupEpoch
	g.Members = slices.Clone(g.Members)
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
			v.panel.bindGroup(saved.ID)
			v.groupDraft = hub.CompanionGroup{}
			v.approved = false
			v.approvedProfiles = nil
			v.selected = saved.ID
			v.editor = ""
			v.problem = ""
			if scopeChanged {
				v.scope = saved.ScopeRevision
				v.switchDraft(companionDraftKey{group: saved.ID, scope: v.scope})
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
			// If this companion already has an opened conversation on the same
			// route, preserve prior consent so the user is not forced to tick
			// the approval checkbox every time they return to the Bot.
			if conversation.SessionID != "" && !v.profile.Deleted && v.profile.Enabled && hub.RouteKey(conversation.Profile.Target) == hub.RouteKey(v.profile.Target) {
				v.approved = true
				v.approvedProfiles = []hub.CompanionProfile{v.profile}
			}
			if p.pane != "companions" || p.generation != generation {
				return
			}
			p.bindCompanionSession(conversation.SessionID)
		})
	}()
}
func (p *NativePage) sendWorkspaceCompanion() {
	v := &p.companions
	if v.busy || v.profile.ID == "" || strings.TrimSpace(v.prompt) == "" {
		return
	}
	v.busy = true
	id, prompt, approved, epoch, generation := v.profile.ID, v.prompt, v.approved, v.groupEpoch, p.generation
	existingSession := v.conversation.SessionID
	key := v.draftKey
	snapshots := append([]hub.CompanionProfile(nil), v.approvedProfiles...)
	go func() {
		var opened hub.CompanionConversation
		var err error
		if existingSession == "" {
			opened, err = p.api().OpenCompanion(p.ctx, hub.LocalCompanionOwner, id, approved)
		}
		if err == nil {
			_, err = p.api().SubmitCompanion(context.Background(), hub.LocalCompanionOwner, id, prompt, approved, snapshots...)
		}
		p.finishCompanionWork(func() {
			if err != nil {
				if v.profile.ID == id && v.groupEpoch == epoch {
					v.problem = err.Error()
				}
				return
			}
			if opened.SessionID != "" && v.profile.ID == id && v.kind == "profile" && v.groupEpoch == epoch {
				v.conversation = opened
				if p.pane == "companions" && p.generation == generation {
					p.bindCompanionSession(opened.SessionID)
				}
			}
			v.clearSubmittedPrompt(key, prompt)
			if v.groupEpoch == epoch {
				v.problem = ""
			}
			p.poll()
			if v.privatePanel.open {
				p.loadWorkspacePrivatePanel()
			}
		})
	}()
}
func (p *NativePage) runWorkspaceCompanionGroup() {
	v := &p.companions
	if v.busy || v.running {
		return
	}
	g, prompt, approved := v.group, v.prompt, v.approved
	key := v.draftKey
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
			if err == nil {
				v.clearSubmittedPrompt(key, prompt)
			}
			if v.group.ID != g.ID || v.scope != g.ScopeRevision {
				return
			}
			if err != nil {
				v.problem = err.Error()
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
	v.groupDraft.Members = slices.Clone(v.group.Members)
}
func (p *NativePage) cancelWorkspaceCompanionGroup() {
	v := &p.companions
	wasNew := v.groupDraft.ID == "" && v.selected == ""
	v.groupDraft = hub.CompanionGroup{}
	v.editor = ""
	v.problem = ""
	if wasNew {
		p.restoreCompanionDraftOrigin()
	}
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
		Background(theme.UI(pl.Hover)).Children(func() {
		ui.Text(c, companionInitial(name)).FontSize(fontSize).FontWeight(theme.FontWeightStrong).TextColor(theme.UI(pl.Secondary)).SingleLine()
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
	kind := kit.Primary
	if danger {
		kind = kit.Danger
	}
	return kit.Button(c, label, kit.ButtonProps{
		Key: key, Icon: iconName, IconOnly: true, Kind: kind, Tooltip: tip,
		Disabled: disabled, OnClick: onClick,
	}).AlignSelf(ui.Center).Shrink(0)
}

func companionRosterRow(c *ui.Context, key, label string, selected, disabled bool) ui.Element {
	row := ui.ButtonBase(c.Key(key)).Label(label).FillWidth().Height(theme.ControlHeight).Padding(0, theme.Space2).Gap(theme.Space2).
		Radius(theme.RadiusCtrl).AlignItems(ui.Center).Justify(ui.Start).Selected(selected).Disabled(disabled)
	if selected {
		row.Background(workspacePalette(c).selection).FontWeight(theme.FontWeightStrong)
	} else if !disabled && row.Hovered() {
		row.Background(c.Theme().SurfaceHover)
	}
	return row
}

func (p *NativePage) buildWorkspaceCompanions(c *ui.Context) {
	v := &p.companions
	t := c.Theme()
	pl := theme.Of(c)
	if p.api().Companions() == nil {
		ui.Text(c, "伙伴服务不可用")
		return
	}

	ui.Column(c.Key("companion-surface")).Label("Companion workspace").Fill().Children(func() {
		ui.Row(c.Key("companion-module-row")).Fill().Gap(0).Children(func() {
			// Flat 208px roster (no outer gray card block; separated by 1px hairline).
			ui.Column(c.Key("companion-roster")).Width(208).Shrink(0).FillHeight().Gap(0).Children(func() {
				// The window already names Alva Bot. Keep search and refresh together.
				ui.Row(c.Key("roster-header")).FillWidth().Height(64).Padding(0, 12).Gap(6).AlignItems(ui.Center).Children(func() {
					kit.Input(c, &v.query, kit.InputProps{
						Key: "companion-search", Label: "Search companions and groups",
						Placeholder: "搜索伙伴或群", Leading: kiticon.Search,
						OnClear: func() { v.query = "" },
					}).Grow(1).MinWidth(0).Shrink(1)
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

				// Grouped list.
				ui.Column(c.Key("roster-body")).FillWidth().Grow(1).MinHeight(0).Padding(0, 12).Gap(10).Children(func() {
					if v.archiveProblem != "" {
						ui.Text(c, v.archiveProblem).Label("Companion archive unavailable").FontSize(11).TextColor(t.TextMuted).Wrap()
					}
					ui.Scroll(c.Key("companion-roster-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
						ui.Column(c.Key("companion-roster-list")).FillWidth().Gap(4).Children(func() {
							q := strings.ToLower(strings.TrimSpace(v.query))
							allProfiles := append(append([]hub.CompanionProfile(nil), v.profiles...), v.archive.Profiles...)
							allGroups := append(append([]hub.CompanionGroup(nil), v.groups...), v.archive.Groups...)

							// Primary coordinator Bot pinned at the top (or quick setup entry when absent).
							primaryBot, hasPrimary := primaryCoordinatorCompanion(v.profiles)
							if hasPrimary {
								if q == "" || strings.Contains(strings.ToLower(primaryBot.Name), q) {
									name := primaryBot.Name
									if !primaryBot.Enabled {
										name += " · 已停用"
									}
									selected := v.selected == primaryBot.ID && v.kind == "profile" && v.editor == ""
									row := companionRosterRow(c, "companion-"+primaryBot.ID, "Open companion "+primaryBot.Name, selected, v.busy || v.running)
									row.OnClick(func() { p.selectWorkspaceCompanion(primaryBot) })
									row.Children(func() {
										ui.Icon(c, workspaceIcon("bot")).Size(16, 16).Margin(0, 4).TextColor(t.Text).Shrink(0)
										ui.Text(c, name).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
										kit.Badge(c, "主", kit.BadgeProps{Tone: kit.BadgeAccent, Key: "primary-badge"})
									})
								}
							} else if q == "" {
								selected := v.kind == "setup" && v.editor == ""
								setupRow := companionRosterRow(c, "primary-bot-setup-nav", "创建主 Bot", selected, v.busy || v.running)
								setupRow.OnClick(p.openPrimaryBotSetup)
								setupRow.Children(func() {
									ui.Icon(c, workspaceIcon("bot")).Size(16, 16).Margin(0, 4).TextColor(t.TextMuted).Shrink(0)
									ui.Text(c, "创建主 Bot").FontSize(theme.FontSizeBody).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
								})
							}

							var otherProfiles []hub.CompanionProfile
							for _, profile := range allProfiles {
								if hasPrimary && profile.ID == primaryBot.ID {
									continue
								}
								otherProfiles = append(otherProfiles, profile)
							}
							if len(otherProfiles) > 0 {
								ui.Box(c.Key("roster-profiles-gap")).Height(6).FillWidth()
								ui.Text(c, "智能体").FontSize(12).FontWeight(500).TextColor(t.TextMuted).Padding(0, 8)
							}
							for _, profile := range otherProfiles {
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
								row := companionRosterRow(c, "companion-"+profile.ID, label, selected, v.busy || v.running)
								row.OnClick(func() { p.selectWorkspaceCompanion(profile) })
								row.Children(func() {
									companionAgentAvatar(c, "av-"+profile.ID, profile.Name, 24)
									ui.Text(c, name).FontSize(theme.FontSizeBody).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
								})
							}

							if len(allGroups) > 0 {
								ui.Box(c.Key("roster-section-gap")).Height(8).FillWidth()
								ui.Text(c, "群聊").FontSize(12).FontWeight(500).TextColor(t.TextMuted).Padding(0, 8)
							}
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
								row := companionRosterRow(c, "group-"+g.ID, label, selected, v.busy || v.running)
								row.OnClick(func() { p.selectWorkspaceCompanionGroup(g) })
								row.Children(func() {
									companionGroupAvatar(c, "gav-"+g.ID, 24)
									ui.Text(c, name).FontSize(theme.FontSizeBody).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
								})
							}

							if p.api().Teams() != nil || p.companionExperienceService() || p.botTriggersAvailable() {
								ui.Box(c.Key("roster-tools-sep")).Height(1).FillWidth().Margin(8, 4, 6, 4).Background(t.Border.Alpha(.5))
							}
							if p.api().Teams() != nil {
								selected := v.kind == "overview" && v.editor == ""
								pendingCount := len(p.botState().overview.PendingInteractions)
								overviewRow := companionRosterRow(c, "bot-overview-nav", "总控台", selected, v.busy || v.running)
								overviewRow.OnClick(func() {
									v.kind = "overview"
									v.userChoseOverview = true
									v.editor = ""
									v.selected = ""
									v.problem = ""
									v.experience.open = false
									v.knowledge.open = false
									p.reloadWorkspaceBot()
								})
								overviewRow.Children(func() {
									kit.Icon(c, kiticon.Sliders, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "i"}).Margin(0, 5)
									ui.Text(c, "总控台").FontSize(theme.FontSizeBody).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
									if pendingCount > 0 {
										kit.Badge(c, fmt.Sprintf("%d", pendingCount), kit.BadgeProps{Tone: kit.BadgeWarning, Key: "pending"})
									}
								})
							}
							if p.companionExperienceService() {
								selected := v.kind == "shared" && v.experience.open
								sharedRow := companionRosterRow(c, "companion-shared-specs", "公共规范", selected, v.busy || v.running)
								sharedRow.OnClick(p.openWorkspaceSharedSpecs)
								sharedRow.Children(func() {
									kit.Icon(c, kiticon.Book, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "i"}).Margin(0, 5)
									ui.Text(c, "公共规范").FontSize(theme.FontSizeBody).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
								})
							}
							if p.botTriggersAvailable() {
								selected := v.kind == "triggers"
								trigRow := companionRosterRow(c, "bot-triggers-nav", "触发器", selected, v.busy || v.running)
								trigRow.OnClick(p.openWorkspaceBotTriggers)
								trigRow.Children(func() {
									kit.Icon(c, kiticon.Clock, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "i"}).Margin(0, 5)
									ui.Text(c, "触发器").FontSize(theme.FontSizeBody).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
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
				if v.kind == "triggers" && p.botTriggersAvailable() {
					p.buildWorkspaceBotTriggers(c)
					return
				}
				if v.kind == "setup" {
					p.buildWorkspacePrimaryBotSetup(c)
					return
				}
				if v.kind == "overview" && p.api().Teams() != nil {
					p.buildWorkspaceBot(c)
					return
				}
				if v.selected == "" {
					p.buildWorkspacePrimaryBotSetup(c)
					return
				}
				p.buildWorkspaceCompanionHeader(c)
				if v.kind == "group" {
					p.buildWorkspaceCompanionGroupChat(c)
				} else {
					p.buildWorkspaceCompanionChat(c)
				}
			})

			// Right-side collapsible panel: 待办 & GitHub for groups, 协作 & 待办 for private Bot chats.
			viewportWidth, _ := c.Size()
			if p.workspaceGroupPanelVisible(viewportWidth) {
				p.buildWorkspaceGroupRightPanel(c)
			} else if p.workspacePrivatePanelVisible() {
				p.buildWorkspacePrivateRightPanel(c)
			}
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

	ui.Row(c.Key("companion-header")).FillWidth().Height(64).Padding(0, 20).Gap(8).AlignItems(ui.Center).Children(func() {
		if isGroup {
			companionGroupAvatar(c, "hdr-gav", 32)
		} else {
			companionAgentAvatar(c, "hdr-av", name, 32)
		}
		ui.Text(c, name).FontSize(18).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0).Tooltip(name)
		if isGroup && v.group.ScopeRevision > 1 {
			var scopes []kit.Option[uint64]
			for i := uint64(1); i <= v.group.ScopeRevision; i++ {
				scopes = append(scopes, kit.Option[uint64]{Value: i, Label: fmt.Sprintf("记录 %d", i)})
			}
			scope := v.scope
			kit.Select(c, &scope, scopes, kit.SelectProps{Key: "group-scope", Plain: true, Label: "Group history scope", PopupMaxHeight: 260, Disabled: v.busy || p.workspaceCompanionGroupRunning()}).
				Tooltip("按历史成员范围查看消息").OnChange(func() { p.selectWorkspaceCompanionGroupScope(scope) })
		}
		if deleted {
			workspacePluginChip(c, "hdr-deleted", "已删除历史（只读）", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
			if isGroup {
				if p.api().Attention() != nil || p.api().PullRequests() != nil {
					viewportWidth, _ := c.Size()
					panelShown := p.workspaceGroupPanelVisible(viewportWidth)
					kit.IconButton(c, kiticon.Panel, "Toggle group panel", kit.IconButtonProps{
						Key:     "group-panel-toggle",
						Tooltip: "群面板（待办与 GitHub）",
						OnClick: func() { p.toggleWorkspaceGroupPanelVisible(panelShown) },
					}).AlignSelf(ui.Center)
					if n := v.panel.attention.OwnerTurnCount; n > 0 && !panelShown {
						kit.Badge(c, fmt.Sprintf("%d", n), kit.BadgeProps{Tone: kit.BadgeDanger, Key: "group-panel-badge"})
					}
				}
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
				if p.api().Attention() != nil || p.api().PullRequests() != nil {
					viewportWidth, _ := c.Size()
					panelShown := p.workspaceGroupPanelVisible(viewportWidth)
					kit.IconButton(c, kiticon.Panel, "Toggle group panel", kit.IconButtonProps{
						Key:     "group-panel-toggle",
						Tooltip: "群面板（待办与 GitHub）",
						OnClick: func() { p.toggleWorkspaceGroupPanelVisible(panelShown) },
					}).AlignSelf(ui.Center)
					if n := v.panel.attention.OwnerTurnCount; n > 0 && !panelShown {
						kit.Badge(c, fmt.Sprintf("%d", n), kit.BadgeProps{Tone: kit.BadgeDanger, Key: "group-panel-badge"})
					}
				}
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
			} else {
				if p.workspacePrivatePanelAvailable() {
					kit.IconButton(c, kiticon.Panel, "Toggle bot activity panel", kit.IconButtonProps{
						Key:     "private-panel-toggle",
						Tooltip: "协作与待办",
						OnClick: p.toggleWorkspacePrivatePanel,
					}).AlignSelf(ui.Center)
					pendingN := len(p.botState().overview.PendingInteractions)
					if v.privatePanel.attention.OwnerTurnCount > pendingN {
						pendingN = v.privatePanel.attention.OwnerTurnCount
					}
					if pendingN > 0 && !v.privatePanel.open {
						kit.Badge(c, fmt.Sprintf("%d", pendingN), kit.BadgeProps{Tone: kit.BadgeDanger, Key: "private-panel-badge"})
					}
				}
				if p.companionExperienceService() {
					kit.Button(c, "经验与总结", kit.ButtonProps{
						Key:     "companion-experience",
						Kind:    kit.Ghost,
						Icon:    kiticon.Book,
						Tooltip: "个人工作经验与总结",
						OnClick: func() { p.openWorkspaceCompanionExperience(v.profile) },
					}).Label("经验与总结").AlignSelf(ui.Center)
				}
			}
			blocked := v.busy || p.workspaceCompanionGroupRunning()
			if isGroup {
				kit.IconButton(c, kiticon.Sliders, "Edit companion or group", kit.IconButtonProps{Key: "companion-edit", Tooltip: "群设置", Disabled: blocked, OnClick: p.editWorkspaceCompanionGroup}).AlignSelf(ui.Center)
			} else {
				kit.Button(c, "配置", kit.ButtonProps{
					Key:      "companion-edit",
					Kind:     kit.Ghost,
					Icon:     kiticon.Sliders,
					Disabled: blocked,
					OnClick:  func() { v.editor = "profile" },
				}).Label("Edit companion or group").AlignSelf(ui.Center)
			}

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

const companionEditorWidth = 560
const companionEditorGutter = 36

func (p *NativePage) companionEditorHeader(c *ui.Context, group bool) {
	key, title, backLabel, cancelLabel, saveLabel, saveText := "profile", "智能体配置", "Back to companion", "Cancel companion profile", "Save companion profile", "保存配置"
	back, save := p.cancelWorkspaceCompanionProfile, p.saveWorkspaceCompanion
	if group {
		key, title, backLabel, cancelLabel, saveLabel, saveText = "group", "群设置", "Back to companion group", "Cancel companion group", "Save companion group", "保存群聊"
		back, save = p.cancelWorkspaceCompanionGroup, p.saveWorkspaceCompanionGroup
	}
	const backSlot = theme.ControlIcon + theme.Space1
	busy := p.companions.busy
	ui.Row(c.Key(key+"-editor-header")).FillWidth().Height(workspaceBotHeaderHeight).Padding(0, companionEditorGutter-backSlot).Justify(ui.Center).Children(func() {
		ui.Row(c.Key(key+"-editor-heading")).FillWidth().MaxWidth(companionEditorWidth+2*backSlot).Padding(0, backSlot, 0, 0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			kit.NavBackButton(c, kit.NavBackProps{Key: key + "-back", Label: backLabel, Tooltip: "返回 (Esc)", IconOnly: true, Disabled: busy, OnClick: back})
			kit.Text(c, title, kit.TextProps{Role: kit.RoleHeading, Strong: true, SingleLine: true}).Grow(1).MinWidth(0)
			kit.Button(c, "取消", kit.ButtonProps{Key: key + "-cancel", Kind: kit.Ghost, Disabled: busy, OnClick: back}).Label(cancelLabel)
			kit.Button(c, saveText, kit.ButtonProps{Key: key + "-save", Kind: kit.Primary, Disabled: busy || !group && p.companions.profile.Enabled && !p.companionRouteReady(p.companions.profile.Target), OnClick: save}).Label(saveLabel)
		})
	})
}

func (p *NativePage) buildWorkspaceCompanionProfile(c *ui.Context) {
	v := &p.companions
	t := c.Theme()

	p.companionEditorHeader(c, false)
	ui.Scroll(c.Key("profile-editor-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("profile-editor-viewport")).FillWidth().AlignItems(ui.Center).Padding(8, companionEditorGutter, 24).Children(func() {
			ui.Column(c.Key("profile-editor-form")).FillWidth().MaxWidth(companionEditorWidth).Gap(24).Children(func() {
				// Identity fields (with quick role presets when creating a new Bot).
				ui.Column(c.Key("profile-identity")).FillWidth().Gap(16).Children(func() {
					if v.profile.ID == "" {
						ui.Row(c.Key("profile-presets")).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
							for _, preset := range workspaceCompanionRolePresets {
								preset := preset
								kit.Button(c, preset.Label, kit.ButtonProps{
									Key:      "preset-" + preset.Key,
									Kind:     kit.Secondary,
									Disabled: v.busy,
									OnClick: func() {
										v.profile.Name = preset.Name
										v.profile.Role = preset.Role
									},
								})
							}
						})
					}
					ui.Column(c.Key("profile-name-field")).FillWidth().Gap(8).Children(func() {
						ui.Text(c, "名字").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						workspaceControlInput(c, "companion-name", &v.profile.Name).Label("Companion name").FillWidth().Disabled(v.busy)
					})
					ui.Column(c.Key("profile-role-field")).FillWidth().Gap(8).Children(func() {
						ui.Text(c, "职责与做事方式").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						workspaceControlTextArea(c, "companion-role", &v.profile.Role).Label("Companion role").FillWidth().Height(96).Disabled(v.busy)
					})
				})

				// Side-by-side Model/Account & Execution Permission.
				ui.Row(c.Key("profile-route-row")).FillWidth().Gap(16).Wrap().AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("profile-target-field")).Grow(1).MinWidth(168).Gap(8).Children(func() {
						ui.Text(c, "模型与账号").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						p.buildCompanionTargetField(c, "companion", "Companion", &v.profile.Target)
					})
					ui.Column(c.Key("profile-policy-field")).Width(146).Shrink(0).Gap(8).Children(func() {
						ui.Text(c, "审批模式").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						policy := "每次询问"
						if v.profile.PermissionPolicy == hub.PermissionAuto {
							policy = "自动审批"
						}
						workspaceControlSelect(c, "companion-policy", &policy, []string{"每次询问", "自动审批"}).Label("Companion permission policy").FillWidth().Disabled(v.busy).OnChange(func() {
							v.profile.PermissionPolicy = hub.PermissionAsk
							if policy == "自动审批" {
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
						ui.Text(c, "智能体文件夹").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted).Grow(1)
						if lockedWS {
							kit.Icon(c, kiticon.Lock, kit.IconProps{Small: true, Tone: kit.ToneSecondary}).Tooltip("首次会话建立后固定")
						}
					})
					if lockedWS && resolvedWS != "" {
						ui.Row(c.Key("companion-workspace")).Label("Companion workspace").
							FillWidth().Height(theme.ControlHeight).Padding(0, 10).
							Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).
							AlignItems(ui.Center).Tooltip(resolvedWS).Children(func() {
							ui.Text(c, resolvedWS).FontSize(theme.FontSizeBody).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
						})
					} else {
						workspaceControlInput(c, "companion-workspace", &v.profile.Workspace).Label("Companion workspace").
							Placeholder("留空创建此智能体的独立文件夹").Tooltip("首次会话建立后固定").FillWidth().Disabled(v.busy || lockedWS)
					}
				})

				p.buildWorkspaceCompanionSkills(c, resolvedWS)
			})
		})
	})

}

func (p *NativePage) buildWorkspaceCompanionSkills(c *ui.Context, effectiveWorkspace string) {
	v := &p.companions
	t := c.Theme()
	sources := []string{}
	sourceIDs := []string{}
	for _, session := range p.sessions {
		if effectiveWorkspace != "" && session.Workspace == effectiveWorkspace {
			sources = append(sources, session.Title)
			sourceIDs = append(sourceIDs, session.ID)
		}
	}
	if len(sources) == 0 && len(v.profile.Skills) == 0 {
		return
	}
	ui.Column(c.Key("profile-skills-field")).FillWidth().Gap(8).Children(func() {
		ui.Text(c, "Skills 来源").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
		for i, ref := range v.profile.Skills {
			i, ref := i, ref
			ui.Row(c.Key("skill-ref-" + ref.Name)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, ref.Name+" · 固定 "+ref.SHA256[:12]).FontSize(workspaceFontCaption).Grow(1).Wrap()
				share := ref.GroupAllowed
				workspaceControlCheckbox(c, "companion-skill-share-"+ref.Name, &share, "允许在群使用").Label("Share companion Skill " + ref.Name).Disabled(v.busy).OnChange(func() { v.profile.Skills[i].GroupAllowed = share })
				workspaceControlButton(c, "companion-skill-remove-"+ref.Name, "移除", "ghost", v.busy).Label("Remove companion Skill " + ref.Name).OnClick(func() { v.profile.Skills = append(v.profile.Skills[:i], v.profile.Skills[i+1:]...) })
			})
		}
		if len(sources) == 0 {
			return
		}
		sourceLabel := "选择工作区中的会话"

		for i, id := range sourceIDs {
			if id == v.skillSource {
				sourceLabel = sources[i]
			}
		}
		workspaceControlSelect(c, "companion-skill-source", &sourceLabel, sources).Label("Companion Skill source session").FillWidth().Disabled(v.busy).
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

var companionContextOptions = []kit.Option[hub.CompanionContextMode]{
	{Value: hub.CompanionContextAuto, Icon: kiticon.Sparkles, Label: "AI 自动", Description: "首位成员根据本轮任务选择协作方式"},
	{Value: hub.CompanionContextHistory, Icon: kiticon.Chat, Label: "群聊", Description: "共享最近的群消息"},
	{Value: hub.CompanionContextRelay, Icon: kiticon.ArrowRight, Label: "单步接力", Description: "只接收本轮上一位成员的回复"},
	{Value: hub.CompanionContextBoard, Icon: kiticon.List, Label: "共享摘要", Description: "汇集本轮已有回复的交接摘要"},
	{Value: hub.CompanionContextIndependent, Icon: kiticon.User, Label: "分别作答", Description: "不转发其他成员的回复"},
	{Value: hub.CompanionContextCritic, Icon: kiticon.Shield, Label: "双盲评审", Description: "评审只看需求与首位成员的回答（并行）"},
	{Value: hub.CompanionContextRefine, Icon: kiticon.Refresh, Label: "评审闭环", Description: "双盲评审 BLOCK 时自动打回修订（上限 2 轮）"},
	{Value: hub.CompanionContextLead, Icon: kiticon.Branch, Label: "主控汇总", Description: "首位分工，中间专员并行执行，末位汇总"},
	{Value: hub.CompanionContextTriage, Icon: kiticon.Sliders, Label: "条件分诊", Description: "首位按需路由给指定专员或直接完结"},
	{Value: hub.CompanionContextVote, Icon: kiticon.Star, Label: "并行裁决", Description: "多名成员盲答并行，末位裁判择优"},
	{Value: hub.CompanionContextHandoff, Icon: kiticon.Link, Label: "动态交棒", Description: "按需移交给下一位专员，无移交即完结"},
	{Value: hub.CompanionContextBlackboard, Icon: kiticon.Database, Label: "结构化黑板", Description: "共享事实/决策/阻塞/产物槽位而非原始聊天"},
}

func companionRoundModeLabel(r hub.CompanionRound) string {
	var base string
	if r.ContextMode == hub.CompanionContextAuto {
		switch r.SelectionSource {
		case "solo":
			base = "AI 自动 · 单人作答"
		case "model", "fallback":
			for _, option := range companionContextOptions {
				if option.Value == r.SelectedMode {
					base = "AI 自动 · " + option.Label
					if r.SelectionSource == "fallback" {
						base += "（备用）"
					}
					break
				}
			}
		default:
			base = "AI 自动 · 未选择"
		}
	}
	if r.RevisionCycle > 0 {
		suffix := fmt.Sprintf("修订 %d 轮", r.RevisionCycle)
		if base == "" {
			base = "评审闭环 · " + suffix
		} else {
			base += " · " + suffix
		}
	}
	if r.Blackboard != nil && r.Blackboard.Version > 0 {
		suffix := fmt.Sprintf("黑板 v%d", r.Blackboard.Version)
		if base == "" {
			base = "结构化黑板 · " + suffix
		} else {
			base += " · " + suffix
		}
	}
	return base
}

func (v *workspaceCompanionState) buildGroupEditorMembers(c *ui.Context) {
	render := func(id, name string, enabled bool) {
		i := slices.Index(v.groupDraft.Members, id)
		selected := i >= 0
		label, tip := name, "按勾选顺序发言。"
		if selected {
			label = fmt.Sprintf("%d. %s", i+1, name)
			tip = fmt.Sprintf("第 %d 位发言。取消后再勾选可移到末尾。", i+1)
		}
		if !enabled {
			tip = "成员不可用。取消勾选后无法重新加入。"
		}
		if v.groupDraft.ID != "" {
			tip += "更换成员或调整顺序会另开群记录。"
		}
		disabled := v.busy || (!enabled && !selected)
		member := kit.Checkbox(c, &selected, label, kit.CheckboxProps{
			Key: "group-member-" + id, Disabled: disabled,
		}).Label("Group member "+name).MaxWidth(256).Padding(0, theme.Space2, 0, 0)
		member.OnChange(func() { v.setGroupMember(id, selected) })
		kit.Tooltip(c, member, tip)
	}
	// Render speakers in the order they will be addressed, then remaining candidates.
	for _, id := range v.groupDraft.Members {
		if i := slices.IndexFunc(v.profiles, func(p hub.CompanionProfile) bool { return p.ID == id }); i >= 0 {
			profile := v.profiles[i]
			render(id, profile.Name, profile.Enabled)
			continue
		}
		name := fmt.Sprintf("原第 %d 位 · 不可用", slices.Index(v.group.Members, id)+1)
		for _, profile := range v.archive.Profiles {
			if profile.ID == id {
				name = profile.Name + " · 已删除"
				break
			}
		}
		render(id, name, false)
	}
	for _, profile := range v.profiles {
		if !slices.Contains(v.groupDraft.Members, profile.ID) {
			render(profile.ID, profile.Name, profile.Enabled)
		}
	}
}

func (p *NativePage) buildWorkspaceCompanionGroupEditor(c *ui.Context) {
	v := &p.companions
	t := c.Theme()

	p.companionEditorHeader(c, true)
	ui.Scroll(c.Key("group-editor-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("group-editor-viewport")).FillWidth().AlignItems(ui.Center).Padding(8, companionEditorGutter, 24).Children(func() {
			ui.Column(c.Key("group-editor-form")).FillWidth().MaxWidth(companionEditorWidth).Gap(theme.Space6).Children(func() {
				// Group name.
				ui.Column(c.Key("group-name-field")).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "群名称").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
					kit.Input(c, &v.groupDraft.Name, kit.InputProps{
						Key: "companion-group-name", Label: "Companion group name", Disabled: v.busy,
					})
				})

				// Members compact Wrap row.
				ui.Column(c.Key("group-members-field")).FillWidth().Gap(theme.Space1).Children(func() {
					ui.Text(c, "群成员").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
					ui.Row(c.Key("group-members-wrap")).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
						v.buildGroupEditorMembers(c)
					})
				})

				ui.Column(c.Key("group-context-field")).FillWidth().Gap(8).Children(func() {
					ui.Text(c, "协作方式").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
					mode := kit.Select(c, &v.groupDraft.ContextMode, companionContextOptions, kit.SelectProps{
						Key: "group-context-mode", Label: "选择群协作方式", Disabled: v.busy, PopupMaxHeight: 440,
					}).FillWidth()
					kit.Tooltip(c, mode, "切换方式会保留各成员的会话历史和共享规范。")
				})

				// Side-by-side Reply Mode & Reply Limit.
				ui.Row(c.Key("group-reply-row")).FillWidth().Gap(16).AlignItems(ui.Start).Children(func() {
					ui.Column(c.Key("group-reply-mode-field")).Grow(1).MinWidth(0).Gap(8).Children(func() {
						ui.Text(c, "响应方式").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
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
					ui.Column(c.Key("group-reply-limit-field")).Width(104).Shrink(0).Gap(8).Children(func() {
						ui.Text(c, "回复上限").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
						limit := fmt.Sprint(v.groupDraft.ReplyLimit)
						workspaceControlSelect(c, "group-reply-limit", &limit, []string{"1", "2", "3", "4", "8", "16"}).Label("Group reply limit").FillWidth().Disabled(v.busy).OnChange(func() { fmt.Sscan(limit, &v.groupDraft.ReplyLimit) })
					})
				})

				// Group workspace field.
				ui.Column(c.Key("group-workspace-field")).FillWidth().Gap(8).Margin(8, 0, 0, 0).Children(func() {
					ui.Text(c, "群聊文件夹").FontSize(workspaceFontBody).FontWeight(500).TextColor(t.TextMuted)
					workspace := kit.Input(c, &v.groupDraft.Workspace, kit.InputProps{
						Key: "group-workspace", Label: "Group workspace", Placeholder: "留空创建本群独立文件夹", Disabled: v.busy,
					})
					tip := "更换成员或工作区将另开群记录，旧记录仍可查看。"
					if path := strings.TrimSpace(v.groupDraft.Workspace); path != "" {
						tip = path + "\n" + tip
					}
					kit.Tooltip(c, workspace, tip)
				})

				// Saved-group knowledge management entry.
				if v.group.ID != "" {
					ui.Row(c.Key("group-knowledge-field")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {

						kit.Button(c, "管理知识库", kit.ButtonProps{
							Key:      "group-manage-knowledge",
							Kind:     kit.Ghost,
							Icon:     kiticon.Book,
							Disabled: v.busy,
							OnClick:  func() { p.openWorkspaceCompanionKnowledge("group") },
						}).Label("Manage group knowledge").Padding(0)
					})
				}
			})
		})
	})

}

func companionComposer(c *ui.Context, key string) ui.Element {
	return ui.Column(c.Key(key)).FillWidth().Radius(theme.RadiusCard).Background(c.Theme().SurfaceHover)
}

func companionComposerFocus(c *ui.Context, card, input ui.Element) {
	t := c.Theme()
	state := kit.FieldState{Focused: input.FocusVisible(), Editing: input.Focused(), HighContrast: c.Preferences().HighContrast}
	card.DrawOver(func(draw *ui.Painter, bounds ui.Rect) {
		state.DrawFrame(draw, bounds, theme.RadiusCard, t)
	})
}

func (v *workspaceCompanionState) useStarter(prompt string) {
	if v.prompt == "" {
		v.prompt = prompt
	}
}

func (p *NativePage) buildWorkspaceCompanionChat(c *ui.Context) {
	v := &p.companions
	t := c.Theme()
	id := p.selected
	executionID, _ := p.api().Turns().Active(id)

	ui.Column(c.Key("private-body")).Grow(1).MinHeight(0).FillWidth().Padding(12, 20, 20, 20).AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("private-reading-col")).Grow(1).MinHeight(0).FillWidth().MaxWidth(780).Gap(12).Children(func() {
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
							Disabled: executionID == "" || (p.modelStopping() && !p.stopRetry[id]),
							OnClick:  func() { p.stopExecution(id, executionID) },
						}).Label("Stop companion execution")
					}
				} else {
					kit.Button(c, "查看私聊记录", kit.ButtonProps{
						Key:     "companion-observe-private",
						Kind:    kit.Secondary,
						OnClick: func() { p.bindCompanionSession(v.conversation.SessionID) },
					})
				}
				return
			}

			if v.conversation.SessionID == "" {
				ui.Scroll(c.Key("private-cold-open")).FillWidth().Grow(1).MinHeight(0).Children(func() {
					ui.Column(c.Key("welcome")).FillWidth().AlignItems(ui.Center).Padding(theme.Space8, theme.Space4).Children(func() {
						ui.Column(c.Key("private-start")).FillWidth().MaxWidth(560).Gap(theme.Space4).Children(func() {
							ui.Row(c.Key("private-start-head")).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
								if isCoordinatorCompanion(v.profile) {
									ui.Box(c.Key("private-bot-glyph")).Size(34, 34).Radius(theme.RadiusCtrl).Shrink(0).
										Background(theme.UI(theme.Of(c).Subtle)).Center().Children(func() {
										ui.Icon(c, workspaceIcon("bot")).Size(18, 18).TextColor(t.Text)
									})
								}
								kit.Text(c, v.profile.Name, kit.TextProps{Role: kit.RoleHeading, Strong: true})
							})
							if summary := companionRoleSummary(v.profile); summary != "" {
								ui.Text(c, summary).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.TextMuted).Wrap().FillWidth()
							}
							prompts := []workspaceQuickPrompt{
								{Key: "exp", Label: "总结近期工作经验", Prompt: "总结近期与我职责相关的工作经验，整理为待确认草稿。"},
								{Key: "check", Label: "整理审查清单", Prompt: "根据我的职责，整理一份可直接复用的审查清单。"},
								{Key: "review", Label: "评审当前方案", Prompt: "按你的职责评审当前工作区方案，列出风险与改进点。"},
							}
							if isCoordinatorCompanion(v.profile) {
								prompts = []workspaceQuickPrompt{
									{Key: "scan", Label: "盘点工作区", Prompt: "看看这个工作区里有什么，梳理关键模块与近期风险给我。"},
									{Key: "team", Label: "拆分专职伙伴与群聊", Prompt: "帮我按当前项目拆分「研发」和「审查」两个专职伙伴，并拉一个项目群聊。"},
									{Key: "delegate", Label: "委派并行任务", Prompt: "先查看当前可用路由，再把任务拆给底层 Worker 并行处理："},
								}
							}
							if v.prompt == "" {
								buildWorkspaceQuickPrompts(c, "companion-quick-prompts", prompts, v.useStarter)
							}
						})
					})
				})
			} else {
				// Transcript area (single-bot identity lives in the header only).
				ui.Column(c.Key("private-transcript-wrap")).FillWidth().Grow(1).MinHeight(0).Gap(8).Children(func() {
					if p.selected == v.conversation.SessionID {
						p.syncToolBlocks()
						p.followTranscriptScroll()
						p.chat.BuildMessages(c)
					} else {
						kit.Button(c, "查看私聊记录", kit.ButtonProps{
							Key:     "companion-observe-private",
							Kind:    kit.Secondary,
							OnClick: func() { p.bindCompanionSession(v.conversation.SessionID) },
						})
					}
				})
			}

			// Bottom Composer-matching input bar with pinned approval prompt directly above it.
			ui.Column(c.Key("private-compose-area")).FillWidth().Gap(6).Children(func() {
				p.buildModelSwitchContextGuard(c, true)
				if v.conversation.SessionID != "" && p.selected == v.conversation.SessionID {
					if !p.buildPinnedRequests(c) {
						p.buildApprovals(c)
						p.buildQuestions(c)
					}
				}
				ready := p.companionRouteReady(v.profile.Target)
				if !ready {
					if len(p.companionTargets()) == 0 {
						p.buildAddCompanionConnection(c, "private", v.profile.Name)
					} else {
						ui.Text(c, "当前模型不可用，请重新选择").TextColor(t.Danger).FontSize(workspaceFontBody)
					}
				} else if v.conversation.SessionID == "" || !v.approved {
					p.buildWorkspaceCompanionApproval(c, v.profile.Target)
				}
				card := companionComposer(c, "private-composer-card").Padding(12, 14, 10, 14).Gap(6)
				card.Children(func() {
					input := ui.TextAreaBase(c.Key("companion-prompt"), &v.prompt).
						Label("Companion message").
						Placeholder("和"+v.profile.Name+"说说要做的事…").
						FontSize(15).LineHeight(theme.LineReading).TextColor(t.Text).
						Background(ui.Transparent).Padding(2, 0).FocusRing(false).
						Height(64).FillWidth().Disabled(v.busy)
					companionComposerFocus(c, card, input)
					ui.Row(c.Key("private-composer-controls")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
						if v.profile.Target.EngineID == "alva" && !v.profile.Deleted {
							curPolicy := v.profile.PermissionPolicy.Effective()
							policyOpts := []kit.Option[hub.PermissionPolicy]{
								{Value: hub.PermissionAsk, Icon: kiticon.Shield, Label: "每次询问"},
								{Value: hub.PermissionAuto, Icon: kiticon.Sparkles, Label: "自动审批"},
							}
							kit.Select(c, &curPolicy, policyOpts, kit.SelectProps{
								Key:      "companion-inline-policy",
								Plain:    true,
								Label:    "Companion approval policy",
								Disabled: v.busy || !v.profile.Enabled,
							}).Tooltip("切换审批模式").OnChange(func() {
								p.setWorkspaceCompanionPermission(curPolicy)
							})
						}
						if v.conversation.SessionID == "" {
							kit.Button(c, "打开会话", kit.ButtonProps{
								Key:      "companion-open-chat",
								Kind:     kit.Ghost,
								Disabled: v.busy || !ready || !v.profile.Enabled || !v.approved,
								OnClick:  p.openWorkspaceCompanionChat,
							}).Label("Open companion private conversation")
						}
						ui.Spacer(c)
						targets := p.companionTargets()
						if len(targets) > 0 && !v.profile.Deleted {
							labels := p.companionTargetOptionLabels(targets)
							curKey := hub.RouteKey(v.profile.Target)
							if !ready {
								curKey = ""
							}
							opts := make([]kit.Option[string], 0, len(targets)+1)
							foundCur := false
							for i, target := range targets {
								rk := hub.RouteKey(target)
								if rk == curKey {
									foundCur = true
								}
								opts = append(opts, kit.Option[string]{Value: rk, Label: labels[i]})
							}
							if !foundCur {
								opts = append([]kit.Option[string]{{Value: curKey, Label: "选择模型"}}, opts...)
							}
							selectedKey := curKey
							kit.Select(c, &selectedKey, opts, kit.SelectProps{
								Key:            "companion-inline-model",
								Plain:          true,
								Label:          "Companion inline model",
								PopupMaxHeight: 280,
								Disabled:       v.busy || !v.profile.Enabled,
							}).MaxWidth(240).Tooltip(companionTargetAuditTooltip(v.profile.Target)).OnChange(func() {
								for _, target := range targets {
									if hub.RouteKey(target) == selectedKey {
										p.switchWorkspaceCompanionModel(target)
										break
									}
								}
							})
						} else if routeShort := p.companionTargetShortLabel(v.profile.Target); routeShort != "" {
							ui.Text(c, routeShort).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle().MaxWidth(220).Tooltip(companionTargetAuditTooltip(v.profile.Target))
						}
						if v.conversation.SessionID != "" && p.selected == v.conversation.SessionID && p.workspaceComposerRunning() {
							companionRoundActionButton(c, "companion-stop-"+id+"-"+executionID, kiticon.Stop,
								"Stop companion execution", "停止", true, executionID == "" || (p.modelStopping() && !p.stopRetry[id]),
								func() { p.stopExecution(id, executionID) })
						} else {
							companionRoundActionButton(c, "companion-send", kiticon.ArrowUp,
								"Send companion message", "发送", false,
								v.busy || !ready || !v.approved || !v.profile.Enabled || strings.TrimSpace(v.prompt) == "",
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
	routeText := "本次使用 " + p.companionTargetShortLabel(target)
	workspaceControlCheckbox(c, "companion-route-approved", &v.approved, routeText).
		Label("Approve companion account and billing route").
		Tooltip(companionTargetAuditTooltip(target)).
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

	ui.Column(c.Key("group-body")).Grow(1).MinHeight(0).FillWidth().Padding(12, 20, 20, 20).AlignItems(ui.Center).Children(func() {
		ui.Column(c.Key("group-reading-col")).Grow(1).MinHeight(0).FillWidth().MaxWidth(780).Gap(16).Children(func() {
			// Optional scope / pagination bar when applicable.
			if v.moreMessages || v.moreRounds || v.historyWarning != "" {
				ui.Row(c.Key("group-meta-bar")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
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
					kit.NavBackButton(c, kit.NavBackProps{
						Key:     "group-member-back",
						Text:    "返回群记录",
						Label:   "Back to companion group messages",
						Tooltip: "返回群记录 (Esc)",
						OnClick: func() { v.memberHistory = "" },
					})
					ui.Box(c.Key("group-member-sep")).Size(1, 14).Background(t.Border.Alpha(0.7)).Shrink(0)
					ui.Text(c, "成员原始记录").FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).Grow(1)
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
				ui.Column(c.Key("group-transcript-list")).FillWidth().Gap(theme.Space6).Children(func() {
					if len(v.messages) == 0 && len(v.rounds) == 0 && v.problem == "" && !running {
						kit.EmptyState(c, kit.EmptyStateProps{Key: "group-empty-state", Icon: kiticon.Users, Title: "本群还没有消息", Action: func() {
							if v.prompt != "" || v.group.Deleted || v.scope != v.group.ScopeRevision {
								return
							}
							buildWorkspaceQuickPrompts(c, "group-quick-prompts", []workspaceQuickPrompt{
								{Key: "kickoff", Label: "召开首轮分工讨论", Prompt: "围绕当前项目目标，请各位按职责给出首轮分工与风险。"},
								{Key: "specs", Label: "核对已挂载公共规范", Prompt: "逐项核对本群已挂载的公共规范，指出缺失项。"},
								{Key: "kb", Label: "沉淀一条项目知识", Prompt: "把本群当前已确认的关键结论整理成一条项目知识草稿。"},
							}, v.useStarter)
						}}).Margin(36, 0, 0, 0)
					}
					for _, m := range v.messages {
						m := m
						if m.CompanionID == "" {
							ui.Row(c.Key(m.ID)).FillWidth().Justify(ui.End).Children(func() {
								ui.Column(c.Key("ub-"+m.ID)).Padding(8, 12).Radius(theme.RadiusCard).Background(theme.UI(pl.Subtle)).MaxWidth(680).Children(func() {
									ui.Text(c, m.Text).FontSize(15).LineHeight(theme.LineReading).TextColor(t.Text).Wrap()
								})
							})
						} else {
							ui.Column(c.Key(m.ID)).FillWidth().Gap(2).Children(func() {
								ui.Row(c.Key("mh-" + m.ID)).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
									companionAgentAvatar(c, "mav-"+m.ID, m.Author, 24)
									ui.Text(c, m.Author).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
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
								ui.Column(c.Key("reply-"+m.ID)).FillWidth().Padding(0, 4, 0, 34).Children(func() {
									ui.Text(c, m.Text).FontSize(15).LineHeight(theme.LineReading).TextColor(t.Text).Wrap().FillWidth()
								})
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
						ui.Column(c.Key("round-" + r.ID)).FillWidth().Gap(4).Children(func() {
							ui.Row(c.Key("round-meta-" + r.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
								status := map[string]string{"completed": "已完成", "running": "执行中", "waiting": "等待处理", "cancelled": "已取消", "interrupted": "已中断", "unknown": "待核对", "failed": "失败"}[r.Status]
								if status == "" {
									status = r.Status
								}
								if r.Status == "completed" {
									kit.Icon(c, kiticon.Check, kit.IconProps{Small: true}).TextColor(theme.UI(pl.Success))
								}
								ui.Text(c, status).FontSize(12).TextColor(t.TextMuted)
								if label := companionRoundModeLabel(r); label != "" {
									ui.Box(c).Width(1).Height(12).Background(t.Border)
									ui.Text(c, label).FontSize(12).TextColor(t.TextMuted).SingleLine()
								}
								ui.Box(c).Grow(1)
								if len(r.Members) > 0 && r.Status == "completed" && !v.group.Deleted {
									open := v.groupDetails == r.ID
									icon := kiticon.ChevronDown
									if open {
										icon = kiticon.ChevronUp
									}
									kit.Button(c, "执行详情", kit.ButtonProps{
										Key: "details-" + r.ID, Kind: kit.Ghost, TrailingIcon: icon,
										OnClick: func() {
											if open {
												v.groupDetails = ""
											} else {
												v.groupDetails = r.ID
											}
										},
									}).Label("Group round details " + r.ID).Expanded(open).AlignSelf(ui.Center)
								}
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
							if len(r.Members) > 0 && (r.Status != "completed" || v.group.Deleted || v.groupDetails == r.ID) {
								ui.Row(c.Key("round-members-" + r.ID)).FillWidth().Gap(8).Wrap().Children(func() {
									for _, member := range r.Members {
										member := member
										kit.Button(c, companionMemberHistoryLabel(member.Profile.Name, v.group.Deleted), kit.ButtonProps{
											Key:  "group-observe-" + r.ID + member.CompanionID,
											Kind: kit.Ghost,
											OnClick: func() {
												v.memberHistory = member.SessionID
												p.bindCompanionSession(member.SessionID)
											},
										}).Label("Observe group member " + member.SessionID)
									}
								})
							}
						})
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

			if p.selected != "" {
			groupPinnedOuter:
				for _, r := range v.rounds {
					for _, member := range r.Members {
						if member.SessionID == p.selected {
							if !p.buildPinnedRequests(c) {
								p.buildApprovals(c)
								p.buildQuestions(c)
							}
							break groupPinnedOuter
						}
					}
				}
			}

			p.buildWorkspaceCompanionGroupComposer(c, running)
		})
	})
}

func (p *NativePage) buildWorkspaceCompanionGroupComposer(c *ui.Context, running bool) {
	v := &p.companions
	t, pl := c.Theme(), theme.Of(c)
	blocked := running || v.busy
	profiles := make([]hub.CompanionProfile, 0, len(v.group.Members))
	recipients := make([]hub.CompanionProfile, 0, len(v.group.Members))
	for _, id := range v.group.Members {
		profile := hub.CompanionProfile{ID: id, Name: id}
		for _, item := range v.profiles {
			if item.ID == id {
				profile = item
				break
			}
		}
		profiles = append(profiles, profile)
		if v.group.ReplyMode == "all" || v.mentions[id] {
			recipients = append(recipients, profile)
		}
	}
	routeShort := func(profile hub.CompanionProfile) string {
		return p.companionTargetShortLabel(profile.Target)
	}
	routeAudit := func(profile hub.CompanionProfile) string {
		return companionTargetAuditTooltip(profile.Target)
	}
	card := companionComposer(c, "group-composer-card").Padding(10, 12).Gap(7)
	card.Children(func() {
		ui.Scroll(c.Key("group-mentions-scroll")).Label("Group mention list").FillWidth().MaxHeight(96).Shrink(0).Children(func() {
			ui.Row(c.Key("group-participants-list")).FillWidth().Gap(4).Wrap().AlignItems(ui.Center).Children(func() {
				for _, profile := range profiles {
					selected := v.mentions[profile.ID]
					if v.group.ReplyMode == "all" {
						ui.Text(c, "@"+profile.Name).FontSize(workspaceFontBody).FontWeight(500).TextColor(t.Text).Tooltip(routeAudit(profile)).SingleLine().MaxWidth(220)
						continue
					}
					item := kit.Checkbox(c, &selected, "@ "+profile.Name, kit.CheckboxProps{
						Key: "group-mention-" + profile.ID, Disabled: blocked || !profile.Enabled,
					}).Label("Mention companion "+profile.Name).Tooltip(profile.Name+" · "+routeAudit(profile)).
						Padding(0, theme.Space2).MaxWidth(244).Radius(theme.RadiusCtrl).
						OnChange(func() {
							v.mentions[profile.ID] = selected
							v.approved = false
							v.approvedProfiles = nil
						})
					if !blocked && profile.Enabled && item.Hovered() {
						item.Background(theme.UI(pl.Hover))
					}
				}
			})
		})
		input := ui.TextAreaBase(c.Key("group-prompt"), &v.prompt).Label("Companion group message").
			Placeholder("发送给本轮成员…").FontSize(15).LineHeight(workspaceReadingLineHeight).
			TextColor(t.Text).Background(ui.Transparent).Padding(2, 6, 6, 6).Border(0, ui.Transparent).FocusRing(false).
			Lines(2, 5).FillWidth().MinWidth(0).Disabled(blocked)
		companionComposerFocus(c, card, input)
		needsRepair := p.buildGroupRouteRepair(c, recipients, blocked)
		invalidRecipients := needsRepair || len(recipients) == 0 || len(recipients) > v.group.ReplyLimit
		var routes []string
		for _, profile := range recipients {
			routes = append(routes, profile.Name+" · "+routeShort(profile))
		}
		if len(routes) == 0 {
			routes = append(routes, "请先选择本轮成员")
		} else if len(recipients) > v.group.ReplyLimit {
			routes = append(routes, fmt.Sprintf("已超过 %d 位回复上限", v.group.ReplyLimit))
		}
		routeDetails := strings.Join(routes, "\n")
		if !blocked && !needsRepair && len(recipients) > 0 && strings.TrimSpace(v.prompt) != "" {
			summary := routeShort(recipients[0])
			for _, profile := range recipients[1:] {
				if routeShort(profile) != summary {
					summary = "多条模型路由"
					break
				}
			}
			if len(recipients) > 1 {
				summary = fmt.Sprintf("%d 位成员 · %s", len(recipients), summary)
			}
			ink := t.TextMuted
			if invalidRecipients {
				summary = routes[len(routes)-1]
				ink = t.Danger
			}
			ui.Text(c, summary).FontSize(12).TextColor(ink).FillWidth().Padding(0, 8).SingleLine().TruncateMiddle().Tooltip(routeDetails)
		}
		ui.Row(c.Key("group-composer-controls")).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			for _, opt := range companionContextOptions {
				if opt.Value == v.group.ContextMode {
					kit.Button(c, opt.Label, kit.ButtonProps{
						Key: "group-policy", Kind: kit.Ghost, Icon: opt.Icon, Disabled: blocked,
						Tooltip: opt.Description + "。打开群设置", OnClick: p.editWorkspaceCompanionGroup,
					}).Label("协作方式 · " + opt.Label).AlignSelf(ui.Center)
					break
				}
			}
			ui.Box(c).Grow(1).MinWidth(0)
			approval := kit.Checkbox(c, &v.approved, "确认账号与计费", kit.CheckboxProps{
				Key: "group-route-approved", Disabled: blocked || invalidRecipients,
			}).Label("Approve group accounts and billing routes").OnChange(func() {
				v.approvedProfiles = nil
				if v.approved {
					v.approvedProfiles = slices.Clone(recipients)
				}
			})
			approval.Tooltip(routeDetails)
			info := kit.IconButton(c, kiticon.ChevronDown, "Group billing details", kit.IconButtonProps{
				Key: "group-billing-info", Tooltip: "查看账号与计费路由", Selected: v.groupBillingOpen,
				OnClick: func() { v.groupBillingOpen = !v.groupBillingOpen },
			}).Expanded(v.groupBillingOpen).AlignSelf(ui.Center)
			workspaceComposerPopover(c, info, &v.groupBillingOpen, 314, func() {
				ui.Column(c).FillWidth().Gap(12).Padding(8).Children(func() {
					ui.Text(c, "账号与计费路由").FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong)
					for _, profile := range profiles {
						ui.Column(c.Key(profile.ID)).FillWidth().Gap(2).Children(func() {
							ui.Row(c).Gap(6).AlignItems(ui.Center).Children(func() {
								ui.Text(c, profile.Name).FontSize(workspaceFontBody).TextColor(t.Text).SingleLine().MinWidth(0).Shrink(1).Tooltip(profile.Name)
								if v.mentions[profile.ID] || v.group.ReplyMode == "all" {
									kit.Icon(c, kiticon.Check, kit.IconProps{Small: true, Tone: kit.ToneAccent})
								}
							})
							ui.Text(c, routeShort(profile)).FontSize(workspaceFontBody).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Tooltip(routeAudit(profile))
						})
					}
				})
			})
			if running {
				companionRoundActionButton(c, "group-stop", kiticon.Stop, "Stop companion group round", "停止本轮", true, v.stopping, p.stopWorkspaceCompanionGroup)
			} else {
				companionRoundActionButton(c, "group-send", kiticon.ArrowUp, "Send companion group round", "发送", false, v.busy || !v.group.Enabled || !v.approved || invalidRecipients || strings.TrimSpace(v.prompt) == "", p.runWorkspaceCompanionGroup)
			}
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
	companions := p.api().Companions()
	if companions == nil || id == "" {
		return
	}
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
		conversation, err := companions.Conversation(p.ctx, hub.LocalCompanionOwner, id, "", 0)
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
			// If this companion already has an opened conversation on the same
			// route, preserve prior consent so the user is not forced to tick
			// the approval checkbox every time they return to the Bot.
			if conversation.SessionID != "" && !v.profile.Deleted && v.profile.Enabled && hub.RouteKey(conversation.Profile.Target) == hub.RouteKey(v.profile.Target) {
				v.approved = true
				v.approvedProfiles = []hub.CompanionProfile{v.profile}
			}
			if p.pane != "companions" || p.generation != generation {
				return
			}
			p.bindCompanionSession(conversation.SessionID)
		})
	}()
}

func (p *NativePage) cancelWorkspaceCompanionProfile() {
	v := &p.companions
	wasNew := v.profile.ID == "" && v.selected == ""
	for _, saved := range v.profiles {
		if saved.ID == v.profile.ID {
			v.profile = saved
			v.profile.Skills = append([]hub.CompanionSkill(nil), saved.Skills...)
			break
		}
	}
	v.editor = ""
	v.problem = ""
	if wasNew {
		p.restoreCompanionDraftOrigin()
	}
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
		ui.Text(c, member.Profile.Name+" · "+p.companionTargetShortLabel(member.Profile.Target)).
			Tooltip(companionTargetAuditTooltip(member.Profile.Target)).
			FontSize(11).TextColor(c.Theme().TextMuted).Wrap()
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
