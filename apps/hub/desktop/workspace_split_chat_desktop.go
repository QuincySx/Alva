//go:build desktop

package hubdesktop

import (
	"context"
	"math"
	"strings"
	"time"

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

type splitChatDraftKey struct{ owner, tab, session, newBot string }
type splitChatDraft struct{ prompt, target, problem string }
type workspaceSplitChatState struct {
	binding          product.SplitChatTarget
	thread           *workerThreadView
	workerHistory    bool
	newBot           string
	approved         bool
	ownerID          string
	liveID           string
	nextPoll         time.Time
	readProblem      string
	scroll           ui.ScrollState
	paused, unseen   bool
	tabID            string
	sessionID        string
	detail           hub.Detail
	detailLoaded     bool
	window           *product.TranscriptWindow
	blocks           []product.Block
	rawRows          map[string]bool
	prompt           string
	drafts           map[splitChatDraftKey]splitChatDraft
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
				p.detachSplitChat()
			}
		},
		forget: func(id string) {
			if p.splitChat.tabID == id {
				p.detachSplitChat()
			}
			for key := range p.splitChat.drafts {
				if key.tab == id {
					delete(p.splitChat.drafts, key)
				}
			}
		},
	}
}

func (p *NativePage) stopSplitChatObserver() {
	v := &p.splitChat
	v.thread.stop()
	v.epoch++
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.loading, v.polling = false, false
}

func (p *NativePage) describeSplitChatTab(tab *hub.WorkspaceTab) workspacePanelTab {
	label := "分屏对话"
	if sid := splitChatSessionFromURI(tab.URI); strings.HasPrefix(tab.URI, splitChatBotPrefix) {
		label = tab.Title
	} else if sid != "" {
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
	if tab == nil || tab.Kind != splitChatPanelKind {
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
			v.paused = v.window.MoreAfter()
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

func (p *NativePage) splitChatSelectedTarget() hub.Target {
	targets := p.api().AvailableTargets()
	if key := strings.TrimSpace(p.splitChat.targetKey); key != "" {
		for _, t := range targets {
			if hub.RouteKey(t) == key {
				return t
			}
		}
		return hub.UnconfiguredTarget()
	}
	if current := p.workspaceComposerTarget(); !hub.IsUnconfiguredTarget(current) {
		for _, t := range targets {
			if hub.RouteKey(t) == hub.RouteKey(current) {
				return t
			}
		}
	}
	if len(targets) > 0 {
		return targets[0]
	}
	return hub.UnconfiguredTarget()
}

func (p *NativePage) sendSplitChat(tab *hub.WorkspaceTab) {
	v := &p.splitChat
	prompt := strings.TrimSpace(v.prompt)
	if tab == nil || tab.ID != v.tabID || p.selected != v.ownerID || prompt == "" || v.sending || v.loading || v.readProblem != "" {
		return
	}
	if v.sessionID != "" && (!v.detailLoaded || hub.BlocksInput(v.detail.Session.Status)) {
		return
	}
	if v.binding.GroupID != "" || v.binding.WorkerID != "" {
		return
	}
	if v.newBot != "" || v.binding.Profile.ID != "" {
		p.sendSplitCompanion(prompt)
		return
	}
	target := p.splitChatSelectedTarget()
	if v.sessionID == "" && hub.IsUnconfiguredTarget(target) {
		v.problem = "所选模型不可用，请重新选择。"
		return
	}
	if !p.allowWorkspaceModeSend(v.sessionID) {
		v.problem = p.problem
		return
	}
	binding := p.captureWorkspaceMode()
	p.stopSplitChatObserver()
	v.sending = true
	v.problem = ""
	sessionID := v.sessionID
	key := v.draftKey()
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
			session, err = p.api().CreateWithRoute(p.ctx, title, workspace, target)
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
			if bindErr != nil {
				p.recordFailedModeBinding(createdID, binding)
			}
			if sessionID == "" && createdID != "" {
				p.refreshWorkspaceNavigation()
			}
			p.finishSplitChatSend(key, prompt, createdID, err)
		})
	}()
}

// Completion belongs to the original composer even if the lead, panel or
// right-hand conversation changed while the write was being admitted.
func (p *NativePage) finishSplitChatSend(key splitChatDraftKey, prompt, createdID string, err error) {
	v := &p.splitChat
	v.sending = false
	current := v.draftKey() == key
	d := v.drafts[key]
	if current {
		d = splitChatDraft{prompt: v.prompt, target: v.targetKey}
	}
	if err != nil {
		d.problem = err.Error()
	} else if strings.TrimSpace(d.prompt) == prompt {
		d.prompt, d.problem = "", ""
	}
	if current {
		v.prompt, v.problem = d.prompt, d.problem
	}
	delete(v.drafts, key)
	if key.session == "" && createdID != "" {
		// A failed first turn may have created a session. Attach it to
		// the initiating tab so retrying doesn't create a second session.
		if s := p.resources.sessions[key.owner]; s != nil {
			for i := range s.view.Tabs {
				tab := &s.view.Tabs[i]
				if tab.ID != key.tab || tab.Kind != splitChatPanelKind || tab.URI != splitNewChatURI(key.newBot) {
					continue
				}
				tab.URI = splitChatURIPrefix + createdID
				tab.Title = "分屏 · " + product.SessionTitle("", prompt)
				s.changed++
				p.saveWorkspaceResources(s)
				key.session, key.newBot = createdID, ""
				d.target = ""
				if current {
					v.sessionID, v.newBot, v.targetKey = createdID, "", ""
					if p.workspaceResourcesVisible() && s.view.Active == key.tab {
						p.pollSplitChat()
					}
				}
				break
			}
		}
	} else if current && err == nil {
		p.pollSplitChat()
	}
	if !current && (d.prompt != "" || d.problem != "") {
		if v.drafts == nil {
			v.drafts = make(map[splitChatDraftKey]splitChatDraft)
		}
		v.drafts[key] = d
	}
}

