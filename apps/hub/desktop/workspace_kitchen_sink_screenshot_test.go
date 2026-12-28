//go:build desktop

package hubdesktop

import (
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func saveKitchenSinkPNG(t *testing.T, view *ui.Tester, dir, name string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	encodeErr := png.Encode(f, view.Image())
	closeErr := f.Close()
	if encodeErr != nil || closeErr != nil {
		t.Fatal(encodeErr, closeErr)
	}
}

func kitchenInt(n int) *int { return &n }

func kitchenSpan(ms int64) product.TimeSpan {
	return product.TimeSpan{Start: 1000, End: 1000 + ms}
}

func TestConversationKitchenSinkScreenshots(t *testing.T) {
	dir := os.Getenv("ALVA_KITCHEN_SINK_DIR")
	if dir == "" {
		t.Skip("set ALVA_KITCHEN_SINK_DIR to generate full conversation UI review boards")
	}

	p, session := ailoomPageFixture(t)
	p.selected = session.ID
	p.detail = hub.Detail{
		Session: hub.Session{
			ID:             session.ID,
			Title:          "全状态 UI 总览评审（主对话窗口所有元素与状态）",
			Workspace:      session.Workspace,
			ActiveBranchID: "branch-main",
			Status:         engine.Succeeded,
			ForkedFrom:     &hub.ForkOrigin{SessionID: "sess-origin", Title: "上一轮设计评审", EventSequence: 12},
		},
		Branches: []hub.Branch{{ID: "branch-main", SessionID: session.ID, NativeSessionID: "native-1", Target: hub.Target{EngineID: "claude", ModelID: "claude-sonnet-4-6"}}},
	}
	p.sessions = []hub.Session{p.detail.Session}
	p.transcriptBlocks = map[string]product.Block{}
	p.transcriptTools = map[string]transcriptTool{}
	p.toolBlocks = workspaceToolBlocks{
		scope:    p.toolScope(),
		epoch:    1,
		expanded: map[string]bool{},
		bodies:   map[string]*workspaceToolBody{},
		diffs:    map[string]workspaceToolDiff{},
	}
	p.process = workspaceProcessState{
		scope:     p.toolScope(),
		groups:    map[string]*workspaceProcessGroup{},
		rowGroups: map[string]string{},
		expanded:  map[string]bool{},
		anchors:   map[string]string{},
	}
	p.thread.switches = map[string]product.VersionSwitch{
		"turn-v": {TurnID: "turn-v", Index: 2, Count: 3, Choices: []product.VersionChoice{{LineID: "l1"}, {LineID: "l2"}, {LineID: "l3"}}},
	}

	addBlock := func(b product.Block) view.Message {
		b.SessionID = session.ID
		b.NativeSessionID = "native-1"
		p.transcriptBlocks[b.ID] = b
		if b.Kind == product.BlockKindTool {
			p.transcriptTools[b.ID] = transcriptToolOf(b)
		}
		return transcriptRow(b)
	}

	// --- Tool blocks across all kinds & statuses ---
	cmdOK := addBlock(product.Block{
		ID: "ks-cmd-ok", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Span: kitchenSpan(840), Text: "ok  github.com/QuincySx/Alva/apps/hub/desktop  2.477s\nPASS",
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test -tags desktop ./apps/hub/desktop", ExitCode: kitchenInt(0)}, Name: "shell", Body: product.ToolBodyText},
	})
	p.toolBlocks.expanded[cmdOK.ID] = true

	cmdFail := addBlock(product.Block{
		ID: "ks-cmd-fail", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusFailed,
		Span: kitchenSpan(12300), Text: "FAIL: TestWorkspaceProcess\nexpected height 22, got 24",
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test ./apps/hub/desktop", ExitCode: kitchenInt(2)}, Name: "shell", Body: product.ToolBodyText},
	})
	cmdRun := addBlock(product.Block{
		ID: "ks-cmd-run", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusRunning,
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolCommand, Command: "tools/qa/check.sh screenshots"}, Name: "shell", Body: product.ToolBodyText},
	})
	cmdWait := addBlock(product.Block{
		ID: "ks-cmd-wait", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusWaiting,
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolCommand, Command: "rm -rf build/cache && rebuild"}, Name: "shell", Body: product.ToolBodyText},
	})
	cmdStop := addBlock(product.Block{
		ID: "ks-cmd-stop", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCancelled,
		Span: kitchenSpan(4200),
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolCommand, Command: "tail -f build/qa/dev.log"}, Name: "shell", Body: product.ToolBodyText},
	})

	readOK := addBlock(product.Block{
		ID: "ks-read-ok", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Span: kitchenSpan(90), Text: "func workspaceProcessLabel(group *workspaceProcessGroup) string {\n\t// 渲染过程组折叠摘要\n}",
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolRead, Path: filepath.Join(session.Workspace, "apps/hub/desktop/workspace_process_desktop.go")}, Name: "read_file", Body: product.ToolBodyText, Jump: product.ToolJumpFile},
	})
	p.toolBlocks.expanded[readOK.ID] = true

	editDiff := addBlock(product.Block{
		ID: "ks-edit-diff", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Span: kitchenSpan(210),
		Tool: &product.ToolView{
			ToolDisplay: engine.ToolDisplay{
				Kind:        engine.ToolEdit,
				Path:        filepath.Join(session.Workspace, "apps/hub/desktop/workspace_tool_blocks_desktop.go"),
				Files:       2,
				Added:       kitchenInt(23),
				Removed:     kitchenInt(11),
				FileReceipt: &engine.FileChangeReceipt{Applied: 2},
				Diff: &engine.ToolDiff{
					Old:     "ui.ButtonBase(c).Padding(2, 6).TextColor(color)\nui.Text(c, receipt).TextColor(color)",
					New:     "ui.ButtonBase(c).Padding(2, 6).MarginStart(-6).TextColor(labelColor)\nui.Text(c, receipt).FontFeatures(\"tnum\").TextColor(receiptColor)",
					Partial: true,
				},
			},
			Name: "edit_file", Body: product.ToolBodyText, Jump: product.ToolJumpFile,
		},
	})
	p.toolBlocks.expanded[editDiff.ID] = true

	searchOK := addBlock(product.Block{
		ID: "ks-search-ok", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Span: kitchenSpan(140),
		Tool: &product.ToolView{
			ToolDisplay: engine.ToolDisplay{
				Kind:        engine.ToolSearch,
				Query:       "workspaceProcessLabel",
				Matches:     kitchenInt(4),
				MoreMatches: true,
				Results: []engine.ToolMatch{
					{Path: "apps/hub/desktop/workspace_process_desktop.go", Line: 204, Text: "func workspaceProcessLabel(group *workspaceProcessGroup) string"},
					{Path: "apps/hub/desktop/workspace_process_desktop_test.go", Line: 328, Text: "{workspaceProcessGroup{...}, \"工作了 12s\"}"},
				},
			},
			Name: "grep", Body: product.ToolBodyText,
		},
	})
	p.toolBlocks.expanded[searchOK.ID] = true

	skillOK := addBlock(product.Block{
		ID: "ks-skill", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Span: kitchenSpan(40),
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolSkill, Skill: "ui-design-craft", Path: "references/visual-craft.md"}, Name: "use_skill", Body: product.ToolBodyText},
	})
	otherOK := addBlock(product.Block{
		ID: "ks-other", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Span: kitchenSpan(70),
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolOther}, Name: "读取项目资料", Body: product.ToolBodyText},
	})

	agentRun := addBlock(product.Block{
		ID: "ks-agent-run", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusRunning,
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolSubagent, Task: "审计跨模块安全边界与并发锁序"}, Name: "invoke_subagent", Body: product.ToolBodyText, Jump: product.ToolJumpChild},
	})
	agentFail := addBlock(product.Block{
		ID: "ks-agent-fail", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusFailed,
		Text: "子会话超时（15s），未收到最终回复。",
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolSubagent, Task: "验证远程 relay 连接保活"}, Name: "invoke_subagent", Body: product.ToolBodyText, Jump: product.ToolJumpChild},
	})
	p.toolBlocks.expanded[agentFail.ID] = true

	todoOld := addBlock(product.Block{
		ID: "ks-todo-old", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted,
		Tool: &product.ToolView{ToolDisplay: engine.ToolDisplay{Kind: engine.ToolTodo}, Superseded: true, Name: "todo", Body: product.ToolBodyText},
	})
	todoNow := addBlock(product.Block{
		ID: "ks-todo-now", Kind: product.BlockKindTool, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusRunning,
		Tool: &product.ToolView{
			ToolDisplay: engine.ToolDisplay{
				Kind: engine.ToolTodo,
				Todos: []engine.TodoItem{
					{Text: "对齐执行过程折叠标题与左轴导轨", Status: engine.TodoCompleted},
					{Text: "分层着色工具 5 种执行状态 + 等宽计时", Status: engine.TodoInProgress},
					{Text: "生成全状态可视化 Review 图板", Status: engine.TodoPending},
				},
			},
			Name: "todo", Body: product.ToolBodyText,
		},
	})

	// Commentary before the process group
	noteBlock := addBlock(product.Block{
		ID: "ks-note", Kind: product.BlockKindReply, TurnID: "t1", AttemptID: "a1", Phase: engine.MessageCommentary,
		Status: product.BlockStatusCompleted, Text: "先核对工具折叠行与过程组导轨在窄窗下的对齐情况。",
	})

	// Process groups (all states collapsed + 1 expanded)
	p.process.groups["proc-open"] = &workspaceProcessGroup{turn: "t1", attempt: "a1", entries: []string{otherOK.ID}, status: product.BlockStatusCompleted, span: kitchenSpan(12400), timed: true}
	p.process.rowGroups[otherOK.ID] = "proc-open"
	p.process.expanded["proc-open"] = true
	p.process.groups["proc-run"] = &workspaceProcessGroup{turn: "t2", attempt: "a2", entries: []string{otherOK.ID}, status: product.BlockStatusRunning}
	p.process.groups["proc-done"] = &workspaceProcessGroup{turn: "t3", attempt: "a3", entries: []string{otherOK.ID}, status: product.BlockStatusCompleted}
	p.process.groups["proc-fail"] = &workspaceProcessGroup{turn: "t4", attempt: "a4", entries: []string{otherOK.ID}, status: product.BlockStatusFailed, span: kitchenSpan(4100), timed: true}
	p.process.groups["proc-stop"] = &workspaceProcessGroup{turn: "t5", attempt: "a5", entries: []string{otherOK.ID}, status: product.BlockStatusCancelled}
	p.process.groups["proc-wait"] = &workspaceProcessGroup{turn: "t6", attempt: "a6", entries: []string{otherOK.ID}, status: product.BlockStatusWaiting}
	// Keep all section-03 tool rows flagged inside a rail so the board mirrors real expanded layout.
	for _, id := range []string{cmdRun.ID, cmdWait.ID, cmdStop.ID, cmdFail.ID, cmdOK.ID, readOK.ID, editDiff.ID, searchOK.ID, skillOK.ID} {
		p.process.rowGroups[id] = "proc-open"
	}

	// User rows
	uNormal := addBlock(product.Block{ID: "ks-u1", Kind: product.BlockKindUser, TurnID: "turn-v", Status: product.BlockStatusCompleted, Text: "把主对话窗口所有可能出现的状态一次性铺出来，我要整体 Review。"})
	uInterject := addBlock(product.Block{ID: "ks-u2", Kind: product.BlockKindUser, TurnID: "t1", Name: "interjection", Status: product.BlockStatusCompleted, Text: "顺便把暗色模式也一起放进去。"})

	// Assistant rows
	aReply := addBlock(product.Block{ID: "ks-a1", Kind: product.BlockKindReply, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted, Text: "已整理完主对话窗口全部组件与状态。\n\n- **对齐**：导轨线、过程注释与工具行共轴\n- **排版**：计时与数字统一开启 `tnum` 等宽"})
	aTrunc := addBlock(product.Block{ID: "ks-a2", Kind: product.BlockKindReply, TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusCompleted, Truncated: true, Text: "这是一条超长回复截断示例的开头部分…"})
	aFail := addBlock(product.Block{ID: "ks-a3", Kind: product.BlockKindStatus, Name: "error", TurnID: "t1", AttemptID: "a1", Status: product.BlockStatusFailed, Text: workspaceErrorText("rate_limited: model endpoint returned HTTP 429")})

	// Context compaction rows (all 4 states)
	ctxOK := addBlock(product.Block{ID: "ks-ctx-ok", Kind: product.BlockKindStatus, Status: product.BlockStatusCompleted, Ref: &engine.Reference{Sequence: 42}, Context: &engine.ContextCompaction{Status: engine.ContextCompacted, Trigger: "manual", Messages: 18, FromSequence: 1, ThroughSequence: 38}})
	ctxSkip := addBlock(product.Block{ID: "ks-ctx-skip", Kind: product.BlockKindStatus, Status: product.BlockStatusCompleted, Context: &engine.ContextCompaction{Status: engine.ContextCompactionSkipped}})
	ctxCorrupt := addBlock(product.Block{ID: "ks-ctx-corrupt", Kind: product.BlockKindStatus, Status: product.BlockStatusFailed, Context: &engine.ContextCompaction{Status: engine.ContextSummaryCorrupt}})
	ctxFail := addBlock(product.Block{ID: "ks-ctx-fail", Kind: product.BlockKindStatus, Status: product.BlockStatusFailed, Context: &engine.ContextCompaction{Status: "failed"}})

	// Settled interaction rows
	settledAllow := addBlock(product.Block{ID: "ks-int-allow", Kind: product.BlockKindInteraction, Status: product.BlockStatusCompleted, Interaction: &product.InteractionView{Kind: product.InteractionKindPermission, State: product.InteractionAllowed, Tool: &engine.ToolDisplay{Kind: engine.ToolCommand, Command: "go test ./..."}}})
	settledDeny := addBlock(product.Block{ID: "ks-int-deny", Kind: product.BlockKindInteraction, Status: product.BlockStatusCompleted, Interaction: &product.InteractionView{Kind: product.InteractionKindPermission, State: product.InteractionDenied, Tool: &engine.ToolDisplay{Kind: engine.ToolEdit, Path: "/etc/hosts"}}})
	settledAns := addBlock(product.Block{ID: "ks-int-ans", Kind: product.BlockKindInteraction, Status: product.BlockStatusCompleted, Interaction: &product.InteractionView{Kind: product.InteractionKindQuestion, State: product.InteractionAnswered, Questions: []product.InteractionQuestion{{ID: "q1", Text: "选择主题配色？"}}, Answers: []product.InteractionAnswer{{QuestionID: "q1", Choices: []string{"Option A 冷静中性"}}}}})
	settledExp := addBlock(product.Block{ID: "ks-int-exp", Kind: product.BlockKindInteraction, Status: product.BlockStatusCompleted, Interaction: &product.InteractionView{Kind: product.InteractionKindPermission, State: product.InteractionExpired, Effect: engine.EffectNetwork}})
	settledCan := addBlock(product.Block{ID: "ks-int-can", Kind: product.BlockKindInteraction, Status: product.BlockStatusCompleted, Interaction: &product.InteractionView{Kind: product.InteractionKindPermission, State: product.InteractionCancelled, Tool: &engine.ToolDisplay{Kind: engine.ToolCommand, Command: "npm run build"}}})

	// Pending actionable permission card (placed in cards.actions)
	permRow := addBlock(product.Block{
		ID: "ks-int-pending", Kind: product.BlockKindInteraction, Status: product.BlockStatusWaiting,
		Interaction: &product.InteractionView{
			Kind:   product.InteractionKindPermission,
			State:  product.InteractionWaiting,
			Tool:   &engine.ToolDisplay{Kind: engine.ToolCommand, Command: "git push origin feat/m1-message-stream"},
			Name:   "run_command",
			Detail: "git push origin feat/m1-message-stream\n# 推送本地已验证提交至远端 SSH 仓库",
		},
	})
	p.interactionCards = workspaceInteractionCards{
		scope:           p.toolScope(),
		actions:         map[string]product.Interaction{permRow.ID: {View: *p.transcriptBlocks[permRow.ID].Interaction}},
		drafts:          map[string]*workspaceInteractionDraft{},
		reads:           map[string]workspaceInteractionRead{},
		problem:         map[string]string{},
		expandedDetails: map[string]bool{},
	}
	// Make sure Interaction.Key() is deterministic/non-empty via Interaction's own behavior;
	// buildWorkspaceInteractionCard renders directly when actionable && Waiting.

	// Queue items
	p.thread.session = session.ID
	p.thread.notice = "插话未能送达，已转为排队"
	p.thread.items = []hub.PendingInput{
		{ID: "q1", SessionID: session.ID, Text: "补一条暗色模式截图对比", State: hub.PendingQueued},
		{ID: "q2", SessionID: session.ID, Text: "先跑架构边界检查再构建", State: hub.PendingInterjecting},
		{ID: "q3", SessionID: session.ID, Text: "检查 429 冷却提示样式", State: hub.PendingUncertain, Error: "插话超时，可能已送达模型，不会自动重发"},
	}

	sectionHeader := func(c *ui.Context, title string) {
		t := c.Theme()
		ui.Row(c.Key("sec:"+title)).FillWidth().AlignItems(ui.Center).Gap(8).Padding(10, 0, 2, 0).Children(func() {
			ui.Text(c, title).FontSize(11).FontWeight(600).TextColor(t.Accent).SingleLine().Shrink(0)
			ui.Box(c).Grow(1).Height(1).Background(t.Border.Alpha(.55))
		})
	}

	renderBoard := func(c *ui.Context) {
		t := c.Theme()
		ui.Column(c.Key("ks-root")).Fill().Background(t.Background).Padding(6).Children(func() {
			ui.Column(c.Key("ks-surface")).Fill().Background(t.Surface).Radius(theme.RadiusPane).Border(1, t.Border).Clip().Children(func() {
				p.workspaceShortcuts(c, false, false)
				ui.Column(c.Key("ks-body")).FillWidth().MaxWidth(820).AlignSelf(ui.Center).Padding(12, 24, 16, 24).Gap(6).Children(func() {
					p.buildWorkspaceForkBanner(c)

					sectionHeader(c, "01 · 用户消息（多版本 ‹2/3› / 普通 / 插话）")
					p.buildWorkspaceUserTurn(c.Key("u1"), uNormal)
					p.buildWorkspaceUserTurn(c.Key("u2"), uInterject)

					sectionHeader(c, "02 · 执行过程组（全部折叠状态 + 展开导轨）")
					for _, pid := range []string{"proc-run", "proc-done", "proc-fail", "proc-stop", "proc-wait", "proc-open"} {
						if pid == "proc-open" {
							p.buildWorkspaceTranscriptMessage(c.Key("note"), noteBlock, p.transcriptBinding(), nil)
						}
						p.buildWorkspaceProcess(c.Key(pid), pid)
					}

					sectionHeader(c, "03 · 工具块全类型 × 全状态（命令 / 读取 / 修改 Diff / 搜索 / Skill / 通用）")
					ui.Column(c.Key("ks-tools")).FillWidth().Padding(0, 0, 0, 18).Gap(4).
						DrawOver(func(pt *ui.Painter, r ui.Rect) {
							pt.Fill(ui.Rect{X: r.X + 6, Y: r.Y, W: 1, H: max(0, r.H-4)}, t.Border.Alpha(.55), 0)
						}).Children(func() {
						for _, row := range []view.Message{cmdRun, cmdWait, cmdStop, cmdFail, cmdOK, readOK, editDiff, searchOK, skillOK, otherOK} {
							p.buildWorkspaceToolBlock(c.Key(row.ID), row, p.transcriptTools[row.ID], p.transcriptBinding())
						}
					})

					sectionHeader(c, "04 · 特殊工具卡片（子 Agent 卡 + 待办清单）")
					p.buildWorkspaceToolBlock(c.Key(agentRun.ID), agentRun, p.transcriptTools[agentRun.ID], p.transcriptBinding())
					p.buildWorkspaceToolBlock(c.Key(agentFail.ID), agentFail, p.transcriptTools[agentFail.ID], p.transcriptBinding())
					p.buildWorkspaceToolBlock(c.Key(todoOld.ID), todoOld, p.transcriptTools[todoOld.ID], p.transcriptBinding())
					p.buildWorkspaceToolBlock(c.Key(todoNow.ID), todoNow, p.transcriptTools[todoNow.ID], p.transcriptBinding())

					sectionHeader(c, "05 · 助手回复（正文 / 截断提示 / 模型错误）")
					p.buildWorkspaceTranscriptMessage(c.Key(aReply.ID), aReply, p.transcriptBinding(), nil)
					p.buildWorkspaceTranscriptMessage(c.Key(aTrunc.ID), aTrunc, p.transcriptBinding(), nil)
					p.buildWorkspaceTranscriptMessage(c.Key(aFail.ID), aFail, p.transcriptBinding(), nil)

					sectionHeader(c, "06 · 上下文压缩状态（4 种）")
					for _, row := range []view.Message{ctxOK, ctxSkip, ctxCorrupt, ctxFail} {
						p.buildWorkspaceContextStatus(c.Key(row.ID), row.ID, p.transcriptBlocks[row.ID])
					}

					sectionHeader(c, "07 · 审批与问答（历史单行态 + 待处理置顶卡）")
					for _, row := range []view.Message{settledAllow, settledDeny, settledAns, settledExp, settledCan} {
						p.buildWorkspaceInteractionCard(c.Key(row.ID), row, p.transcriptBlocks[row.ID])
					}
					p.buildWorkspaceInteractionCard(c.Key(permRow.ID), permRow, p.transcriptBlocks[permRow.ID])

					sectionHeader(c, "08 · 排队卡片编辑态（原位编辑 + 取消 / 保存）")
					p.thread.queueEditID = "q1"
					p.thread.queueEditText = "补一条暗色模式截图对比（顺便核对间距）"
					p.buildWorkspaceQueue(c.Key("q-edit-demo"))
					p.thread.queueEditID = ""
					p.thread.queueEditText = ""

					sectionHeader(c, "09 · 输入框（3 张排队卡片紧压在输入框顶部下方）")
					p.thread.notice = ""
					p.buildWorkspaceComposer(c)
					p.thread.notice = "插话未能送达，已转为排队"
				})
			})
		})
	}

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		p.applyPreferences(c)
		p.drainUpdates()
		renderBoard(c)
	}, 960, 3220)
	for _, mode := range []struct {
		dark bool
		file string
	}{
		{false, "conversation-states-light.png"},
		{true, "conversation-states-dark.png"},
	} {
		tester.SetDark(mode.dark)
		tester.Frame()
		tester.Frame()
		saveKitchenSinkPNG(t, tester, dir, mode.file)
	}
	_ = time.Second
}
