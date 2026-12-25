//go:build desktop && darwin && e2e

package hubdesktop

import (
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// The fixture may be captured from an online model. It never enters the
// user's own history. Clicks run on MyGo's tester, not the system cursor.
func TestGenUINativeWindow(t *testing.T) {
	dir := os.Getenv("ALVA_GENUI_DIR")
	if dir == "" {
		t.Skip("opt-in captured GenUI model reply")
	}
	data, err := os.ReadFile(filepath.Join(dir, "reply.txt"))
	if err != nil {
		t.Fatal(err)
	}
	p, v := chartPage(t, func(id string) []hub.HistoryEntry {
		rows := chartHistory(id, string(data), false)
		rows[0].Input = "比较 main 和 feat/relay 的测试结果，让我选择分支分析差异。"
		return rows
	}, 1140, 780)
	connectionClick(t, v, "选择分支 · feat/relay")
	connectionClick(t, v, "分析差异")
	if p.model.Draft != "分析差异 · 分支：feat/relay" {
		t.Fatal(p.model.Draft)
	}
	if err := os.WriteFile(filepath.Join(dir, "draft.txt"), []byte(p.model.Draft), 0600); err != nil {
		t.Fatal(err)
	}
	opts := workspaceWindowOptions("darwin")
	opts.Hidden = true
	opts.Width, opts.Height = 1140, 780
	opts.Opacity = .02
	opts.Content = ui.View(workspaceStaticView(p))
	w := mygo.NewWindow(opts)
	defer w.Destroy()
	mygo.RunOnMain(func() { p.window = w; w.SetIgnoreMouseEvents(true); w.ShowInactive(); w.Invalidate() })
	data, err = w.CapturePage()
	if err != nil || len(data) < 1000 {
		t.Fatal("native capture", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "native.png"), data, 0600); err != nil {
		t.Fatal(err)
	}
}

func TestGenUIModelRefresh(t *testing.T) {
	dir := os.Getenv("ALVA_GENUI_DIR")
	if dir == "" {
		t.Skip("opt-in pair of captured replies")
	}
	read := func(name string) string {
		data, err := os.ReadFile(filepath.Join(dir, name))
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	first, second := read("reply.txt"), read("next.txt")
	original, ok := hub.ReplyActionSheet(first)
	next, valid := hub.ReplyActionSheet(second)
	if !ok || !valid || original.ID != next.ID || original.Title == next.Title {
		t.Fatal("need two revisions for same sheet")
	}
	p, _ := tablePage(t, first, false, 1140, 780)
	tab := hub.WorkspaceTab{ID: "panel", Kind: actionPanel, BranchID: p.transcriptBinding().branch, URI: original.ID}
	v := ui.NewTester(func(c *ui.Context) { p.buildActionPanel(c, &tab) }, 360, 480)
	if !v.HasText(original.Title) {
		t.Fatal(v.Texts())
	}
	connectionClick(t, v, "选择分支 · feat/relay")
	saveChartScreenshot(t, v, "first-panel.png")
	updated := chartHistory(p.selected, second, false)
	for i := range updated {
		updated[i].Sequence += 3
		updated[i].TurnID = "follow"
		updated[i].AttemptID = "follow"
	}
	updated[0].Input = read("draft.txt")
	updated[2].Event.ID = "follow-up"
	replaceTranscript(t, p, append(chartHistory(p.selected, first, false), updated...)...)
	p.applyDetail()
	v.Frame()
	if !slices.Contains(v.Texts(), next.Title) || slices.Contains(v.Texts(), original.Title) {
		t.Fatal(v.Texts())
	}
	saveChartScreenshot(t, v, "updated-panel.png")
}
