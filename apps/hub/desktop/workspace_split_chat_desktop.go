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
	"github.com/egoist/mygo/ui/markdown"
)

const (
	splitChatPanelKind   = "plugin:split-chat"
	splitChatURIPrefix   = "split-chat:"
	splitChatWindowBytes = 4 << 20
)

type workspaceSplitChatState struct {
	tabID            string
	sessionID        string
	detail           hub.Detail
	detailLoaded     bool
	window           *product.TranscriptWindow
	blocks           []product.Block
	rawRows          map[string]bool
	prompt           string
	drafts           map[string]string
	targetKey        string
	loading          bool
	polling          bool
	sending          bool
	stopping         bool
	follow           bool
	epoch            uint64
	problem          string
	companions       []hub.CompanionProfile
	companionsLoaded bool
	companionsBusy   bool
	cancel           context.CancelFunc
}

func splitChatSessionFromURI(uri string) string {
	id, ok := strings.CutPrefix(strings.TrimSpace(uri), splitChatURIPrefix)
	if !ok {
		return ""
	}
	return strings.TrimSpace(id)
}

func splitChatSessionTitle(session hub.Session) string {
	if title := strings.TrimSpace(session.Title); title != "" {
		return title
	}
	return "未命名任务"
}

func (p *NativePage) bindWorkspaceSplitChatPanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{{
			kind:  splitChatPanelKind,
			title: "分屏对话",
			icon:  kiticon.Chat,
			available: func() bool {
				return p.api().Workspace() != nil && p.api().Transcripts() != nil
			},
		}},
		views: []workspacePanelView{{
			kind:     splitChatPanelKind,
			icon:     "message-square",
			load:     p.loadSplitChatTab,
			tick:     p.tickSplitChatTab,
			build:    p.buildSplitChatPanel,
			describe: p.describeSplitChatTab,
			match:    sameWorkspacePanelKind,
			reopen: func(open *hub.WorkspaceTab, next hub.WorkspaceTab) bool {
				changed := false
				if next.URI != "" && open.URI != next.URI {
					open.URI = next.URI
					changed = true
				}
				if next.Title != "" && open.Title != next.Title {
					open.Title = next.Title
					changed = true
				}
				return changed
			},
		}},
		stop: p.stopSplitChatObserver,
		reset: func(sessionChanged bool) {
			if sessionChanged {
				p.stopSplitChatObserver()
				p.splitChat.tabID = ""
			}
		},
		forget: func(id string) {
			if p.splitChat.tabID == id {
				p.stopSplitChatObserver()
				p.splitChat.tabID = ""
			}
		},
	}
}

func (p *NativePage) stopSplitChatObserver() {
	v := &p.splitChat
	v.epoch++
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.loading, v.polling = false, false
}

func (p *NativePage) describeSplitChatTab(tab *hub.WorkspaceTab) workspacePanelTab {
	label := "分屏对话"
	if sid := splitChatSessionFromURI(tab.URI); sid != "" {
		if p.splitChat.sessionID == sid && p.splitChat.detailLoaded {
			if title := splitChatSessionTitle(p.splitChat.detail.Session); title != "" {
				label = "分屏 · " + title
			}
		} else if t := strings.TrimSpace(tab.Title); t != "" {
			label = t
		}
	}
	return workspacePanelTab{label: label, icon: "message-square", kitIcon: kiticon.Chat}
}

// openSessionInSplitChat opens an existing saved session inside the right-pane
// Split Chat tab without changing the left main conversation.
func (p *NativePage) openSessionInSplitChat(session hub.Session) {
	if session.ID == "" || p.selected == "" || p.api().WorkspaceViews() == nil {
		return
	}
	if p.pane != "" {
		p.setPane("")
	}
	title := splitChatSessionTitle(session)
	if title == "" {
		title = "分屏对话"
	} else {
		title = "分屏 · " + title
	}
	branch := p.detail.Session.ActiveBranchID
	if branch == "" {
		branch = session.ActiveBranchID
	}
	p.openWorkspaceResource(hub.WorkspaceTab{
		Kind:     splitChatPanelKind,
		Title:    title,
		URI:      splitChatURIPrefix + session.ID,
		BranchID: branch,
	})
}

