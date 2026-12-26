//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func artideckPageFixture(t *testing.T) (*NativePage, hub.Session) {
	t.Helper()
	s, _ := fixture(t)
	port, ok := s.Store.(hub.WorkspaceViewStore)
	if !ok {
		t.Fatal("fixture workspace view capability missing")
	}
	var err error
	s.WorkspaceViews, err = product.NewWorkspaceViewsService(port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.WorkspaceViews.Close(context.Background()) })
	s.ArtifactFeedback = bootstrap.NewArtideckFeedbackDriver()
	projectDir := t.TempDir()
	session, err := s.Create(t.Context(), "Artideck task", projectDir)
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	p.selected = session.ID
	p.detail, err = s.Store.Detail(t.Context(), session.ID)
	if err != nil {
		t.Fatal(err)
	}
	p.acceptWorkspaceNavigationDetail(session.ID, p.generation)
	p.selectWorkspaceResources(session.ID)
	return p, session
}

func TestArtideckPanelInitDemoSwitchAllKindsAndStageVsSubmit(t *testing.T) {
	p, session := artideckPageFixture(t)

	view := resourceTester(p, 1100, 1080)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "协作工件")

	settleResource(t, p, view, func() bool { return view.HasText("创建示例工件") })
	connectionClick(t, view, "创建示例工件")
	settleResource(t, p, view, func() bool {
		return view.HasText("工作台视觉方案") &&
			view.HasText("协作插件集成评审") &&
			view.HasText("Agent 协作流白板") &&
			view.HasText("发布前自检报告")
	})

	// 1. Artboard: test 写入草稿 vs 提交反馈 separation.
	connectionClick(t, view, "工作台视觉方案")
	settleResource(t, p, view, func() bool { return view.HasText("冷静中性灰") && view.HasText("推荐") })
	connectionClick(t, view, "暖白纸感")
	connectionClick(t, view, "紧凑")
	connectionType(t, view, "补充说明", "采用暖白紧凑")

	// 写入草稿 stages Composer draft without writing disk feedback.
	connectionClick(t, view, "写入草稿")
	view.Frame()
	if !strings.Contains(p.model.Draft, "协作工件反馈（工作台视觉方案）") || !strings.Contains(p.model.Draft, "暖白纸感 (warm-paper)") || !strings.Contains(p.model.Draft, "采用暖白紧凑") {
		t.Fatalf("unexpected staged draft after 写入草稿: %q", p.model.Draft)
	}
	if _, exists, err := artideck.ReadFeedback(session.Workspace, "ui-artboard"); err != nil || exists {
		t.Fatalf("写入草稿 must not persist feedback to disk: exists=%v err=%v", exists, err)
	}

	// 提交反馈 persists feedback durably without touching Composer draft.
	p.model.Draft = ""
	connectionClick(t, view, "提交反馈")
	settleResource(t, p, view, func() bool {
		fb, ok, err := artideck.ReadFeedback(session.Workspace, "ui-artboard")
		return err == nil && ok && fb.Choices["palette"] == "warm-paper" && fb.Choices["density"] == "compact" && fb.SummaryNote == "采用暖白紧凑" && view.HasText("已提交")
	})
	if p.model.Draft != "" {
		t.Fatalf("提交反馈 must not mutate Composer draft, got %q", p.model.Draft)
	}

	// 2. Decision: render sections & questions, pick choice, submit.
	connectionClick(t, view, "协作插件集成评审")
	settleResource(t, p, view, func() bool { return view.HasText("核心约束") && view.HasText("新工件生成后的右栏打开策略") })
	connectionClick(t, view, "仅显示提示徽标")
	connectionClick(t, view, "提交反馈")
	settleResource(t, p, view, func() bool {
		fb, ok, err := artideck.ReadFeedback(session.Workspace, "plugin-decision")
		return err == nil && ok && fb.Choices["q1"] == "badge-only"
	})

	// 3. Whiteboard: render grouped nodes & edges, annotate a node, submit.
	connectionClick(t, view, "Agent 协作流白板")
	settleResource(t, p, view, func() bool { return view.HasText("Agent CLI / MCP") && view.HasText("连接关系") })
	connectionClick(t, view, "Agent CLI / MCP")
	connectionType(t, view, "Agent CLI / MCP批注", "增加 schema 校验")
	connectionClick(t, view, "提交反馈")
	settleResource(t, p, view, func() bool {
		fb, ok, err := artideck.ReadFeedback(session.Workspace, "agent-whiteboard")
		return err == nil && ok && fb.Notes["agent"] == "增加 schema 校验"
	})

	// 4. Report: render metrics & checks, annotate a check, submit.
	connectionClick(t, view, "发布前自检报告")
	settleResource(t, p, view, func() bool { return view.HasText("3 / 4") && view.HasText("依赖边界测试") && view.HasText("警告") })
	connectionClick(t, view, "文案规范复核")
	connectionType(t, view, "文案规范复核批注", "已复核通过")
	connectionClick(t, view, "提交反馈")
	settleResource(t, p, view, func() bool {
		fb, ok, err := artideck.ReadFeedback(session.Workspace, "release-report")
		return err == nil && ok && fb.Notes["copy"] == "已复核通过"
	})

	// Dark mode frame sanity check.
	view.SetDark(true)
	view.Frame()
	view.SetDark(false)
	view.Frame()
}

