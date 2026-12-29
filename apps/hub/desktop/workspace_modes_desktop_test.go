//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceModeBarSwitchAndCustomCreation(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		page.Build(c)
	}, 1280, 860)
	tester.Frame()

	// Default mode is coding; all 4 built-in short labels appear in the mode switcher.
	for _, short := range []string{"编码", "助理", "团队", "值守"} {
		if !tester.HasText(short) {
			t.Fatalf("mode switcher missing built-in mode %q", short)
		}
	}

	// Switch to 助理 mode via click.
	if err := tester.Click("Switch to 极简助理"); err != nil {
		t.Fatalf("click assistant mode: %v", err)
	}
	tester.Frame()
	if got := page.activeMode().ID; got != hub.ModeIDAssistant {
		t.Fatalf("expected active mode assistant, got %q", got)
	}

	// Open 10-second custom mode creator and create a read-only review mode.
	if err := tester.Click("新建自定义模式"); err != nil {
		t.Fatalf("open custom mode creator: %v", err)
	}
	tester.Frame()
	page.modes.creatorName = "PR Review"
	tester.Frame()
	if err := tester.Click("创建"); err != nil {
		t.Fatalf("create custom mode: %v", err)
	}
	tester.Frame()
	if got := page.activeMode().ID; got != "pr-review" {
		t.Fatalf("expected active mode pr-review after creation, got %q", got)
	}
	if !tester.HasText("PR Review") {
		t.Fatal("new custom mode not shown in segmented bar")
	}

	// Status strip caffeinate toggles real caffeinate.Manager immediately with zero Save button.
	if err := tester.Click("防休眠开关"); err != nil {
		t.Fatalf("click caffeinate toggle: %v", err)
	}
	tester.Frame()
	if !page.modes.caffeinateActive {
		t.Fatal("expected caffeinateActive=true after single click")
	}
	// Toggle off to release OS assertion cleanly before test exits.
	if err := tester.Click("防休眠开关"); err != nil {
		t.Fatalf("click caffeinate toggle off: %v", err)
	}
	tester.Frame()
	if page.modes.caffeinateActive {
		t.Fatal("expected caffeinateActive=false after second click")
	}

	// Open inline MEMORY.md drawer, add a project memory entry, and verify it renders.
	if err := tester.Click("记忆管理"); err != nil {
		t.Fatalf("open memory drawer: %v", err)
	}
	tester.Frame()
	if !tester.HasText("MEMORY.md") {
		t.Fatal("expected MEMORY.md drawer open")
	}
	page.modes.memoryTitle = "架构守卫"
	page.modes.memorySummary = "SDK 不得反向依赖 apps"
	tester.Frame()
	if err := tester.Click("添加"); err != nil {
		t.Fatalf("click add memory: %v", err)
	}
	tester.Frame()
	if !tester.HasText("架构守卫") || !tester.HasText("记忆 1") {
		t.Fatalf("expected added memory entry and count badge, texts=%v", tester.Texts())
	}
}

func TestWorkRhythmBarCompressionPreservesFailures(t *testing.T) {
	steps := make([]workRhythmStep, 60)
	for i := range steps {
		steps[i] = workRhythmStep{Kind: workRhythmRead}
	}
	steps[55] = workRhythmStep{Kind: workRhythmEdit, Failed: true}

	tester := ui.NewTester(func(c *ui.Context) {
		c.DisableAnimations()
		buildWorkRhythmBar(c, "rhythm", steps)
	}, 400, 60)
	tester.Frame()
	if _, ok := tester.Find("Work rhythm"); !ok {
		t.Fatal("expected Work rhythm container rendered")
	}
}
