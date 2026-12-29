//go:build desktop

package hubdesktop

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceBoardRendersFourColumnsAndOpensCard(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	page.sessions = []hub.Session{
		{ID: "s-1", Title: "Fix PTY fence", Workspace: "/repo/alva", Status: hub.Running},
		{ID: "s-2", Title: "Ship relay v2", Workspace: "/repo/alva", Status: engine.Succeeded},
	}
	page.pane = "board"

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	for _, col := range []string{"工作区板", "待办", "进行中", "评审中", "完成", "Fix PTY fence", "Ship relay v2"} {
		if !tester.HasText(col) {
			t.Fatalf("workspace board missing %q", col)
		}
	}
	if err := tester.Click("Open board task Fix PTY fence"); err != nil {
		t.Fatalf("click board card: %v", err)
	}
	tester.Frame()
	if page.pane != "" {
		t.Fatalf("expected board to close on card open, pane=%q", page.pane)
	}
}

func TestWorkspaceBoardQuickCreateMoveColumnsRhythmAndPRBadges(t *testing.T) {
	service, _ := fixture(t)
	repoDir := filepath.Join(t.TempDir(), "alva")
	if err := os.MkdirAll(repoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.ctx = t.Context()
	page.workspace = repoDir
	page.sessions = []hub.Session{
		{ID: "s-run", Title: "Fix PTY fence", Workspace: repoDir, Status: hub.Running},
		{ID: "s-done", Title: "Ship relay v2", Workspace: repoDir, Status: engine.Succeeded},
	}
	page.modes.boardPRs = hub.PullRequestSnapshot{
		Items: []hub.PullRequestItem{
			{ID: "QuincySx/alva#42", Repo: "QuincySx/alva", Number: 42, Title: "PTY foreground fence", State: "OPEN", Workspace: repoDir, ReviewStatus: "approved"},
			{ID: "QuincySx/alva#43", Repo: "QuincySx/alva", Number: 43, Title: "Board polish", State: "OPEN", Workspace: "/repo/other"},
		},
	}
	page.modes.boardPRLoaded = true
	page.pane = "board"

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// Live PR count badge in header + per-card PR badge + 2px Work Rhythm bar.
	if !tester.HasText("PR 2") || !tester.HasText("#42") {
		t.Fatalf("expected live PR count and card badge, texts=%v", tester.Texts())
	}
	if _, ok := tester.Find("Work rhythm"); !ok {
		t.Fatal("expected 2px Work rhythm bar on active/completed board cards")
	}

	// Inline quick-create bar creates a real session via p.api().Create into 待办.
	page.modes.boardDraftTitle = "实现看板快捷创建"
	tester.Frame()
	if err := tester.Click("新建任务"); err != nil {
		t.Fatalf("click quick-create button: %v", err)
	}
	tester.Frame()
	if page.modes.boardDraftTitle != "" {
		t.Fatalf("expected boardDraftTitle cleared after create, got %q", page.modes.boardDraftTitle)
	}
	if !tester.HasText("实现看板快捷创建") {
		t.Fatalf("newly created task missing from board, texts=%v", tester.Texts())
	}
	createdID := page.sessions[0].ID
	if got := page.boardColumnOverride(createdID); got != "todo" {
		t.Fatalf("expected newly created task in todo lane, got %q", got)
	}

	todoRect, ok := tester.Find("Open board task 实现看板快捷创建")
	if !ok {
		t.Fatal("missing newly created board card")
	}

	// Move right: todo -> working -> review -> done.
	for _, wantCol := range []string{"working", "review", "done"} {
		if err := tester.Click("Move board task right " + createdID); err != nil {
			t.Fatalf("move right to %s: %v", wantCol, err)
		}
		tester.Frame()
		if got := page.boardColumnOverride(createdID); got != wantCol {
			t.Fatalf("expected column %q, got %q", wantCol, got)
		}
	}
	doneRect, ok := tester.Find("Open board task 实现看板快捷创建")
	if !ok || doneRect.X <= todoRect.X {
		t.Fatalf("expected card to visually move right across columns, todo=%v done=%v", todoRect, doneRect)
	}

	// Move left: done -> review.
	if err := tester.Click("Move board task left " + createdID); err != nil {
		t.Fatalf("move left to review: %v", err)
	}
	tester.Frame()
	if got := page.boardColumnOverride(createdID); got != "review" {
		t.Fatalf("expected column review after move left, got %q", got)
	}

	// Reload a fresh page sharing the same Service.DataDirectory to confirm persistence.
	reloaded := NewNativePage(service)
	if got := reloaded.boardColumnOverride(createdID); got != "review" {
		t.Fatalf("expected persisted column override review across reload, got %q", got)
	}
}