func TestArtideckPanelLiveUpdatePreservesUnsavedDraft(t *testing.T) {
	p, session := artideckPageFixture(t)

	initial := artideck.Artifact{
		ID:      "live-artboard",
		Kind:    artideck.KindArtboard,
		Title:   "实时画板",
		Summary: "v1 初始版本",
		Groups: []artideck.OptionGroup{
			{
				ID:    "theme",
				Title: "主题方案",
				Options: []artideck.ArtboardOption{
					{ID: "light-calm", Label: "浅灰极简"},
					{ID: "warm-paper", Label: "暖白纸感"},
				},
			},
		},
	}
	if _, err := artideck.Write(session.Workspace, initial); err != nil {
		t.Fatalf("Write initial: %v", err)
	}

	view := resourceTester(p, 1100, 1080)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	s := p.workspaceResourceSession()
	s.view.Width = 448
	widthBefore := s.view.Width

	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "协作工件")
	settleResource(t, p, view, func() bool { return view.HasText("v1 初始版本") && view.HasText("暖白纸感") })

	// User makes unsaved choice + unsaved summary note without submitting.
	connectionClick(t, view, "暖白纸感")
	connectionType(t, view, "补充说明", "保留我的草稿")
	view.Frame()

	// Agent updates the currently open artifact in place on disk.
	updated := initial
	updated.Summary = "v2 新增夜色方案"
	updated.Groups = []artideck.OptionGroup{
		{
			ID:    "theme",
			Title: "主题方案",
			Options: []artideck.ArtboardOption{
				{ID: "light-calm", Label: "浅灰极简"},
				{ID: "warm-paper", Label: "暖白纸感"},
				{ID: "night-slate", Label: "夜色石板", Recommended: true},
			},
		},
	}
	if _, err := artideck.Write(session.Workspace, updated); err != nil {
		t.Fatalf("Write updated: %v", err)
	}

	// Trigger live observation (watcher fires within ~150ms; poll fallback also works).
	p.observeWorkspaceResources()
	settleResource(t, p, view, func() bool {
		return view.HasText("v2 新增夜色方案") && view.HasText("夜色石板") && view.HasText("已同步新版本")
	})

	if s.view.Width != widthBefore {
		t.Fatalf("live artifact reload resized right pane from %v to %v", widthBefore, s.view.Width)
	}

	// Submitting now must persist the preserved unsaved choice & summary note!
	connectionClick(t, view, "提交反馈")
	settleResource(t, p, view, func() bool {
		fb, ok, err := artideck.ReadFeedback(session.Workspace, "live-artboard")
		return err == nil && ok && fb.Choices["theme"] == "warm-paper" && fb.SummaryNote == "保留我的草稿"
	})

	// Also verify dirty free-text + choice merge on a decision artifact.
	decV1 := artideck.Artifact{
		ID:    "live-decision",
		Kind:  artideck.KindDecision,
		Title: "实时决策",
		Questions: []artideck.Question{
			{
				ID:        "q1",
				Prompt:    "选择存储方式",
				AllowText: true,
				Options: []artideck.QuestionOption{
					{ID: "sqlite", Label: "SQLite"},
					{ID: "json", Label: "JSON 文件"},
				},
			},
		},
	}
	if _, err := artideck.Write(session.Workspace, decV1); err != nil {
		t.Fatalf("Write decV1: %v", err)
	}
	connectionClick(t, view, "刷新协作工件")
	settleResource(t, p, view, func() bool { return view.HasText("实时决策") })
	connectionClick(t, view, "实时决策")
	settleResource(t, p, view, func() bool { return view.HasText("选择存储方式") })
	connectionClick(t, view, "SQLite")
	connectionType(t, view, "选择存储方式补充回复", "单表 CAS 指针")
	view.Frame()

	decV2 := decV1
	decV2.Summary = "补充版本说明"
	decV2.Questions = append(decV2.Questions, artideck.Question{
		ID:     "q2",
		Prompt: "确认回滚策略",
		Options: []artideck.QuestionOption{
			{ID: "atomic", Label: "原子回滚"},
		},
	})
	if _, err := artideck.Write(session.Workspace, decV2); err != nil {
		t.Fatalf("Write decV2: %v", err)
	}
	connectionClick(t, view, "刷新协作工件")
	settleResource(t, p, view, func() bool { return view.HasText("确认回滚策略") && view.HasText("已同步新版本") })

	connectionClick(t, view, "提交反馈")
	settleResource(t, p, view, func() bool {
		fb, ok, err := artideck.ReadFeedback(session.Workspace, "live-decision")
		return err == nil && ok && fb.Choices["q1"] == "sqlite" && fb.TextAnswers["q1"] == "单表 CAS 指针"
	})
}