func (p *NativePage) stopSplitChatExecution() {
	v := &p.splitChat
	if v.sessionID == "" || v.stopping || p.api().Workspace() == nil || v.binding.WorkerID != "" {
		return
	}
	id := v.sessionID
	key, execID, work := v.draftKey(), v.liveID, p.api().Workspace()
	if execID == "" {
		p.pollSplitChat()
		return
	}
	v.stopping = true
	go func() {
		var err error
		if current, ok := work.Active(id); ok && current == execID {
			err = work.Stop(p.ctx, id, execID)
		}
		p.dispatch(func() {
			v.stopping = false
			if v.draftKey() != key {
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
			if v.binding.Profile.ID != "" {
				headerLabel = v.binding.Profile.Name
			}
			if v.thread != nil {
				headerLabel = v.thread.name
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
			if v.thread == nil && waiting {
				kit.Badge(c, "待处理", kit.BadgeProps{Tone: kit.BadgeWarning, Key: "split-status"})
			} else if v.thread == nil && running {
				kit.Badge(c, "运行中", kit.BadgeProps{Tone: kit.BadgeAccent, Key: "split-status"})
			} else if v.thread == nil && v.sessionID != "" && v.detailLoaded && v.detail.Session.Status == engine.Failed {
				kit.Badge(c, "失败", kit.BadgeProps{Tone: kit.BadgeDanger, Key: "split-status"})
			}
			if v.sessionID != "" {
				workspaceIconAction(c, "split-chat-refresh", "Refresh split chat", "refresh-cw").
					Tooltip("刷新").Disabled(v.loading || v.polling).OnClick(func() {
					if v.thread != nil && !v.workerHistory {
						p.readWorkerThread(v.thread, 0, 0)
						return
					}
					p.pollSplitChat()
				})
				if v.sessionID != p.selected {
					workspaceIconAction(c, "split-chat-promote", "Open split chat in main pane", "maximize").
						Tooltip("在主窗口打开").Disabled(p.busy).OnClick(func() {
						if profile := v.binding.Profile; profile.ID != "" && v.binding.GroupID == "" {
							p.openWorkspaceCompanionByID(profile.ID, false)
						} else {
							p.selectSession(v.sessionID)
						}
					})
				}
			}
		})

		if v.thread != nil {
			p.buildWorkerThreadHeader(c, v.thread, nil)
			if !v.workerHistory {
				p.buildWorkerThread(c, v.thread, false)
				return
			}
		}
		// Body: empty session chooser or bounded transcript.
		if v.sessionID == "" && v.newBot != "" {
			p.buildSplitBotStart(c)
		} else if v.sessionID == "" {
			p.buildSplitChatEmptyState(c, tab)
		} else {
			p.buildSplitChatMessages(c)
		}

		if v.paused || v.unseen {
			ui.Row(c.Key("split-chat-latest-bar")).FillWidth().Justify(ui.Center).Padding(4).Children(func() {
				kit.Button(c, "回到最新", kit.ButtonProps{Key: "split-chat-latest", Kind: kit.Ghost, Disabled: v.loading || v.polling, OnClick: func() {
					v.scroll.Y = math.MaxFloat32
					v.unseen = false
					p.pollSplitChat()
				}}).Label("Show latest split chat messages")
			})
		}

		// Waiting banner (actionable jump to handle approval/wait cleanly).
		if waiting && v.thread == nil {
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
		if problem := strings.TrimSpace(v.problem + "\n" + v.readProblem); problem != "" {
			ui.Row(c.Key("split-chat-problem")).FillWidth().Padding(6, 12).Children(func() {
				kit.Text(c, problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "problem"}).Wrap()
			})
		}

		// Bottom composer.
		if v.binding.GroupID == "" && v.binding.WorkerID == "" {
			p.buildSplitChatComposer(c, tab, running, waiting)
		}
	})
}

func (p *NativePage) buildSplitChatEmptyState(c *ui.Context, tab *hub.WorkspaceTab) {
	v := &p.splitChat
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
			}
		})
	})
}

