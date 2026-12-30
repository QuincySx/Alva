//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

const privateComposerBottom = 20

func (p *NativePage) buildWorkerThreadHeader(c *ui.Context, v *workerThreadView, back func()) {
	ui.Row(c.Key("thread-heading")).FillWidth().MinWidth(0).Padding(6, 12).Gap(6).AlignItems(ui.Center).Children(func() {
		if back != nil {
			workspaceIconAction(c, "back", "Return to worker list", "chevron-left").Tooltip("返回成员列表").OnClick(func() {
				back()
				p.reloadWorkspaceBot()
			})
			kit.Text(c, v.name, kit.TextProps{Strong: true, SingleLine: true, Key: "name"}).Grow(1).MinWidth(0).Tooltip(v.name)
		} else {
			tab := func(label, text string, history bool) {
				active := history == p.splitChat.workerHistory
				b := ui.ButtonBase(c.Key(label)).Label(label).Height(28).Padding(0, 8).Radius(6).Selected(active).AlignItems(ui.Center)
				tone := c.Theme().TextMuted
				if active {
					b.Background(workspacePalette(c).selection)
					tone = c.Theme().Accent
				} else if b.Hovered() {
					b.Background(c.Theme().SurfaceHover)
				}
				b.OnClick(func() {
					if p.splitChat.thread != v || p.splitChat.workerHistory == history {
						return
					}
					p.stopSplitChatObserver()
					p.splitChat.workerHistory = history
					if history {
						p.pollSplitChat()
					} else {
						p.readWorkerThread(v, 0, 0)
					}
				}).Children(func() { ui.Text(c, text).FontSize(workspaceFontBody).TextColor(tone).SingleLine() })
			}
			tab("Show worker messages", "消息", false)
			tab("Show worker execution", "执行记录", true)
			ui.Spacer(c)
		}
		page := v.snapshot.Page
		m := page.Member
		if m.ID == "" {
			return
		}
		if v.snapshot.Pending > 0 || m.Status == engine.Waiting || m.TaskStatus == engine.Waiting {
			label := "待处理"
			if v.snapshot.Pending > 0 {
				label = fmt.Sprintf("待处理 %d", v.snapshot.Pending)
			}
			kit.Button(c, label, kit.ButtonProps{Key: "pending", Kind: kit.Secondary, Disabled: p.busy, OnClick: func() { p.jumpWorkspaceBotSession(v.session) }}).Label("Resolve worker request").Tooltip("在成员会话中查看并处理")
		} else {
			text, tone := botWorkerStatusBadge(product.BotWorkerItem{
				TaskStatus: m.TaskStatus, Lifecycle: m.Lifecycle, PumpActive: v.snapshot.Pump.Active || m.Status == hub.Running,
				BlockedOn: v.snapshot.Pump.BlockedOn, Error: v.snapshot.Pump.Error,
			})
			if page.Team.Status != "active" {
				text, tone = "已结束", kit.BadgeNeutral
			}
			kit.Badge(c, text, kit.BadgeProps{Tone: tone, Key: "state"}).AlignSelf(ui.Center)
		}
		if m.Queued > 0 {
			kit.Text(c, fmt.Sprintf("排队 %d", m.Queued), kit.TextProps{Role: kit.RoleCaption, SingleLine: true, Tone: kit.ToneSecondary, Key: "queue"})
		}
	})
}

func (v *workerThreadView) caption(id string) string {
	switch id {
	case "":
		return "全员"
	case hub.TeamLead:
		return "主控"
	}
	if name := v.snapshot.Page.Names[id]; name != "" {
		return name
	}
	return "成员"
}

