//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/smallpen"
)

func smallpenPageFixture(t *testing.T, projectDir string) (*NativePage, hub.Session) {
	t.Helper()
	if projectDir == "" {
		projectDir = t.TempDir()
	}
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
	session, err := s.Create(t.Context(), "SmallPen task", projectDir)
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

func smallpenHashFile(t *testing.T, path string) string {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatalf("ReadFile(%s): %v", path, err)
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func TestSmallPenPanelRealAlvaPackageReadOnly(t *testing.T) {
	realDir, err := filepath.Abs(filepath.Join("..", "..", "..", "docs", "design", "alva"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(realDir, "alva.smallpen", "index.html")); err != nil {
		t.Skipf("real alva.smallpen not present: %v", err)
	}

	p, _ := smallpenPageFixture(t, realDir)

	view := resourceTester(p, 1100, 760)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "设计稿")

	settleResource(t, p, view, func() bool { return view.HasText("alva.smallpen") && view.HasText("结构大纲") })

	// Switch to 组件 tab and confirm real components parsed.
	connectionClick(t, view, "组件")
	settleResource(t, p, view, func() bool { return view.HasText("Button") })

	// Switch to 令牌 tab and confirm Light & Dark tokens render.
	connectionClick(t, view, "令牌")
	settleResource(t, p, view, func() bool { return view.HasText("--color-canvas") })
	connectionClick(t, view, "深色")
	settleResource(t, p, view, func() bool { return view.HasText("--color-canvas") })

	// Confirm read-only check did not create any review file in repo.
	if _, err := os.Stat(filepath.Join(realDir, "alva.smallpen", ".alva-reviews.json")); !os.IsNotExist(err) {
		t.Fatalf("read-only inspection should not create .alva-reviews.json in docs/design/alva/alva.smallpen")
	}
}

func TestSmallPenPanelStarterReviewsAndStageFeedback(t *testing.T) {
	p, session := smallpenPageFixture(t, "")

	view := resourceTester(p, 1100, 760)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })
	connectionClick(t, view, "Open resource workspace")
	connectionClick(t, view, "设计稿")

	// Empty workspace offers starter creation.
	settleResource(t, p, view, func() bool { return view.HasText("未找到设计稿") && view.HasText("新建示例设计稿") })
	connectionClick(t, view, "新建示例设计稿")
	settleResource(t, p, view, func() bool { return view.HasText("design.smallpen") && view.HasText("01 首页") })

	// Snapshot hashes of every generated HTML/CSS file to guarantee reviews never mutate them.
	pkgDir := filepath.Join(session.Workspace, "design.smallpen")
	designFiles := []string{
		filepath.Join(pkgDir, "index.html"),
		filepath.Join(pkgDir, "tokens.css"),
		filepath.Join(pkgDir, "components", "Button.html"),
		filepath.Join(pkgDir, "components", "Card.html"),
		filepath.Join(pkgDir, "pages", "核心", "01 首页.html"),
	}
	beforeHashes := make(map[string]string, len(designFiles))
	for _, f := range designFiles {
		beforeHashes[f] = smallpenHashFile(t, f)
	}

	// Stage quick page feedback into Composer draft without auto-sending.
	connectionType(t, view, "设计反馈", "顶部导航间距缩小到 12px")
	connectionClick(t, view, "发回给 Agent")
	view.Frame()
	if !strings.Contains(p.model.Draft, "设计稿反馈（") || !strings.Contains(p.model.Draft, "顶部导航间距缩小到 12px") {
		t.Fatalf("expected page feedback staged in draft, got %q", p.model.Draft)
	}

	// Switch to 批注 tab and add, resolve, reopen, stage, and delete a review.
	connectionClick(t, view, "批注")
	settleResource(t, p, view, func() bool { return view.HasText("添加批注") })
	connectionType(t, view, "批注目标", "Button")
	connectionType(t, view, "批注内容", "主按钮描边对比度偏弱")
	connectionClick(t, view, "添加批注")
	settleResource(t, p, view, func() bool { return view.HasText("主按钮描边对比度偏弱") && view.HasText("待处理") })

	// Resolve -> 已解决.
	connectionClick(t, view, "解决")
	settleResource(t, p, view, func() bool { return view.HasText("已解决") && view.HasText("重开") })

	// Reopen -> 待处理.
	connectionClick(t, view, "重开")
	settleResource(t, p, view, func() bool { return view.HasText("待处理") && view.HasText("解决") })

	// Stage review feedback into draft.
	p.model.Draft = ""
	connectionClick(t, view, "发回给 Agent")
	view.Frame()
	if !strings.Contains(p.model.Draft, "主按钮描边对比度偏弱") {
		t.Fatalf("expected review feedback staged in draft, got %q", p.model.Draft)
	}

	// Delete review.
	connectionClick(t, view, "删除")
	settleResource(t, p, view, func() bool { return view.HasText("暂无批注") })

	// Verify design HTML/CSS files were NEVER mutated.
	for _, f := range designFiles {
		if after := smallpenHashFile(t, f); after != beforeHashes[f] {
			t.Fatalf("design file %s was mutated by review workflow", f)
		}
	}
}

func TestSmallPenPanelAutoOpenPreservesWidthAndDismiss(t *testing.T) {
	p, session := smallpenPageFixture(t, "")

	if _, err := smallpen.InitStarter(session.Workspace, "design"); err != nil {
		t.Fatalf("InitStarter: %v", err)
	}
	view := resourceTester(p, 1100, 760)
	settleResource(t, p, view, func() bool { return p.workspaceResourceSession().loaded })

	s := p.workspaceResourceSession()
	s.view.Width = 440
	s.view.Collapsed = true
	widthBefore := s.view.Width

	// Baseline observation must NOT open the right panel.
	p.observeWorkspaceResources()
	time.Sleep(30 * time.Millisecond)
	view.Frame()
	if !s.view.Collapsed || len(s.view.Tabs) != 0 {
		t.Fatalf("baseline digest must not auto-open right panel: collapsed=%v tabs=%d", s.view.Collapsed, len(s.view.Tabs))
	}

	// External review addition changes digest -> auto-opens without resizing width.
	if _, err := smallpen.AddReview(session.Workspace, "design.smallpen", "page", "核心/01 首页", "调整留白", "agent"); err != nil {
		t.Fatalf("AddReview: %v", err)
	}
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	settleResource(t, p, view, func() bool { return !s.view.Collapsed && len(s.view.Tabs) == 1 })

	if s.view.Width != widthBefore {
		t.Fatalf("auto-open resized right panel width from %v to %v", widthBefore, s.view.Width)
	}
	if len(s.view.Tabs) != 1 || s.view.Tabs[0].Kind != workspaceSmallPenViewKind {
		t.Fatalf("unexpected tabs after auto-open: %+v", s.view.Tabs)
	}

	// Closing the tab dismisses current digest so it does not reopen immediately.
	connectionClick(t, view, "Close resource 设计稿")
	view.Frame()
	time.Sleep(workspacePluginPollInterval + 50*time.Millisecond)
	p.observeWorkspaceResources()
	time.Sleep(50 * time.Millisecond)
	view.Frame()
	if len(s.view.Tabs) != 0 {
		t.Fatalf("dismissed digest must not reopen right panel: tabs=%+v", s.view.Tabs)
	}
}
