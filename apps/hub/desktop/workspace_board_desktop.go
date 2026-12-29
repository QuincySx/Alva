//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

var boardColumnOrder = []string{"todo", "working", "review", "done"}

func isValidBoardColumnID(id string) bool {
	for _, col := range boardColumnOrder {
		if col == id {
			return true
		}
	}
	return false
}

// workspaceBoardColumn classifies worktree/session cards across 4 clean Kanban lanes.
type workspaceBoardColumn struct {
	id, title string
	accent    func(*ui.Theme) ui.Color
	items     []hub.Session
}

func (p *NativePage) refreshWorkspaceBoardPRs() {
	prPort := p.api().PullRequests()
	if prPort == nil {
		return
	}
	m := p.ensureModes()
	if m.boardPRLoading || (m.boardPRLoaded && time.Since(m.boardPRLastLoad) < 15*time.Second) {
		return
	}
	m.boardPRLastLoad = time.Now()
	ctx := p.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	if !p.isHosted() {
		if snap, err := prPort.Snapshot(ctx, hub.PullRequestQuery{}); err == nil {
			m.boardPRs = snap
			m.boardPRLoaded = true
		}
		return
	}
	m.boardPRLoading = true
	go func() {
		snap, err := prPort.Snapshot(ctx, hub.PullRequestQuery{})
		p.dispatch(func() {
			p.modes.boardPRLoading = false
			if err == nil {
				p.modes.boardPRs = snap
				p.modes.boardPRLoaded = true
			}
		})
	}()
}

func (p *NativePage) createWorkspaceBoardTask() {
	m := p.ensureModes()
	title := strings.TrimSpace(m.boardDraftTitle)
	if title == "" || m.boardCreating {
		return
	}
	m.boardProblem = ""
	binding := p.captureWorkspaceMode()
	ops := p.api().Operations
	if ops == nil {
		sess := hub.Session{
			ID:        fmt.Sprintf("board-%d", time.Now().UnixNano()),
			Title:     title,
			Workspace: p.workspace,
			UpdatedAt: time.Now().UnixMilli(),
		}
		p.prependBoardSession(sess, binding)
		m.boardDraftTitle = ""
		return
	}
	ctx := p.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	ws := p.workspace
	if !p.isHosted() {
		sess, err := ops.Create(ctx, title, ws)
		if err != nil {
			m.boardProblem = err.Error()
			return
		}
		p.prependBoardSession(sess, binding)
		m.boardDraftTitle = ""
		return
	}
	m.boardCreating = true
	go func() {
		sess, err := ops.Create(ctx, title, ws)
		p.dispatch(func() {
			p.modes.boardCreating = false
			if err != nil {
				p.modes.boardProblem = err.Error()
				return
			}
			p.prependBoardSession(sess, binding)
			p.modes.boardDraftTitle = ""
		})
	}()
}

func (p *NativePage) prependBoardSession(sess hub.Session, binding workspaceModeBinding) {
	if err := binding.bind(sess.ID); err != nil {
		p.modes.boardProblem = err.Error()
		p.recordFailedModeBinding(sess.ID, binding)
	}
	p.setBoardColumnOverride(sess.ID, "todo")
	for _, existing := range p.sessions {
		if existing.ID == sess.ID {
			return
		}
	}
	p.sessions = append([]hub.Session{sess}, p.sessions...)
}

func (p *NativePage) moveWorkspaceBoardCard(sessionID, targetCol string) {
	if !isValidBoardColumnID(targetCol) {
		return
	}
	p.setBoardColumnOverride(sessionID, targetCol)
}

func (p *NativePage) openWorkspaceBoardPRs() []hub.PullRequestItem {
	m := p.ensureModes()
	var open []hub.PullRequestItem
	for _, item := range m.boardPRs.Items {
		if item.State == "" || strings.EqualFold(item.State, "OPEN") {
			open = append(open, item)
		}
	}
	return open
}

