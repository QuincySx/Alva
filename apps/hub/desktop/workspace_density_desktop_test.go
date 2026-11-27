// INPUT: One normal Foundation scale and dense native task projections at fixed window sizes.
// OUTPUT: Measured navigation/control capacity plus opt-in 960/1440 light/dark workbench and process frames with deterministic review copy.
// POS: [L7 Hub UI tests] Uses deterministic temporary fixtures; never sends or reads user files.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceNormalDensityFitsTaskNavigationAndScope(t *testing.T) {
	for _, size := range []struct{ w, h int }{{1240, 850}, {1547, 932}} {
		t.Run(fmt.Sprintf("%dx%d", size.w, size.h), func(t *testing.T) {
			service, requests := fixture(t)
			p := NewNativePage(service)
			titles := []string{"整理项目资料与设计决策", "检查模型连接与工具结果", "审查工作区变更", "继续上次的研究任务"}
			for i := range 40 {
				p.sessions = append(p.sessions, hub.Session{ID: fmt.Sprintf("density-%02d", i), Title: fmt.Sprintf("%s %02d", titles[i%len(titles)], i+1), Status: engine.Outcome("completed")})
			}
			tester := ui.NewTester(workspaceStaticView(p), size.w, size.h)
			tester.SetTitleBar(ui.TitleBar{Height: 52, Left: 86})
			tester.SetDark(true)
			get := func(label string) ui.Rect {
				t.Helper()
				r, ok := tester.Find(label)
				if !ok {
					t.Fatal("missing density control", label)
				}
				return r
			}
			task, settings, caption := get("New session"), get("Open settings"), get("最近")
			if task.H != 28 || settings.W != 28 || settings.H != 28 || caption.H != 20.5 {
				t.Fatal("normal control or caption scale drifted", task, settings, caption)
			}
			visible := 0
			for _, session := range p.sessions {
				r, ok := tester.Find(p.sessionLabel(session))
				if ok && r.H > 28 {
					t.Fatal("navigation row is oversized", r)
				}
				if ok && r.W > 0 && r.H == 28 && r.Y+r.H <= settings.Y-4 && r.Y >= 48 {
					visible++
				}
			}
			if visible < 16 {
				t.Fatal("normal viewport still wastes the task list", visible)
			}
			t.Logf("%dx%d: %d fully visible task rows; normal text13, row28, control32, action28", size.w, size.h, visible)
			renderDensityReview(t, tester, fmt.Sprintf("normal-home-%dx%d.png", size.w, size.h))
			p.settingsScope.destination = "resources"
			p.settingsScope.page.Sessions = append([]hub.Session(nil), p.sessions[:16]...)
			p.pane = "workspace-scope"
			tester.Frame()
			search, back, header := get("Find scope session"), get("Cancel scope selection"), get("Workspace header")
			if search.H != 32 || search.W > 760 || back.H != 28 || back.Y+back.H/2 != header.Y+header.H/2 {
				t.Fatal("scope chooser lost bounded normal-density controls", search, back, header)
			}
			if tester.HasText("选择已保存的任务后，打开它的文件与任务。") {
				t.Fatal("redundant chooser description returned")
			}
			if len(requests) != 0 || service.Runtime.HasActive() {
				t.Fatal("density rendering executed a model request")
			}
			renderDensityReview(t, tester, fmt.Sprintf("normal-scope-%dx%d.png", size.w, size.h))
		})
	}
}

