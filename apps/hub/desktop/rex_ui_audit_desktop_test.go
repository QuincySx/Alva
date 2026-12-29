//go:build desktop

package hubdesktop

import (
	"fmt"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

// TestRexUIAuditSidebarRowHoverHasNoSplitOrRawStatusTooltip guards against:
// 1. Double-hover / pale-square flicker when moving pointer across a project row's body, "+" create button, and disclosure chevron.
// 2. Raw engine status tooltips (e.g. "title · succeeded") spamming completed sidebar session rows on hover.
func TestRexUIAuditSidebarRowHoverHasNoSplitOrRawStatusTooltip(t *testing.T) {
	for _, dark := range []bool{false, true} {
		t.Run(fmt.Sprintf("dark=%t", dark), func(t *testing.T) {
			service := durableWorkspaceService(t)
			session, err := service.Create(t.Context(), "整理接口方案", "")
			if err != nil {
				t.Fatal(err)
			}
			session.Status = engine.Succeeded
			p := NewNativePage(service)
			p.ctx = t.Context()
			p.navigation.loaded = true
			p.navigation.page = hub.WorkspacePage{
				Items: []hub.WorkspaceEntry{{Name: "alva-agent", Path: "/tmp/alva-agent"}},
			}
			p.sessions = []hub.Session{session}

			var hover ui.Color
			var rows ui.ListState
			tester := ui.NewTester(func(c *ui.Context) {
				c.DisableAnimations()
				p.applyPreferences(c)
				hover = workspacePalette(c).hover
				ui.Column(c).Fill().Padding(8).Background(workspacePalette(c).subtle).Children(func() {
					ui.List(c, &rows, 2, func(i int) {
						if i == 0 {
							p.buildSidebarProject(c, workspaceNavigationRow{
								kind: "project", key: "project:/tmp/alva-agent", label: "alva-agent", path: "/tmp/alva-agent",
								project: hub.WorkspaceEntry{Name: "alva-agent", Path: "/tmp/alva-agent"},
							}, false)
							return
						}
						p.buildWorkspaceNavigationSession(c, session, true, "recent:"+session.ID, 0, false)
					}).Grow(1).Gap(4)
				})
			}, 240, 140)
			tester.SetDark(dark)

			projBody, ok := tester.Find("alva-agent")
			if !ok {
				t.Fatal("missing project row body")
			}
			projPlus, ok := tester.Find("在此项目新建任务 alva-agent")
			if !ok {
				t.Fatal("missing project row + action")
			}
			projToggle, ok := tester.Find("Toggle project /tmp/alva-agent")
			if !ok {
				t.Fatal("missing project row toggle")
			}

			// Hover over "+" inside project row: background must remain ONE unified row hover fill without a flashing inner square.
			tester.Move(projPlus.X+projPlus.W/2, projPlus.Y+projPlus.H/2)
			tester.Frame()
			img := tester.Image()
			for _, pt := range []struct {
				name string
				x, y float32
			}{
				{"body", projBody.X + 4, projBody.Y + projBody.H/2},
				{"plus-edge", projPlus.X + 2, projPlus.Y + projPlus.H/2},
				{"toggle-edge", projToggle.X + projToggle.W - 2, projToggle.Y + projToggle.H/2},
			} {
				got := img.RGBAAt(int(pt.x), int(pt.y))
				if got.R != hover.R || got.G != hover.G || got.B != hover.B {
					t.Fatalf("project row hover split at %s: got=%v want=%v", pt.name, got, hover)
				}
			}

			// Hover over completed short session row: must NOT pop up a tooltip duplicating raw engine status ("整理接口方案 · completed").
			sessRect, ok := tester.Find(p.sessionLabel(session))
			if !ok {
				t.Fatal("missing session row")
			}
			beforeHoverCount := len(tester.Texts())
			tester.Move(sessRect.X+sessRect.W/2, sessRect.Y+sessRect.H/2)
			tester.Advance(time.Second)
			if len(tester.Texts()) > beforeHoverCount {
				t.Fatalf("sidebar session hover popped up redundant tooltip: texts=%q", tester.Texts())
			}
		})
	}
}

// TestRexUIAuditScreenshots renders Light & Dark proof frames of the audited views
// when ALVA_REX_AUDIT_SCREENSHOT_DIR is set.
func TestRexUIAuditScreenshots(t *testing.T) {
	dir := os.Getenv("ALVA_REX_AUDIT_SCREENSHOT_DIR")
	if dir == "" {
		t.Skip("set ALVA_REX_AUDIT_SCREENSHOT_DIR to render Rex UI audit screenshots")
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	save := func(name string, tester *ui.Tester) {
		t.Helper()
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

	for _, dark := range []bool{false, true} {
		themeName := "light"
		if dark {
			themeName = "dark"
		}

		// 1. Welcome + Sidebar + Mode Bar + Composer
		{
			service, _ := fixture(t)
			p := NewNativePage(service)
			p.navigation.loaded = true
			p.navigation.page = hub.WorkspacePage{
				Items: []hub.WorkspaceEntry{{Name: "alva-agent", Path: "/tmp/alva-agent"}},
			}
			p.sessions = []hub.Session{
				{ID: "s1", Title: "排查 OpenRouter ZDR 路由策略", Status: engine.Succeeded},
				{ID: "s2", Title: "重构模型选择器与悬停面板", Status: engine.Succeeded},
			}
			tester := ui.NewTester(workspaceStaticView(p), 1360, 860)
			tester.SetTitleBar(ui.TitleBar{Height: 42, Left: 78})
			tester.SetDark(dark)
			tester.Frame()
			save("rex-audit-welcome-"+themeName+".png", tester)
		}

		// 2. Active Chat + Sidebar Hover + Message Actions + Composer with Draft
		{
			p, _, _ := transcriptPageFixture(t, false, false)
			p.detail.Session.Title = "梳理登录表单与验证边界"
			p.sessions = []hub.Session{
				p.detail.Session,
				{ID: "review-docs", Title: "整理项目资料与设计决策", Status: engine.Succeeded},
				{ID: "review-errors", Title: "检查凭据失效后的恢复流程", Status: engine.Waiting},
			}
			p.sessionModelOptions = workspaceSessionModelOptionsState{sessionID: p.selected, branchID: p.detail.Session.ActiveBranchID, ready: true}
			call := processTool("review-read")
			call.Name, call.Tool.Name = "读取项目资料", "读取项目资料"
			call.Text = "已读取登录表单、错误处理与会话恢复的设计说明。"
			projectProcessFixture(p, []product.Block{
				{ID: "review-user", TurnID: "turn", Kind: product.BlockKindUser, Text: "把登录表单、错误态和验证边界整理成一份可实现的方案。"},
				{ID: "review-note", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageCommentary, Text: "先核对表单、凭据失效和会话恢复的边界。", AttemptStatus: product.BlockStatusCompleted},
				call,
				{ID: "review-answer", TurnID: "turn", AttemptID: "attempt", Kind: product.BlockKindReply, Phase: engine.MessageFinalAnswer, Text: "## 登录改造方案\n\n把工作拆成三部分，每部分都保留可验证的反馈。\n\n1. **表单与错误态**：保留输入，把错误定位到具体字段。\n2. **验证边界**：区分凭据失效、主动取消与重复提交。\n3. **会话恢复**：恢复标签和阅读位置，避免后台更新抢走焦点。\n\n下一步可以先实现表单状态，再补齐恢复流程的测试。", AttemptStatus: product.BlockStatusCompleted},
			})
			p.model.Draft = "补充测试清单，重点覆盖会话过期后的恢复。"
			tester := ui.NewTester(workspaceStaticView(p), 1360, 860)
			tester.SetTitleBar(ui.TitleBar{Height: 42, Left: 78})
			tester.SetDark(dark)
			if r, ok := tester.Find(p.sessionLabel(p.sessions[1])); ok {
				tester.Move(r.X+r.W/2, r.Y+r.H/2)
			}
			tester.Frame()
			save("rex-audit-active-chat-"+themeName+".png", tester)
		}

		// 3. Settings Navigation & General Form
		{
			service := preferenceFixture(t)
			p := NewNativePage(service)
			tester := ui.NewTester(workspaceStaticView(p), 1360, 860)
			tester.SetTitleBar(ui.TitleBar{Height: 42, Left: 78})
			tester.SetDark(dark)
			tester.Key(ui.Cmd, ui.KeyComma)
			settlePreferences(t, p, tester)
			save("rex-audit-settings-"+themeName+".png", tester)
		}
	}
}