func matchBoardCardPR(sess hub.Session, openPRs []hub.PullRequestItem) (hub.PullRequestItem, bool) {
	ws := strings.TrimSpace(sess.Workspace)
	if ws == "" || len(openPRs) == 0 {
		return hub.PullRequestItem{}, false
	}
	cleanWS := filepath.Clean(ws)
	base := strings.ToLower(filepath.Base(cleanWS))
	for _, pr := range openPRs {
		if pr.Workspace != "" && filepath.Clean(pr.Workspace) == cleanWS {
			return pr, true
		}
	}
	for _, pr := range openPRs {
		repo := strings.ToLower(strings.TrimSpace(pr.Repo))
		if repo == "" {
			continue
		}
		if repo == base || strings.HasSuffix(repo, "/"+base) {
			return pr, true
		}
	}
	return hub.PullRequestItem{}, false
}

// buildWorkspaceBoard renders the Rex-clean, Orca-grade 4-column Global
// Worktree Kanban Board (待办 / 进行中 / 评审中 / 完成) with inline quick-create,
// per-card column movement, 2px Work Rhythm bars, and live PR badges.
func (p *NativePage) buildWorkspaceBoard(c *ui.Context) {
	m := p.ensureModes()
	p.refreshWorkspaceBoardPRs()
	t := c.Theme()
	cols := p.classifyWorkspaceBoardColumns()
	openPRs := p.openWorkspaceBoardPRs()

	ui.Column(c.Key("workspace-board-root")).Label("Workspace board").Fill().MinHeight(0).Gap(12).Children(func() {
		// Header bar: Title + task count + live PR badge | inline + 新建任务 | 返回工作区
		ui.Row(c.Key("board-header")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Icon(c, workspaceIcon("panels-top-left")).Size(16, 16).TextColor(t.Accent).Shrink(0)
				ui.Text(c, "工作区板").FontSize(16).FontWeight(600).TextColor(t.Text).SingleLine()
				ui.Box(c).Padding(2, 7).Radius(8).Background(t.SurfaceHover).Children(func() {
					ui.Text(c, fmt.Sprintf("%d 项", len(p.sessions))).FontSize(11).FontWeight(500).TextColor(t.TextMuted).SingleLine()
				})
				if len(openPRs) > 0 {
					var tipParts []string
					for i, pr := range openPRs {
						if i >= 4 {
							tipParts = append(tipParts, fmt.Sprintf("+%d PR", len(openPRs)-i))
							break
						}
						tipParts = append(tipParts, fmt.Sprintf("#%d %s", pr.Number, pr.Title))
					}
					ui.Row(c.Key("board-pr-count")).Label(fmt.Sprintf("%d open pull requests", len(openPRs))).
						Tooltip(strings.Join(tipParts, "\n")).
						Padding(2, 8).Radius(8).Gap(4).AlignItems(ui.Center).
						Background(t.Accent.Alpha(0.14)).Children(func() {
						ui.Icon(c, workspaceIcon("git-branch")).Size(11, 11).TextColor(t.Accent)
						ui.Text(c, fmt.Sprintf("PR %d", len(openPRs))).FontSize(11).FontWeight(600).TextColor(t.Accent).SingleLine()
					})
				}
			})
			ui.Spacer(c)
			// Inline quick-create bar
			ui.Row(c.Key("board-quick-create-bar")).Gap(6).AlignItems(ui.Center).Children(func() {
				quickInput := workspaceControlInput(c, "board-quick-title", &m.boardDraftTitle).
					Label("新建看板任务标题").Placeholder("新任务标题…").
					Height(28).Width(210).Radius(8).Background(t.SurfaceHover.Alpha(0.6)).OnSubmit(p.createWorkspaceBoardTask)
				inputBorder := t.Border.Alpha(0.85)
				if quickInput.Focused() || quickInput.FocusVisible() {
					inputBorder = t.Accent
				} else if quickInput.Hovered() {
					inputBorder = t.Border
				}
				quickInput.DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, inputBorder, 8, 1)
				})
				disabled := strings.TrimSpace(m.boardDraftTitle) == "" || m.boardCreating
				workspaceControlIconButton(c, "board-quick-create", "新建任务", "plus", "primary", disabled).
					Height(28).OnClick(p.createWorkspaceBoardTask)
			})
		})

		if m.boardProblem != "" {
			ui.Text(c, m.boardProblem).Role(ui.RoleStatus).FontSize(12).TextColor(t.Danger).Wrap()
		}

		// 4 Kanban lanes
		ui.Row(c.Key("board-lanes")).Fill().MinHeight(0).Gap(12).Children(func() {
			for colIdx, col := range cols {
				colIdx, col := colIdx, col
				accent := col.accent(t)
				ui.Column(c.Key("lane:" + col.id)).Label("Lane " + col.title).Grow(1).Basis(0).MinWidth(170).FillHeight().MinHeight(0).
					Radius(10).Clip().Background(t.SurfaceHover.Alpha(0.48)).
					DrawOver(func(painter *ui.Painter, r ui.Rect) {
						painter.Stroke(r, t.Border.Alpha(0.78), 10, 1)
					}).Children(func() {
					// 2px crisp top accent bar clipped neatly to rounded column corners.
					ui.Box(c).FillWidth().Height(2).Background(accent)
					ui.Row(c).FillWidth().Padding(10, 12, 8, 12).Gap(6).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(accent)
						ui.Text(c, col.title).FontSize(12).FontWeight(600).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
						ui.Box(c).Padding(1, 7).Radius(8).Background(t.Surface).
							DrawOver(func(painter *ui.Painter, r ui.Rect) {
								painter.Stroke(r, t.Border.Alpha(0.65), 8, 1)
							}).Children(func() {
							ui.Text(c, fmt.Sprintf("%d", len(col.items))).FontSize(11).FontWeight(500).TextColor(t.TextMuted).SingleLine()
						})
					})
					ui.Scroll(c.Key("lane-scroll:" + col.id)).Fill().MinHeight(0).Children(func() {
						ui.Column(c).FillWidth().Padding(2, 10, 10, 10).Gap(8).Children(func() {
							if len(col.items) == 0 {
								ui.Column(c.Key("lane-empty:"+col.id)).FillWidth().Padding(18, 10).Radius(8).
									AlignItems(ui.Center).Justify(ui.Center).Children(func() {
									ui.Text(c, "暂无任务").FontSize(12).TextColor(t.TextMuted)
								})
								return
							}
							for _, sess := range col.items {
								p.buildWorkspaceBoardCard(c, sess, colIdx, col.id, openPRs)
							}
						})
					})
				})
			}
		})
	})
}