func renderDensityReview(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_DENSITY_REVIEW_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	if err := png.Encode(f, tester.Image()); err != nil {
		f.Close()
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

func TestWorkspaceNavigationRowsShareHoverAndSelection(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprint(dark), func(t *testing.T) {
			service := durableWorkspaceService(t)
			scope := installWorkspaceDeveloperFixture(t, service)
			session, err := service.Create(t.Context(), "整理项目资料", "")
			if err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(service)
			p.ctx = t.Context()
			var base, hover, selection ui.Color
			var rows ui.ListState
			tester := ui.NewTester(func(c *ui.Context) {
				c.DisableAnimations()
				p.applyPreferences(c)
				palette := workspacePalette(c)
				base, hover, selection = palette.subtle, palette.hover, palette.selection
				ui.Column(c).Fill().Padding(8).Background(base).Children(func() {
					ui.List(c, &rows, 2, func(i int) {
						if i == 0 {
							p.buildWorkspaceNavigationSession(c, session, true, "review-session", 0)
							return
						}
						p.buildSidebarWorktree(c, workspaceNavigationRow{key: "review-worktree", label: "main", worktree: hub.DeveloperWorktree{RepositoryID: scope.RepositoryID, Path: scope.Path}})
					}).Grow(1).Gap(4)
				})
			}, 220, 160)
			tester.SetDark(dark)
			find := func(label string) ui.Rect {
				t.Helper()
				r, ok := tester.Find(label)
				if !ok {
					t.Fatal("missing row action", label)
				}
				return r
			}
			assertFill := func(left, right ui.Rect, want ui.Color) {
				t.Helper()
				for _, x := range []float32{left.X + 3, right.X + right.W - 3} {
					got := tester.Image().RGBAAt(int(x), int(left.Y+left.H/2))
					if got.R != want.R || got.G != want.G || got.B != want.B {
						t.Fatal("row background split between sibling actions", got, want)
					}
				}
			}
			move := func(r ui.Rect) { tester.Move(r.X+r.W/2, r.Y+r.H/2) }
			main, more := find(p.sessionLabel(session)), find("Session actions "+session.ID)
			assertFill(main, more, base)
			move(main)
			assertFill(main, more, hover)
			move(more)
			assertFill(main, more, hover)
			saveChatScreenshot(t, tester, fmt.Sprintf("sidebar-session-row-hover-dark=%t.png", dark))
			connectionClick(t, tester, "Session actions "+session.ID)
			if p.selected != "" {
				t.Fatal("More selected the task")
			}
			tester.Key(0, ui.KeyEscape)
			arrowLabel := "Toggle worktree sessions " + scope.RepositoryID + " " + scope.Path
			worktree, arrow := find("main"), find(arrowLabel)
			move(worktree)
			assertFill(worktree, arrow, hover)
			move(arrow)
			assertFill(worktree, arrow, hover)
			saveChatScreenshot(t, tester, fmt.Sprintf("sidebar-worktree-row-hover-dark=%t.png", dark))
			connectionClick(t, tester, arrowLabel)
			if !p.sidebarTabsOpen(scope) || p.workspaces.scope != (hub.WorktreeScope{}) || p.selected != "" {
				t.Fatal("disclosure navigated instead of independently opening the children")
			}
			p.toggleSidebarTabs(scope)
			p.selected, p.workspaces.scope = session.ID, scope
			tester.Move(210, 140)
			tester.Frame()
			assertFill(main, more, selection)
			assertFill(worktree, arrow, selection)
			saveChatScreenshot(t, tester, fmt.Sprintf("sidebar-selected-rows-dark=%t.png", dark))
			if service.Runtime.HasActive() {
				t.Fatal("sidebar feedback executed a task")
			}
		})
	}
}

// The copy below is deterministic design-review content, never live task facts.
func TestWorkspaceWorkbenchReviewFrames(t *testing.T) {
	for _, width := range []int{960, 1440} {
		for _, dark := range []bool{false, true} {
			t.Run(fmt.Sprintf("%d-dark=%t", width, dark), func(t *testing.T) {
				p, inspector, _ := transcriptPageFixture(t, false, false)
				p.detail.Session.Title = "梳理登录表单与验证边界"
				p.sessions = []hub.Session{p.detail.Session,
					{ID: "review-docs", Title: "整理项目资料与设计决策", Status: engine.Succeeded},
					{ID: "review-errors", Title: "检查凭据失效后的恢复流程", Status: engine.Waiting}}
				p.sessionModelOptions = workspaceSessionModelOptionsState{sessionID: p.selected, branchID: p.detail.Session.ActiveBranchID, ready: true}
				call := processTool("review-read")
				call.Name, call.Tool.Name = "读取项目资料", "读取项目资料"
				call.Text = "已读取登录表单、错误处理与会话恢复的设计说明。"
				projectProcessFixture(p, []product.Block{
					{ID: "review-user", TurnID: "turn", Kind: product.BlockKindUser, Text: "把登录表单、错误态和验证边界整理成一份可实现的方案。"},
					{ID: "review-note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "先核对表单、凭据失效和会话恢复的边界。", AttemptStatus: product.BlockStatusCompleted}, call,
					{ID: "review-answer", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageFinalAnswer, Text: "## 登录改造方案\n\n把工作拆成三部分，每部分都保留可验证的反馈。\n\n1. **表单与错误态**：保留输入，把错误定位到具体字段。\n2. **验证边界**：区分凭据失效、主动取消与重复提交。\n3. **会话恢复**：恢复标签和阅读位置，避免后台更新抢走焦点。\n\n下一步可以先实现表单状态，再补齐恢复流程的测试。", AttemptStatus: product.BlockStatusCompleted},
				})
				p.model.Draft = "补充测试清单，重点覆盖会话过期后的恢复。"
				tester := ui.NewTester(workspaceStaticView(p), width, 960)
				tester.SetTitleBar(ui.TitleBar{Height: 36, Left: 86})
				tester.SetDark(dark)
				if _, found := tester.Find("Task composer"); !found || !tester.HasText("登录改造方案") {
					t.Fatal("primary conversation or draft is missing", tester.Texts())
				}
				saveChatScreenshot(t, tester, fmt.Sprintf("workbench-%d-dark=%t.png", width, dark))
				for _, row := range p.transcriptRows {
					if row.Role == "Work trace" {
						connectionClick(t, tester, "Toggle execution process "+row.ID)
						break
					}
				}
				saveChatScreenshot(t, tester, fmt.Sprintf("workbench-process-%d-dark=%t.png", width, dark))
				if inspector.reads.Load() != 0 || p.Service.Runtime.HasActive() {
					t.Fatal("visual review executed or loaded an external result")
				}
			})
		}
	}
}