func (p *NativePage) buildWorkerThread(c *ui.Context, v *workerThreadView, private bool) {
	t := c.Theme()
	if w, h := c.Size(); w != v.width || h != v.height {
		if !v.browsing && v.scroll.MaxY-v.scroll.Y < 12 {
			v.scroll.Y = math.MaxFloat32
		}
		v.width, v.height = w, h
	}
	ui.Column(c.Key("thread-" + v.addr.team + "-" + v.addr.worker)).Label("Worker thread").FillWidth().Grow(1).MinHeight(0).Children(func() {
		inset, gap := float32(12), float32(14)
		if v.height < 700 {
			inset, gap = 8, 9
		}
		ui.Scroll(c.Key("mail")).Label("Worker messages").TrackScroll(&v.scroll).FillWidth().Grow(1).MinHeight(0).Padding(inset, 14).Children(func() {
			ui.Column(c.Key("list")).FillWidth().Gap(gap).Children(func() {
				if v.moreBefore && len(v.items) > 0 {
					ui.Row(c.Key("older")).FillWidth().Justify(ui.Center).Children(func() {
						kit.Button(c, "更早的消息", kit.ButtonProps{Key: "load", Kind: kit.Ghost, OnClick: func() { p.readWorkerThread(v, 0, v.items[0].Sequence) }}).Label("Load older worker messages")
					})
				}
				if len(v.items) == 0 && v.problem == "" {
					ui.Row(c.Key("empty")).FillWidth().Justify(ui.Center).Padding(20, 0).Children(func() {
						if v.snapshot.Page.Member.ID == "" {
							p.workspaceLoadingIcon(c, 16, t.TextMuted)
							return
						}
						kit.Text(c, "暂无消息", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
					})
				}
				for _, msg := range v.items {
					fromLead := msg.FromWorkerID == hub.TeamLead
					align, bg := ui.Start, t.Surface
					if private {
						bg = t.Surface.Mix(t.Text, .055)
					}
					if fromLead {
						align = ui.End
						bg = t.Surface.Mix(t.Accent, .10)
					}
					ui.Column(c.Key("mail-" + msg.ID)).FillWidth().AlignItems(align).Gap(5).Children(func() {
						line := v.caption(msg.FromWorkerID) + " → " + v.caption(msg.ToWorkerID)
						sent := time.UnixMilli(msg.CreatedAt)
						ui.Row(c.Key("route")).MaxWidthPercent(100).MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
							kit.Text(c, line, kit.TextProps{Key: "pair", Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Shrink(1).MinWidth(0).Tooltip(line)
							kit.Text(c, sent.Format("15:04"), kit.TextProps{Key: "time", Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).Tooltip(sent.Format("2006-01-02 15:04:05"))
						})
						ui.Column(c.Key("body")).MaxWidthPercent(92).Padding(8, 12).Radius(12).Gap(4).Background(bg).Children(func() {
							if msg.Topic != "" {
								ui.Text(c, msg.Topic).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Wrap()
							}
							ui.Text(c, msg.Body).FontSize(t.FontSize).LineHeight(p.readingLineHeight()).TextColor(t.Text).Wrap().Selectable()
						})
					})
				}
			})
		})
		if v.browsing || v.unseen {
			ui.Row(c.Key("return")).FillWidth().Justify(ui.Center).Children(func() {
				kit.Button(c, "回到最新", kit.ButtonProps{Kind: kit.Ghost, OnClick: func() { p.readWorkerThread(v, 0, 0) }}).Label("Show latest worker messages")
			})
		}
		if problem := strings.TrimSpace(v.problem + "\n" + v.note.problem); problem != "" {
			ui.Text(c, problem).Role(ui.RoleStatus).FillWidth().Padding(4, 14).FontSize(workspaceFontCaption).TextColor(t.Danger).Wrap()
		}
		if v.snapshot.Page.Member.Lifecycle == hub.WorkerArchived || v.snapshot.Page.Team.ID != "" && v.snapshot.Page.Team.Status != "active" {
			return
		}
		bottom := float32(splitComposerBottom)
		if private {
			bottom = privateComposerBottom
		}
		ui.Column(c.Key("note")).FillWidth().Padding(10, 12, bottom, 12).Children(func() {
			editor := ui.Column(c.Key("input-card")).FillWidth().Padding(12, 14, 10, 14).Gap(6)
			editor.Children(func() {
				input := ui.TextAreaBase(c.Key("draft"), &v.note.body).Label("Worker message").Placeholder("留言给 "+v.name+"…").
					FillWidth().MinWidth(0).FontSize(15).LineHeight(workspaceFontSubtitle*workspaceReadingLineHeight/15).Lines(1, 5).Padding(2, 6, 6, 6).Border(0, ui.Transparent).FocusRing(false).Disabled(!v.writable())
				kit.StyleComposer(c, editor, input, false)
				input.OnSubmit(func() { p.postWorkerNote(v) }).OnChange(func() { v.note.problem = "" })
				ui.Row(c.Key("actions")).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
					kit.Text(c, "主控 → "+v.name, kit.TextProps{Key: "recipient", Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).MinWidth(0).Grow(1).Tooltip("这条留言仅发给 " + v.name + "，不会启动任务")
					p.namedComposerAction(c.Key("send"), "arrow-up", composerSend, "Send worker note", "发送留言，不启动任务  ↩", !v.writable() || strings.TrimSpace(v.note.body) == "", v.note.posting, func() { p.postWorkerNote(v) })
				})
			})
		})
	})
}