func (p *NativePage) buildWorkspaceBoardCard(c *ui.Context, sess hub.Session, colIdx int, colID string, openPRs []hub.PullRequestItem) {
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
	matchedPR, hasPR := matchBoardCardPR(sess, openPRs)
	rhythmSteps := p.boardCardRhythmSteps(sess, att, colID)

	card := ui.Column(c.Key("board-card-shell:"+sess.ID)).FillWidth().MinWidth(0).
		Padding(10, 12, 9, 12).Gap(6).Radius(12).Background(t.Surface)
	if t.Dark {
		card.Shadow(0, 4, 14, -4, ui.RGBA(0, 0, 0, .35))
	} else {
		card.Shadow(0, 2, 10, -3, ui.RGBA(15, 23, 42, .07))
	}
	borderColor := t.Border.Alpha(0.7)
	if card.Hovered() || card.FocusWithin() {
		borderColor = t.Accent.Alpha(0.55)
	}
	card.DrawOver(func(painter *ui.Painter, r ui.Rect) {
		painter.Stroke(r, borderColor, 12, 1)
	}).Children(func() {
		// Primary clickable area opens the session directly (kept separate from arrow buttons).
		bodyBtn := ui.ButtonBase(c.Key("board-card:" + sess.ID)).Label("Open board task " + title).
			FillWidth().MinWidth(0).Padding(0).Radius(6).Background(ui.Transparent).
			OnClick(func() {
				p.modes.kanbanOpen = false
				if p.selected != sess.ID {
					p.selectSession(sess.ID)
				} else {
					p.setPane("")
				}
			})
		bodyBtn.Children(func() {
			ui.Column(c).FillWidth().MinWidth(0).Gap(6).Children(func() {
				// Row 1: status dot + title
				ui.Row(c).FillWidth().MinWidth(0).Gap(6).AlignItems(ui.Center).Children(func() {
					dot := t.TextMuted.Alpha(0.55)
					switch {
					case att.Failed:
						dot = t.Danger
					case att.Approval || att.Question:
						dot = t.Warning
					case att.Running || colID == "working":
						dot = t.Warning
					case colID == "review":
						dot = t.Accent
					case colID == "done" || sess.Status == engine.Succeeded:
						dot = t.Success
					}
					ui.Box(c).Size(6, 6).Radius(3).Shrink(0).Background(dot)
					ui.Text(c, title).FontSize(13).FontWeight(500).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
				})
				// Row 2: repo pill + status badge + live PR badge
				ui.Row(c).FillWidth().MinWidth(0).Gap(5).Wrap().AlignItems(ui.Center).Children(func() {
					ui.Box(c).Padding(1, 6).Radius(5).Background(t.SurfaceHover).Children(func() {
						ui.Text(c, repoName).FontSize(11).TextColor(t.TextMuted).SingleLine()
					})
					switch {
					case att.Failed:
						ui.Box(c).Padding(1, 6).Radius(5).Background(t.Danger.Alpha(0.14)).Children(func() {
							ui.Text(c, "失败").FontSize(10).FontWeight(500).TextColor(t.Danger).SingleLine()
						})
					case att.Approval || att.Question:
						ui.Box(c).Padding(1, 6).Radius(5).Background(t.Warning.Alpha(0.16)).Children(func() {
							ui.Text(c, "待处理").FontSize(10).FontWeight(500).TextColor(t.Warning).SingleLine()
						})
					case att.Running:
						ui.Box(c).Padding(1, 6).Radius(5).Background(t.Accent.Alpha(0.14)).Children(func() {
							ui.Text(c, "运行中").FontSize(10).FontWeight(500).TextColor(t.Accent).SingleLine()
						})
					}
					if hasPR {
						prColor := t.Accent
						if matchedPR.Mergeable == "CONFLICTING" || matchedPR.CI.State == "failure" {
							prColor = t.Danger
						} else if matchedPR.ReviewStatus == "approved" {
							prColor = t.Success
						}
						ui.Row(c.Key("board-card-pr:"+sess.ID)).Tooltip(matchedPR.Title).
							Padding(1, 6).Radius(5).Gap(3).AlignItems(ui.Center).
							Background(prColor.Alpha(0.14)).Children(func() {
							ui.Icon(c, workspaceIcon("git-branch")).Size(10, 10).TextColor(prColor)
							ui.Text(c, fmt.Sprintf("#%d", matchedPR.Number)).FontSize(10).FontWeight(600).TextColor(prColor).SingleLine()
						})
					}
				})
			})
		})

		// Row 3: 2px Work Rhythm bar (on active/review/completed cards) + quick-move arrows (← / →)
		ui.Row(c.Key("board-card-footer:" + sess.ID)).FillWidth().MinWidth(0).Height(20).Gap(4).AlignItems(ui.Center).Children(func() {
			if len(rhythmSteps) > 0 {
				buildWorkRhythmBar(c, "board-rhythm:"+sess.ID, rhythmSteps)
			}
			ui.Spacer(c)
			if colIdx > 0 {
				prevCol := boardColumnOrder[colIdx-1]
				leftBtn := ui.ButtonBase(c.Key("board-move-left:"+sess.ID)).
					Label("Move board task left "+sess.ID).Tooltip("移至上一列").
					Size(20, 20).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
					OnClick(func() { p.moveWorkspaceBoardCard(sess.ID, prevCol) })
				if leftBtn.Pressed() {
					leftBtn.Background(workspaceToolbarPressFill(c))
				} else if leftBtn.Hovered() || leftBtn.FocusVisible() {
					leftBtn.Background(workspaceToolbarHoverFill(c))
				}
				leftBtn.Children(func() {
					fg := navigationSecondary(c)
					if leftBtn.Hovered() || leftBtn.FocusVisible() || leftBtn.Pressed() {
						fg = t.Text
					}
					ui.Icon(c, workspaceIcon("chevron-left")).Size(12, 12).TextColor(fg)
				})
			}
			if colIdx < len(boardColumnOrder)-1 {
				nextCol := boardColumnOrder[colIdx+1]
				rightBtn := ui.ButtonBase(c.Key("board-move-right:"+sess.ID)).
					Label("Move board task right "+sess.ID).Tooltip("移至下一列").
					Size(20, 20).Radius(5).AlignItems(ui.Center).Justify(ui.Center).
					OnClick(func() { p.moveWorkspaceBoardCard(sess.ID, nextCol) })
				if rightBtn.Pressed() {
					rightBtn.Background(workspaceToolbarPressFill(c))
				} else if rightBtn.Hovered() || rightBtn.FocusVisible() {
					rightBtn.Background(workspaceToolbarHoverFill(c))
				}
				rightBtn.Children(func() {
					fg := navigationSecondary(c)
					if rightBtn.Hovered() || rightBtn.FocusVisible() || rightBtn.Pressed() {
						fg = t.Text
					}
					ui.Icon(c, workspaceIcon("chevron-right")).Size(12, 12).TextColor(fg)
				})
			}
		})
	})
}

