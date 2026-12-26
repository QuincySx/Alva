//go:build desktop

package hubdesktop

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/ailoom"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func ailoomPageFixture(t *testing.T) (*NativePage, hub.Session) {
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
	projectDir := t.TempDir()
	session, err := s.Create(t.Context(), "AILoom task", projectDir)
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

func TestAiloomPanelInitCreateEditPinSearchAndCite(t *testing.T) {
	p, session := ailoomPageFixture(t)

	view := resourceTester(p, 1100, 720)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "知识库")

	settleResource(t, p, view, func() bool { return view.HasText("初始化知识库") })
	connectionClick(t, view, "初始化知识库")
	settleResource(t, p, view, func() bool { return view.HasText(".ailoom/notes/overview.md") && view.HasText("引用到对话") })

	// Create a new note.
	connectionClick(t, view, "新建笔记")
	settleResource(t, p, view, func() bool { return view.HasText("保存") })
	connectionType(t, view, "笔记路径", ".ailoom/notes/decisions.md")
	connectionType(t, view, "笔记标题", "关键决策")
	connectionType(t, view, "笔记内容", "采用纯 Go 实现，无 WebView 桥接。")
	connectionClick(t, view, "保存")
	settleResource(t, p, view, func() bool { return view.HasText("关键决策") && view.HasText("采用纯 Go 实现，无 WebView 桥接。") })

	// Pin decisions note and verify persisted pin + promoted order.
	connectionClick(t, view, "置顶")
	settleResource(t, p, view, func() bool {
		items, err := ailoom.List(session.Workspace)
		_, found := view.Find("取消置顶")
		return err == nil && len(items) == 2 && items[0].Path == ".ailoom/notes/decisions.md" && items[0].Pinned && found
	})

	// Unpin works.
	connectionClick(t, view, "取消置顶")
	settleResource(t, p, view, func() bool {
		items, err := ailoom.List(session.Workspace)
		_, found := view.Find("置顶")
		return err == nil && len(items) == 2 && !items[0].Pinned && !items[1].Pinned && found
	})

	// Edit existing note.
	connectionClick(t, view, "编辑笔记")
	settleResource(t, p, view, func() bool { return view.HasText("保存") })
	connectionType(t, view, "笔记内容", "# 关键决策\n\n已更新的架构决策。\n")
	connectionClick(t, view, "保存")
	settleResource(t, p, view, func() bool { return view.HasText("已更新的架构决策。") })

	// Search filters list.
	connectionType(t, view, "搜索知识库", "已更新")
	settleResource(t, p, view, func() bool { return view.HasText(".ailoom/notes/decisions.md:3") })

	// Cite stages text into Composer draft without sending.
	connectionClick(t, view, "引用到对话")
	view.Frame()
	wantCite := "参考知识库：.ailoom/notes/decisions.md — 关键决策"
	if !strings.Contains(p.model.Draft, wantCite) {
		t.Fatalf("expected draft to contain %q, got %q", wantCite, p.model.Draft)
	}
}

func TestAiloomPanelAutoOpenPreservesWidthAndDismiss(t *testing.T) {
	p, session := ailoomPageFixture(t)

	if _, err := ailoom.Init(session.Workspace); err != nil {
		t.Fatalf("Init: %v", err)
	}
	view := resourceTester(p, 1100, 720)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })

	s := p.workspaceResourceSession()
	s.view.Width = 440
	s.view.Collapsed = true
	widthBefore := s.view.Width

	// Baseline observation must NOT open the right panel.
	p.observeWorkspaceResources()
	time.Sleep(50 * time.Millisecond)
	view.Frame()
	if !s.view.Collapsed || len(s.view.Tabs) != 0 {
		t.Fatalf("baseline digest must not auto-open right panel: collapsed=%v tabs=%+v", s.view.Collapsed, s.view.Tabs)
	}

	// Write a new note and trigger observation after poll interval.
	if _, err := ailoom.Write(session.Workspace, ".ailoom/notes/agent.md", "Agent Note", "updated"); err != nil {
		t.Fatalf("Write: %v", err)
	}
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	settleResource(t, p, view, func() bool { return !s.view.Collapsed && len(s.view.Tabs) > 0 })

	if s.view.Width != widthBefore {
		t.Fatalf("auto-open resized right panel width from %v to %v", widthBefore, s.view.Width)
	}
	if len(s.view.Tabs) != 1 || s.view.Tabs[0].Kind != workspaceAiloomViewKind {
		t.Fatalf("unexpected tabs after auto-open: %+v", s.view.Tabs)
	}

	// Closing the tab dismisses current digest so it does not reopen immediately.
	connectionClick(t, view, "Close resource 知识库")
	view.Frame()
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	time.Sleep(50 * time.Millisecond)
	view.Frame()
	if len(s.view.Tabs) != 0 {
		t.Fatalf("dismissed digest must not reopen right panel: tabs=%+v", s.view.Tabs)
	}
}