func (p *NativePage) splitChatPersistTarget(tab *hub.WorkspaceTab, sessionID, title string) {
	if tab == nil {
		return
	}
	nextURI := ""
	nextTitle := "分屏对话"
	if sessionID != "" {
		nextURI = splitChatURIPrefix + sessionID
		if strings.TrimSpace(title) != "" {
			nextTitle = "分屏 · " + strings.TrimSpace(title)
		}
	}
	if tab.URI == nextURI && tab.Title == nextTitle {
		return
	}
	tab.URI = nextURI
	tab.Title = nextTitle
	p.changedWorkspaceResources()
}

func (p *NativePage) loadSplitChatTab(tab *hub.WorkspaceTab) {
	if tab == nil {
		return
	}
	v := &p.splitChat
	v.tabID = tab.ID
	targetID := splitChatSessionFromURI(tab.URI)
	if !v.companionsLoaded && !v.companionsBusy && p.api().Companions() != nil {
		p.loadSplitChatCompanions()
	}
	if targetID == "" {
		p.stopSplitChatObserver()
		v.sessionID = ""
		v.detail = hub.Detail{}
		v.detailLoaded = false
		v.window = nil
		v.blocks = nil
		v.problem = ""
		return
	}
	if v.sessionID == targetID && v.detailLoaded && v.window != nil {
		v.follow = true
		p.pollSplitChat()
		return
	}
	p.selectSplitChatSession(tab, targetID, "")
}