func (p *NativePage) boardCardRhythmSteps(sess hub.Session, att sessionAttention, colID string) []workRhythmStep {
	if sess.ID == p.selected && len(p.transcriptBlocks) > 0 {
		var steps []workRhythmStep
		for _, row := range p.transcriptRows {
			blk, ok := p.transcriptBlocks[row.ID]
			if !ok {
				continue
			}
			switch blk.Kind {
			case product.BlockKindTool:
				kind := workRhythmRead
				name := strings.ToLower(blk.Name)
				switch {
				case strings.Contains(name, "edit") || strings.Contains(name, "write") || strings.Contains(name, "patch"):
					kind = workRhythmEdit
				case strings.Contains(name, "exec") || strings.Contains(name, "bash") || strings.Contains(name, "shell") || strings.Contains(name, "run"):
					kind = workRhythmExec
				}
				steps = append(steps, workRhythmStep{Kind: kind, Failed: blk.Status == product.BlockStatusFailed})
			case product.BlockKindReply:
				steps = append(steps, workRhythmStep{Kind: workRhythmThink})
			}
		}
		if len(steps) > 0 {
			return steps
		}
	}
	switch {
	case att.Failed:
		return []workRhythmStep{
			{Kind: workRhythmThink}, {Kind: workRhythmRead}, {Kind: workRhythmEdit},
			{Kind: workRhythmExec, Failed: true},
		}
	case colID == "working" || att.Running:
		return []workRhythmStep{
			{Kind: workRhythmThink}, {Kind: workRhythmRead}, {Kind: workRhythmRead},
			{Kind: workRhythmEdit}, {Kind: workRhythmExec},
		}
	case colID == "review" || att.Approval || att.Question || att.Unread:
		return []workRhythmStep{
			{Kind: workRhythmThink}, {Kind: workRhythmRead}, {Kind: workRhythmEdit},
			{Kind: workRhythmEdit}, {Kind: workRhythmExec}, {Kind: workRhythmThink},
		}
	case colID == "done" || sess.Status == engine.Succeeded:
		return []workRhythmStep{
			{Kind: workRhythmThink}, {Kind: workRhythmRead}, {Kind: workRhythmEdit},
			{Kind: workRhythmExec}, {Kind: workRhythmRead}, {Kind: workRhythmEdit},
			{Kind: workRhythmExec},
		}
	default:
		return nil
	}
}

func (p *NativePage) classifyWorkspaceBoardColumns() []workspaceBoardColumn {
	cols := []workspaceBoardColumn{
		{id: "todo", title: "待办", accent: func(t *ui.Theme) ui.Color { return t.TextMuted }},
		{id: "working", title: "进行中", accent: func(t *ui.Theme) ui.Color { return t.Warning }},
		{id: "review", title: "评审中", accent: func(t *ui.Theme) ui.Color { return t.Accent }},
		{id: "done", title: "完成", accent: func(t *ui.Theme) ui.Color { return t.Success }},
	}
	colIndex := map[string]int{"todo": 0, "working": 1, "review": 2, "done": 3}
	for _, sess := range p.sessions {
		if override := p.boardColumnOverride(sess.ID); override != "" {
			if idx, ok := colIndex[override]; ok {
				cols[idx].items = append(cols[idx].items, sess)
				continue
			}
		}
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
