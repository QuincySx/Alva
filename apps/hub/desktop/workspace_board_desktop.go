//go:build desktop

package hubdesktop

import (
	"fmt"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// workspaceBoardColumn classifies worktree/session cards across 4 clean Kanban lanes.
type workspaceBoardColumn struct {
	id, title string
	accent    func(*ui.Theme) ui.Color
	items     []hub.Session
}

// buildWorkspaceBoard renders the Rex-clean Global Worktree Kanban Board
// (待办 / 进行中 / 评审中 / 完成) with compact 3-row cards.
func (p *NativePage) buildWorkspaceBoard(c *ui.Context) {
	t := c.Theme()
	cols := p.classifyWorkspaceBoardColumns()

	ui.Column(c.Key("workspace-board-root")).Label("Workspace board").Fill().Padding(16, 20).Gap(12).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, "工作区板").FontSize(16).FontWeight(600).TextColor(t.Text)
			ui.Spacer(c)
			workspaceControlButton(c, "board-close", "返回工作区", "ghost", false).OnClick(func() {
				p.modes.kanbanOpen = false
				p.setPane("")
			})
		})
		ui.Row(c.Key("board-lanes")).Fill().MinHeight(0).Gap(12).Children(func() {
			for _, col := range cols {
				col := col
				accent := col.accent(t)
				ui.Column(c.Key("lane:"+col.id)).Label("Lane " + col.title).Grow(1).MinWidth(180).FillHeight().
					Radius(10).Background(t.SurfaceHover.Alpha(0.55)).
					DrawOver(func(painter *ui.Painter, r ui.Rect) {
						painter.Stroke(r, t.Border.Alpha(0.8), 10, 1)
					}).Children(func() {
					// 2px crisp top color bar per column.
					ui.Box(c).FillWidth().Height(2).Background(accent)
					ui.Row(c).FillWidth().Padding(10, 12, 6, 12).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Background(accent)
						ui.Text(c, col.title).FontSize(13).FontWeight(600).TextColor(t.Text)
						ui.Text(c, fmt.Sprintf("%d", len(col.items))).FontSize(11).TextColor(t.TextMuted)
					})
					ui.Scroll(c.Key("lane-scroll:" + col.id)).Fill().MinHeight(0).Children(func() {
						ui.Column(c).FillWidth().Padding(4, 10, 10, 10).Gap(8).Children(func() {
							if len(col.items) == 0 {
								ui.Text(c, "空").FontSize(12).TextColor(t.TextMuted).Padding(12, 4)
								return
							}
							for _, sess := range col.items {
								p.buildWorkspaceBoardCard(c, sess)
							}
						})
					})
				})
			}
		})
	})
}

func (p *NativePage) buildWorkspaceBoardCard(c *ui.Context, sess hub.Session) {
	t := c.Theme()
	att := p.sessionAttention(sess)
	repoName := "私有工作区"
	if ws := strings.TrimSpace(sess.Workspace); ws != "" && !p.workspacePrivate(ws) {
		repoName = filepath.Base(filepath.Clean(ws))
	}
	title := strings.TrimSpace(sess.Title)
	if title == "" {
		title = sess.ID
	}
	card := ui.ButtonBase(c.Key("board-card:"+sess.ID)).Label("Open board task " + title).
		FillWidth().MinWidth(0).Padding(10, 10).Radius(8).Background(t.Surface).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(r, t.Border, 8, 1)
		}).OnClick(func() {
		p.modes.kanbanOpen = false
		p.setPane("")
		p.selectSession(sess.ID)
	})
	card.Children(func() {
		ui.Column(c).FillWidth().Gap(5).Children(func() {
			// Row 1: status dot + title
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				dot := t.TextMuted.Alpha(0.5)
				switch {
				case att.Approval || att.Question:
					dot = t.Warning
				case att.Running:
					dot = t.Accent
				case att.Failed:
					dot = t.Danger
				}
				ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
				ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
			})
			// Row 2: repo pill
			ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
				ui.Box(c).Padding(1, 6).Radius(5).Background(t.SurfaceHover).Children(func() {
					ui.Text(c, repoName).FontSize(11).TextColor(t.TextMuted).SingleLine()
				})
				if att.Running {
					ui.Text(c, "运行中").FontSize(11).TextColor(t.Accent).SingleLine()
				} else if att.Approval || att.Question {
					ui.Text(c, "待处理").FontSize(11).TextColor(t.Warning).SingleLine()
				}
			})
		})
	})
}

func (p *NativePage) classifyWorkspaceBoardColumns() []workspaceBoardColumn {
	cols := []workspaceBoardColumn{
		{id: "todo", title: "待办", accent: func(t *ui.Theme) ui.Color { return t.TextMuted }},
		{id: "working", title: "进行中", accent: func(t *ui.Theme) ui.Color { return t.Warning }},
		{id: "review", title: "评审中", accent: func(t *ui.Theme) ui.Color { return t.Accent }},
		{id: "done", title: "完成", accent: func(t *ui.Theme) ui.Color { return t.Success }},
	}
	for _, sess := range p.sessions {
		att := p.sessionAttention(sess)
		switch {
		case att.Running:
			cols[1].items = append(cols[1].items, sess)
		case att.Approval || att.Question || att.Unread:
			cols[2].items = append(cols[2].items, sess)
		case sess.Status == engine.Succeeded && sess.Title != "":
			cols[3].items = append(cols[3].items, sess)
		default:
			cols[0].items = append(cols[0].items, sess)
		}
	}
	return cols
}