func (p *NativePage) selectSplitChatSession(tab *hub.WorkspaceTab, sessionID, title string) {
	v := &p.splitChat
	if v.drafts == nil {
		v.drafts = map[string]string{}
	}
	if strings.TrimSpace(v.prompt) != "" {
		v.drafts[v.sessionID] = v.prompt
	} else {
		delete(v.drafts, v.sessionID)
	}
	p.stopSplitChatObserver()
	v.sessionID = sessionID
	v.prompt = v.drafts[sessionID]
	v.detail = hub.Detail{}
	v.detailLoaded = false
	v.window = nil
	v.blocks = nil
	v.rawRows = nil
	v.problem = ""
	v.follow = true
	p.splitChatPersistTarget(tab, sessionID, title)
	if sessionID == "" {
		return
	}
	if p.api().Workspace() == nil || p.api().Transcripts() == nil {
		v.problem = "当前工作台未提供会话读取服务。"
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel = cancel
	v.loading = true
	v.epoch++
	epoch := v.epoch
	go func() {
		detail, err := p.api().Workspace().Detail(ctx, sessionID)
		var chunk product.TranscriptChunk
		if err == nil {
			chunk, err = p.api().Transcripts().Tail(ctx, sessionID)
		}
		p.dispatch(func() {
			cancel()
			if v.epoch != epoch || v.sessionID != sessionID {
				return
			}
			v.cancel = nil
			v.loading = false
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.detail = detail
			v.detailLoaded = true
			v.window = product.NewTranscriptWindow(splitChatWindowBytes)
			v.window.Reset(chunk)
			v.window.Trim(true)
			p.projectSplitChatBlocks()
			v.problem = ""
			if active := p.workspaceActiveResource(); active != nil && active.Kind == splitChatPanelKind {
				p.splitChatPersistTarget(active, sessionID, splitChatSessionTitle(detail.Session))
			}
		})
	}()
}

func (p *NativePage) tickSplitChatTab(tab *hub.WorkspaceTab) {
	if tab == nil {
		return
	}
	v := &p.splitChat
	if v.sessionID == "" || v.loading || v.polling || v.sending {
		return
	}
	if !v.follow && (!v.detailLoaded || !hub.BlocksInput(v.detail.Session.Status)) {
		return
	}
	p.pollSplitChat()
}

func (p *NativePage) pollSplitChat() {
	v := &p.splitChat
	if v.sessionID == "" || v.loading || v.polling || p.api().Workspace() == nil || p.api().Transcripts() == nil {
		return
	}
	sessionID := v.sessionID
	after := uint64(0)
	readMessages := true
	if v.window != nil {
		after = v.window.Last()
		readMessages = !v.window.MoreAfter()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel = cancel
	v.polling = true
	v.epoch++
	epoch := v.epoch
	go func() {
		detail, err := p.api().Workspace().Detail(ctx, sessionID)
		var newer product.TranscriptChunk
		if err == nil && readMessages {
			if after > 0 {
				newer, err = p.api().Transcripts().Newer(ctx, sessionID, after)
			} else {
				newer, err = p.api().Transcripts().Tail(ctx, sessionID)
			}
		}
		p.dispatch(func() {
			cancel()
			if v.epoch != epoch || v.sessionID != sessionID {
				return
			}
			v.cancel = nil
			v.polling = false
			if err != nil {
				v.problem = err.Error()
				v.follow = false
				return
			}
			prevStatus := v.detail.Session.Status
			prevLoaded := v.detailLoaded
			v.detail = detail
			v.detailLoaded = true
			if readMessages {
				if v.window == nil {
					v.window = product.NewTranscriptWindow(splitChatWindowBytes)
					v.window.Reset(newer)
				} else if after > 0 {
					v.window.ApplyNewer(newer)
				} else {
					v.window.Reset(newer)
				}
				v.window.Trim(true)
				p.projectSplitChatBlocks()
			}
			v.problem = ""
			v.follow = hub.BlocksInput(detail.Session.Status)
			if prevLoaded && prevStatus != detail.Session.Status {
				p.refreshWorkspaceNavigation()
			}
		})
	}()
}

func (p *NativePage) loadSplitChatOlder() {
	v := &p.splitChat
	if v.sessionID == "" || v.window == nil || v.loading || v.polling || !v.window.MoreBefore() || v.window.First() == 0 {
		return
	}
	sessionID, before := v.sessionID, v.window.First()
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel = cancel
	v.loading = true
	v.epoch++
	epoch := v.epoch
	go func() {
		chunk, err := p.api().Transcripts().Older(ctx, sessionID, before)
		p.dispatch(func() {
			cancel()
			if v.epoch != epoch || v.sessionID != sessionID || v.window == nil {
				return
			}
			v.cancel = nil
			v.loading = false
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.window.ApplyOlder(chunk)
			v.window.Trim(false)
			p.projectSplitChatBlocks()
		})
	}()
}

func (p *NativePage) projectSplitChatBlocks() {
	v := &p.splitChat
	if v.window == nil {
		v.blocks = nil
		return
	}
	raw := v.window.Blocks()
	out := make([]product.Block, 0, len(raw))
	for _, block := range raw {
		if block.Usage != nil {
			continue
		}
		text, shown := workspaceConversationText(block)
		if !shown {
			continue
		}
		block.Text = text
		out = append(out, block)
	}
	v.blocks = out
}

func (p *NativePage) loadSplitChatCompanions() {
	v := &p.splitChat
	if v.companionsBusy || p.api().Companions() == nil {
		return
	}
	v.companionsBusy = true
	go func() {
		profiles, err := p.api().Companions().List(p.ctx, hub.LocalCompanionOwner)
		p.dispatch(func() {
			v.companionsBusy = false
			if err != nil {
				return
			}
			var active []hub.CompanionProfile
			for _, prof := range profiles {
				if !prof.Deleted && prof.Enabled {
					active = append(active, prof)
				}
			}
			v.companions = active
			v.companionsLoaded = true
		})
	}()
}

func (p *NativePage) openCompanionInSplitChat(tab *hub.WorkspaceTab, profile hub.CompanionProfile) {
	v := &p.splitChat
	if profile.ID == "" || v.loading || v.sending || p.api().Companions() == nil {
		return
	}
	p.stopSplitChatObserver()
	v.loading = true
	v.problem = ""
	v.epoch++
	epoch := v.epoch
	go func() {
		conv, err := p.api().Companions().Conversation(p.ctx, hub.LocalCompanionOwner, profile.ID, "", 0)
		p.dispatch(func() {
			if v.epoch != epoch {
				return
			}
			v.loading = false
			if err != nil {
				if errors.Is(err, hub.ErrNotFound) {
					v.problem = fmt.Sprintf("「%s」还没有建立私聊会话，请先在 Alva Bot 中发起一次对话。", profile.Name)
					return
				}
				v.problem = err.Error()
				return
			}
			p.selectSplitChatSession(tab, conv.SessionID, profile.Name)
		})
	}()
}

func (p *NativePage) splitChatSelectedTarget() hub.Target {
	targets := p.api().AvailableTargets()
	if key := strings.TrimSpace(p.splitChat.targetKey); key != "" {
		for _, t := range targets {
			if hub.RouteKey(t) == key {
				return t
			}
		}
	}
	if current := p.workspaceComposerTarget(); !hub.IsUnconfiguredTarget(current) {
		return current
	}
	if len(targets) > 0 {
		return targets[0]
	}
	return hub.Target{}
}

func (p *NativePage) sendSplitChat(tab *hub.WorkspaceTab) {
	v := &p.splitChat
	prompt := strings.TrimSpace(v.prompt)
	if prompt == "" || v.sending || v.loading {
		return
	}
	if v.sessionID != "" && v.detailLoaded && hub.BlocksInput(v.detail.Session.Status) {
		return
	}
	if !p.allowWorkspaceModeSend(v.sessionID) {
		v.problem = p.problem
		return
	}
	binding := p.captureWorkspaceMode()
	v.sending = true
	v.problem = ""
	sessionID := v.sessionID
	epoch := v.epoch
	target := p.splitChatSelectedTarget()
	workspace := p.detail.Session.Workspace
	if workspace == "" {
		workspace = p.workspace
	}
	go func() {
		createdID := sessionID
		var err, bindErr error
		if createdID == "" {
			title := product.SessionTitle("", prompt)
			var session hub.Session
			if !hub.IsUnconfiguredTarget(target) {
				session, err = p.api().CreateWithRoute(p.ctx, title, workspace, target)
			} else {
				session, err = p.api().Create(p.ctx, title, workspace)
			}
			if err == nil {
				createdID = session.ID
				bindErr = binding.bind(createdID)
				err = bindErr
			}
		}
		if err == nil {
			_, err = p.api().SubmitComposerFileDraft(p.ctx, createdID, prompt, nil, nil, nil)
		}
		p.dispatch(func() {
			v.sending = false
			if bindErr != nil {
				p.recordFailedModeBinding(createdID, binding)
			}
			if sessionID == "" && createdID != "" {
				p.refreshWorkspaceNavigation()
			}
			if v.epoch != epoch || v.sessionID != sessionID {
				return
			}
			if err != nil {
				if sessionID == "" && createdID != "" {
					// Bind the created session so retrying Send does not create orphan sessions.
					if active := p.workspaceActiveResource(); active != nil && active.Kind == splitChatPanelKind {
						p.selectSplitChatSession(active, createdID, product.SessionTitle("", prompt))
					} else {
						v.sessionID = createdID
					}
					v.prompt = prompt
				}
				v.problem = err.Error()
				return
			}
			if v.prompt == prompt || strings.TrimSpace(v.prompt) == prompt {
				v.prompt = ""
				delete(v.drafts, sessionID)
			}
			if sessionID == "" {
				active := tab
				if cur := p.workspaceActiveResource(); cur != nil && cur.Kind == splitChatPanelKind {
					active = cur
				}
				p.selectSplitChatSession(active, createdID, product.SessionTitle("", prompt))
				return
			}
			v.follow = true
			p.pollSplitChat()
		})
	}()
}

func (p *NativePage) stopSplitChatExecution() {
	v := &p.splitChat
	if v.sessionID == "" || v.stopping || p.api().Workspace() == nil {
		return
	}
	id := v.sessionID
	epoch := v.epoch
	execID, active := p.api().Workspace().Active(id)
	if !active || execID == "" {
		p.pollSplitChat()
		return
	}
	v.stopping = true
	go func() {
		err := p.api().Workspace().Stop(p.ctx, id, execID)
		p.dispatch(func() {
			v.stopping = false
			if v.epoch != epoch || v.sessionID != id {
				return
			}
			if err != nil {
				v.problem = err.Error()
			}
			v.follow = true
			p.pollSplitChat()
		})
	}()
}

func (p *NativePage) buildSplitChatPanel(c *ui.Context, tab *hub.WorkspaceTab) {
	v := &p.splitChat
	t := c.Theme()
	pl := theme.Of(c)
	waiting := v.sessionID != "" && v.detailLoaded && v.detail.Session.Status == engine.Waiting
	running := v.sessionID != "" && v.detailLoaded && hub.BlocksInput(v.detail.Session.Status) && !waiting

	ui.Column(c.Key("split-chat-panel")).Label("Split chat panel").FillWidth().Grow(1).MinHeight(0).Gap(0).Children(func() {
		// Compact switcher header.
		ui.Row(c.Key("split-chat-header")).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).
			DrawOver(func(pt *ui.Painter, r ui.Rect) {
				pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border.Alpha(.55), 0)
			}).Children(func() {
			headerLabel := "新建分屏对话"
			if v.sessionID != "" {
				if v.detailLoaded {
					headerLabel = splitChatSessionTitle(v.detail.Session)
				} else if tab != nil && tab.Title != "" {
					headerLabel = strings.TrimPrefix(tab.Title, "分屏 · ")
				} else {
					headerLabel = v.sessionID
				}
			}
			switcher := ui.ButtonBase(c.Key("split-chat-switcher")).Label("Switch split chat session").
				MinWidth(0).Shrink(1).Padding(4, 8).Radius(6).Gap(6).AlignItems(ui.Center).TextColor(t.Text).
				Disabled(v.sending).
				Menu(func(m *ui.Menu) {
					if m.Item("+ 新建分屏对话").ID("split-chat-new").Chosen() {
						p.selectSplitChatSession(tab, "", "")
					}
					if len(p.sessions) > 0 {
						m.Separator()
						for _, s := range p.sessions {
							rawTitle := splitChatSessionTitle(s)
							title := rawTitle
							if s.ID == v.sessionID {
								title = "✓ " + title
							}
							if m.Item(title).ID("split-chat-session-" + s.ID).Chosen() {
								p.selectSplitChatSession(tab, s.ID, rawTitle)
							}
						}
					}
					if len(v.companions) > 0 {
						m.Separator()
						for _, prof := range v.companions {
							label := "Bot · " + prof.Name
							if m.Item(label).ID("split-chat-bot-" + prof.ID).Chosen() {
								p.openCompanionInSplitChat(tab, prof)
							}
						}
					}
				})
			if switcher.Hovered() {
				switcher.Background(workspacePalette(c).hover)
			}
			switcher.Children(func() {
				kit.Icon(c, kiticon.Chat, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
				kit.Text(c, headerLabel, kit.TextProps{Strong: true, SingleLine: true, Key: "split-chat-title"}).MinWidth(0).Shrink(1)
				kit.Icon(c, kiticon.ChevronDown, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
			})
			ui.Spacer(c)
			if waiting {
				kit.Badge(c, "待处理", kit.BadgeProps{Tone: kit.BadgeWarning, Key: "split-status"})
			} else if running {
				kit.Badge(c, "运行中", kit.BadgeProps{Tone: kit.BadgeAccent, Key: "split-status"})
			} else if v.sessionID != "" && v.detailLoaded && v.detail.Session.Status == engine.Failed {
				kit.Badge(c, "失败", kit.BadgeProps{Tone: kit.BadgeDanger, Key: "split-status"})
			}
			if v.sessionID != "" {
				workspaceIconAction(c, "split-chat-refresh", "Refresh split chat", "refresh-cw").
					Tooltip("刷新").Disabled(v.loading || v.polling).OnClick(p.pollSplitChat)
				if v.sessionID != p.selected {
					workspaceIconAction(c, "split-chat-promote", "Open split chat in main pane", "maximize").
						Tooltip("在主窗口打开").Disabled(p.busy).OnClick(func() {
						p.selectSession(v.sessionID)
					})
				}
			}
		})

		// Body: empty session chooser or bounded transcript.
		if v.sessionID == "" {
			p.buildSplitChatEmptyState(c, tab)
		} else {
			p.buildSplitChatMessages(c)
		}

		// Waiting banner (actionable jump to handle approval/wait cleanly).
		if waiting {
			ui.Row(c.Key("split-chat-wait-banner")).FillWidth().Padding(8, 12).Gap(8).AlignItems(ui.Center).
				Background(theme.UI(pl.WarningBg)).Children(func() {
				kit.Text(c, "此会话正在等待处理", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneWarning, Strong: true}).Grow(1)
				kit.Button(c, "去主窗口处理", kit.ButtonProps{
					Key:      "split-chat-handle-wait",
					Kind:     kit.Secondary,
					Disabled: p.busy,
					OnClick: func() {
						p.selectSession(v.sessionID)
					},
				}).Label("Handle split chat wait in main pane")
			})
		}

		// Error notice.
		if v.problem != "" {
			ui.Row(c.Key("split-chat-problem")).FillWidth().Padding(6, 12).Children(func() {
				kit.Text(c, v.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "problem"}).Wrap()
			})
		}

		// Bottom composer.
		p.buildSplitChatComposer(c, tab, running, waiting)
	})
}