func (p *NativePage) buildSplitChatMessages(c *ui.Context) {
	v := &p.splitChat
	t := c.Theme()
	ui.Scroll(c.Key("split-chat-messages")).TrackScroll(&v.scroll).Label("Split chat transcript").FillWidth().Grow(1).MinHeight(0).Padding(12, 14).Children(func() {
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
			ui.Column(c.Key("bubble")).MaxWidthPercent(88).Padding(7, 12).Radius(14).Background(t.Surface.Mix(t.Text, .09)).Children(func() {
				ui.Text(c, block.Text).FontSize(t.FontSize).LineHeight(p.readingLineHeight()).TextColor(t.Text).Wrap().Selectable()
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
	bot := v.binding.Profile
	botChat := bot.ID != "" || v.newBot != ""
	placeholder := "补充问题或下一步…"
	if botChat {
		placeholder = "发给 " + bot.Name + "…"
	} else if v.sessionID == "" {
		placeholder = "新对话…"
	}
	disabled := v.sending || v.loading || running || waiting || v.readProblem != "" || v.sessionID != "" && !v.detailLoaded
	ready := true
	if botChat {
		ready = bot.ID != "" && bot.Enabled && !bot.Deleted && p.companionRouteReady(bot.Target)
	} else if v.sessionID == "" {
		ready = !hub.IsUnconfiguredTarget(p.splitChatSelectedTarget())
	}
	canSend := ready && (!botChat || v.approved) && !disabled && strings.TrimSpace(v.prompt) != ""
	ui.Column(c.Key("split-chat-composer")).FillWidth().Padding(10, 12, splitComposerBottom, 12).Children(func() {
		editor := ui.Column(c.Key("split-chat-editor")).Label("Split chat composer").FillWidth().Padding(12, 14, 10, 14).Gap(6)
		editor.Children(func() {
			input := ui.TextAreaBase(c.Key("split-chat-input"), &v.prompt).Label("Split chat prompt").Placeholder(placeholder).
				FillWidth().MinWidth(0).FontSize(15).LineHeight(workspaceFontSubtitle*workspaceReadingLineHeight/15).Lines(1, 5).Padding(2, 6, 6, 6).Border(0, ui.Transparent).FocusRing(false).Disabled(disabled)
			kit.StyleComposer(c, editor, input, false)
			input.OnSubmit(func() { p.sendSplitChat(tab) })
			ui.Row(c.Key("split-chat-controls")).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Box(c.Key("route")).Grow(1).MinWidth(0).Children(func() {
					if botChat && !running && !waiting && ready {
						label := p.companionTargetShortLabel(bot.Target)
						if hub.IsDemoTarget(bot.Target) {
							label = "本地演示"
						}
						workspaceControlCheckbox(c, "split-chat-approve", &v.approved, "确认使用 "+label).
							Label("Approve split bot account and billing route").Height(workspaceComposerActionSize).MinHeight(0).MinWidth(0).MaxWidthPercent(100).Tooltip(companionTargetAuditTooltip(bot.Target)).Disabled(disabled).OnChange(func() {
							if v.approved {
								v.problem = ""
							}
						})
					} else if !botChat && v.sessionID == "" {
						p.buildSplitChatModel(c)
					} else {
						label := ""
						if !ready {
							label = "模型不可用"
						} else if v.detailLoaded {
							if branch, e := product.ActiveBranch(v.detail); e == nil {
								label = p.companionTargetShortLabel(branch.Target)
								if hub.IsDemoTarget(branch.Target) {
									label = "本地演示"
								}
							}
						}
						kit.Text(c, label, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "model"}).MinWidth(0)
					}
				})
				if running {
					p.namedComposerAction(c.Key("split-chat-stop"), "square", composerStop, "Stop split chat", "停止分屏任务", v.stopping || v.liveID == "", v.stopping, p.stopSplitChatExecution)
				} else {
					hint := "发送  ↩"
					if !ready {
						hint = "所选模型不可用，请重新选择"
					} else if botChat && !v.approved {
						hint = "请先确认 Bot 使用的模型"
					} else if !canSend {
						hint = "输入消息后发送"
					}
					p.namedComposerAction(c.Key("split-chat-send"), "arrow-up", composerSend, "Send split chat", hint, !canSend, v.sending, func() { p.sendSplitChat(tab) })
				}
			})
		})
	})
}

func (p *NativePage) buildSplitChatModel(c *ui.Context) {
	v := &p.splitChat
	targets := p.api().AvailableTargets()
	if len(targets) == 0 {
		kit.Text(c, "未配置模型", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		return
	}
	labels := p.companionTargetOptionLabels(targets)
	current := p.splitChatSelectedTarget()
	selected := "重新选择模型"
	for i, tgt := range targets {
		if hub.RouteKey(tgt) == hub.RouteKey(current) {
			selected = labels[i]
			break
		}
	}
	workspaceControlValueSelect(c, "split-chat-model", &selected, labels).Label("Split chat model").Height(workspaceComposerActionSize).MinHeight(0).MinWidth(0).MaxWidthPercent(100).Disabled(v.sending).OnChange(func() {
		for i, label := range labels {
			if label == selected {
				v.targetKey = hub.RouteKey(targets[i])
				v.problem = ""
				break
			}
		}
	})
}