func TestArtideckPanelAutoOpenIgnoresFeedbackAndPreservesWidth(t *testing.T) {
	p, session := artideckPageFixture(t)

	if _, err := artideck.Write(session.Workspace, artideck.Artifact{
		ID:    "initial-report",
		Kind:  artideck.KindReport,
		Title: "Initial Report",
		Metrics: []artideck.ReportMetric{
			{Label: "Pass", Value: "1/1", Tone: "success"},
		},
	}); err != nil {
		t.Fatalf("Write initial: %v", err)
	}

	view := resourceTester(p, 1100, 760)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })

	s := p.workspaceResourceSession()
	s.view.Width = 440
	s.view.Collapsed = true
	widthBefore := s.view.Width

	// Baseline observation must NOT auto-open right panel.
	p.observeWorkspaceResources()
	time.Sleep(80 * time.Millisecond)
	view.Frame()
	if !s.view.Collapsed || len(s.view.Tabs) != 0 {
		t.Fatalf("baseline digest must not auto-open right panel: collapsed=%v tabs=%+v", s.view.Collapsed, s.view.Tabs)
	}

	// Feedback-only writes must NOT trigger auto-open.
	if _, err := artideck.SaveFeedback(session.Workspace, artideck.Feedback{
		ArtifactID:  "initial-report",
		SummaryNote: "仅保存反馈",
	}); err != nil {
		t.Fatalf("SaveFeedback: %v", err)
	}
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	time.Sleep(80 * time.Millisecond)
	view.Frame()
	if !s.view.Collapsed || len(s.view.Tabs) != 0 {
		t.Fatalf("feedback-only write must not auto-open right panel: collapsed=%v tabs=%+v", s.view.Collapsed, s.view.Tabs)
	}

	// Writing a new artifact after baseline auto-opens without resizing width.
	if _, err := artideck.Write(session.Workspace, artideck.Artifact{
		ID:    "agent-decision",
		Kind:  artideck.KindDecision,
		Title: "Agent Decision",
		Sections: []artideck.Section{
			{Title: "Context", Body: "New artifact arrived"},
		},
	}); err != nil {
		t.Fatalf("Write new artifact: %v", err)
	}
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	settleResource(t, p, view, func() bool { return !s.view.Collapsed && len(s.view.Tabs) > 0 })

	if s.view.Width != widthBefore {
		t.Fatalf("auto-open resized right panel width from %v to %v", widthBefore, s.view.Width)
	}
	if len(s.view.Tabs) != 1 || s.view.Tabs[0].Kind != workspaceArtideckViewKind {
		t.Fatalf("unexpected tabs after auto-open: %+v", s.view.Tabs)
	}

	// Closing the tab dismisses current digest so it does not reopen on next poll.
	connectionClick(t, view, "Close resource 协作工件")
	view.Frame()
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	time.Sleep(80 * time.Millisecond)
	view.Frame()
	if len(s.view.Tabs) != 0 {
		t.Fatalf("dismissed digest must not reopen right panel: tabs=%+v", s.view.Tabs)
	}

	// A newer artifact revision DOES auto-open again without resizing width.
	if _, err := artideck.Write(session.Workspace, artideck.Artifact{
		ID:    "followup-report",
		Kind:  artideck.KindReport,
		Title: "Follow-up Report",
		Metrics: []artideck.ReportMetric{
			{Label: "Checks", Value: "4/4", Tone: "success"},
		},
	}); err != nil {
		t.Fatalf("Write followup artifact: %v", err)
	}
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	settleResource(t, p, view, func() bool { return !s.view.Collapsed && len(s.view.Tabs) == 1 })
	if s.view.Width != widthBefore {
		t.Fatalf("second auto-open resized right panel width from %v to %v", widthBefore, s.view.Width)
	}
}