func (p *NativePage) buildSplitChatEmptyState(c *ui.Context, tab *hub.WorkspaceTab) {
	v := &p.splitChat
	t := c.Theme()
	ui.Scroll(c.Key("split-chat-empty-scroll")).Label("Split chat picker").FillWidth().Grow(1).MinHeight(0).Padding(16, 14).Children(func() {
		ui.Column(c.Key("split-chat-empty")).FillWidth().Gap(14).Children(func() {
			ui.Row(c.Key("split-chat-empty-head")).Gap(8).AlignItems(ui.Center).Children(func() {
				kit.Icon(c, kiticon.Chat, kit.IconProps{Tone: kit.ToneSecondary})
				kit.Text(c, "分屏对话", kit.TextProps{Role: kit.RoleHeading, Strong: true})
			})
			if len(v.companions) > 0 {
				ui.Column(c.Key("split-chat-bots")).FillWidth().Gap(4).Children(func() {
					kit.Text(c, "Alva Bot", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
					for _, prof := range v.companions {
						prof := prof
						row := kit.ListRow(c, prof.Name, kit.ListRowProps{
							Key: "split-bot-" + prof.ID,
							Leading: func() {
								kit.Icon(c, kiticon.Agent, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
							},
							OnClick: func() { p.openCompanionInSplitChat(tab, prof) },
						}).Label("Open Bot in split chat: " + prof.Name)
						if row.Hovered() {
							row.Background(workspacePalette(c).hover)
						}
					}
				})
			}
			if len(p.sessions) > 0 {
				ui.Column(c.Key("split-chat-recent")).FillWidth().Gap(4).Children(func() {
					kit.Text(c, "最近会话", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
					limit := len(p.sessions)
					if limit > 6 {
						limit = 6
					}
					for _, s := range p.sessions[:limit] {
						s := s
						title := splitChatSessionTitle(s)
						row := kit.ListRow(c, title, kit.ListRowProps{
							Key: "split-recent-" + s.ID,
							Leading: func() {
								kit.Icon(c, kiticon.Chat, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
							},
							OnClick: func() { p.selectSplitChatSession(tab, s.ID, title) },
						}).Label("Open session in split chat: " + title)
						if row.Hovered() {
							row.Background(workspacePalette(c).hover)
						}
					}
				})
			} else if len(v.companions) == 0 {
				ui.Text(c, "在下方直接输入，即可在右侧开始新对话。").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap()
			}
		})
	})
}

func (p *NativePage) buildSplitChatMessages(c *ui.Context) {
	v := &p.splitChat
	t := c.Theme()
	ui.Scroll(c.Key("split-chat-messages")).Label("Split chat transcript").FillWidth().Grow(1).MinHeight(0).Padding(12, 14).Children(func() {
		ui.Column(c.Key("split-chat-list")).FillWidth().Gap(10).Children(func() {
			if v.window != nil && v.window.MoreBefore() {
				ui.Row(c.Key("split-chat-older-row")).FillWidth().Justify(ui.Center).Children(func() {
					kit.Button(c, "加载更早记录", kit.ButtonProps{
						Key:      "split-chat-older",
						Kind:     kit.Ghost,
						Disabled: v.loading,
						OnClick:  p.loadSplitChatOlder,
					}).Label("Load older split chat messages")
				})
			}
			if v.loading && len(v.blocks) == 0 {
				ui.Row(c.Key("split-chat-loading")).FillWidth().Justify(ui.Center).Padding(16, 0).Children(func() {
					p.workspaceLoadingIcon(c, 16, t.TextMuted)
				})
				return
			}
			if len(v.blocks) == 0 {
				ui.Row(c.Key("split-chat-empty-msg")).FillWidth().Justify(ui.Center).Padding(24, 0).Children(func() {
					kit.Text(c, "还没有消息", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
				})
				return
			}
			mdOpts := p.transcriptMarkdown
			if mdOpts == nil {
				mdOpts = &markdown.Options{}
			}
			for _, block := range v.blocks {
				p.buildSplitChatBlock(c, block, mdOpts)
			}
		})
	})
}

func (p *NativePage) buildSplitChatBlock(c *ui.Context, block product.Block, mdOpts *markdown.Options) {
	v := &p.splitChat
	t := c.Theme()
	switch block.Kind {
	case product.BlockKindUser:
		ui.Row(c.Key("sc-u-" + block.ID)).FillWidth().Justify(ui.End).Children(func() {
			ui.Column(c.Key("bubble")).MaxWidthPercent(88).Padding(8, 12).Radius(16).Background(t.SurfaceHover).Children(func() {
				ui.Text(c, block.Text).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Text).Wrap().Selectable()
			})
		})
	case product.BlockKindReply:
		raw := v.rawRows[block.ID]
		ui.Column(c.Key("sc-a-" + block.ID)).FillWidth().Gap(4).Children(func() {
			if raw {
				ui.Column(c.Key("raw")).FillWidth().Padding(8, 10).Radius(8).Background(workspacePalette(c).subtle).Children(func() {
					ui.Text(c, block.Text).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Text).Wrap().Selectable()
				})
			} else {
				markdown.View(c.Key("md"), block.Text, mdOpts)
			}
			ui.Row(c.Key("actions")).Gap(4).AlignItems(ui.Center).Children(func() {
				workspaceIconAction(c, "sc-copy-"+block.ID, "Copy split chat reply", "copy").Tooltip("复制").OnClick(func() {
					c.WriteClipboard(block.Text)
				})
				toggleTip := "查看 Markdown 原文"
				if raw {
					toggleTip = "查看渲染结果"
				}
				workspaceIconAction(c, "sc-raw-"+block.ID, "Toggle split chat raw markdown "+block.ID, "code-xml").Tooltip(toggleTip).OnClick(func() {
					if v.rawRows == nil {
						v.rawRows = map[string]bool{}
					}
					v.rawRows[block.ID] = !v.rawRows[block.ID]
				})
			})
		})
	case product.BlockKindTool:
		ui.Row(c.Key("sc-t-"+block.ID)).FillWidth().Padding(4, 8).Radius(6).Background(workspacePalette(c).subtle.Alpha(.55)).Gap(6).AlignItems(ui.Center).Children(func() {
			kit.Icon(c, kiticon.Terminal, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
			label := strings.TrimSpace(block.Name)
			if label == "" {
				label = "工具调用"
			}
			kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).MinWidth(0).Shrink(1)
		})
	case product.BlockKindReasoning:
		// Keep Split Chat compact: collapse reasoning into a quiet caption line.
		ui.Text(c, "已思考").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
	default:
		// Quiet single-line status / timeline notice.
		ui.Text(c, block.Text).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).Wrap()
	}
}

func (p *NativePage) buildSplitChatComposer(c *ui.Context, tab *hub.WorkspaceTab, running, waiting bool) {
	v := &p.splitChat
	t := c.Theme()
	placeholder := "在右侧分屏发送消息…"
	if v.sessionID == "" {
		placeholder = "输入内容，在右侧新建分屏对话…"
	}
	disabled := v.sending || v.loading || running || waiting

	ui.Column(c.Key("split-chat-composer")).FillWidth().Padding(10, 12, 12, 12).Gap(8).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, t.Border.Alpha(.55), 0)
		}).Children(func() {
		input := workspaceControlTextArea(c, "split-chat-input", &v.prompt).
			Label("Split chat prompt").Placeholder(placeholder).
			FillWidth().Height(68).Disabled(disabled)
		input.OnSubmit(func() { p.sendSplitChat(tab) })
		ui.Row(c.Key("split-chat-controls")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
			if v.sessionID == "" {
				targets := p.api().AvailableTargets()
				if len(targets) > 0 {
					labels := p.companionTargetOptionLabels(targets)
					current := p.splitChatSelectedTarget()
					selected := labels[0]
					for i, tgt := range targets {
						if hub.RouteKey(tgt) == hub.RouteKey(current) {
							selected = labels[i]
							break
						}
					}
					workspaceControlSelect(c, "split-chat-model", &selected, labels).
						Label("Split chat model").MinWidth(0).Grow(1).Shrink(1).Disabled(v.sending).OnChange(func() {
						for i, label := range labels {
							if label == selected {
								v.targetKey = hub.RouteKey(targets[i])
								break
							}
						}
					})
				} else {
					ui.Spacer(c)
				}
			} else {
				modelLabel := ""
				if v.detailLoaded {
					for _, b := range v.detail.Branches {
						if b.ID == v.detail.Session.ActiveBranchID {
							modelLabel = p.companionTargetShortLabel(b.Target)
							break
						}
					}
				}
				kit.Text(c, modelLabel, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).MinWidth(0).Grow(1)
			}
			if running {
				kit.Button(c, "停止", kit.ButtonProps{
					Key:      "split-chat-stop",
					Kind:     kit.Secondary,
					Icon:     kiticon.Stop,
					Busy:     v.stopping,
					Disabled: v.stopping,
					OnClick:  p.stopSplitChatExecution,
				}).Label("Stop split chat")
			} else {
				kit.Button(c, "发送", kit.ButtonProps{
					Key:      "split-chat-send",
					Kind:     kit.Primary,
					Icon:     kiticon.ArrowUp,
					Busy:     v.sending,
					Disabled: disabled || strings.TrimSpace(v.prompt) == "",
					OnClick:  func() { p.sendSplitChat(tab) },
				}).Label("Send split chat")
			}
		})
	})
}
