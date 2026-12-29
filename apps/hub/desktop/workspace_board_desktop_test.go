//go:build desktop

package hubdesktop

import (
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
