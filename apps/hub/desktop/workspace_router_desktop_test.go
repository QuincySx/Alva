//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestWorkspaceRouterUniformTopLeftBackAndNoDuplicateClose(t *testing.T) {
	service, _ := fixture(t)
	s, err := service.Create(t.Context(), "router test session", "")
	if err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.selected = s.ID
	page.detail, err = service.Store.Detail(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	page.applyDetail()

	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)

	cases := []struct {
		pane      string
		backLabel string
	}{
		{"board", "Back to workspace"},
		{"bot", "Back to workspace"},
		{"companions", "Back to workspace"},
		{"automation-index", "Back to workspace"},
		{runtimeStatusPane, "返回工作台"},
		{"workspace-scope", "Cancel scope selection"},
		{"waits", "返回对话"},
		{"inspector", "返回对话"},
		{"routing", "返回对话"},
		{"media", "返回对话"},
		{"team", "返回对话"},
		{"automations", "返回对话"},
	}

	var expectedX float32 = -1
	for _, tc := range cases {
		t.Run(tc.pane, func(t *testing.T) {
			page.setPane(tc.pane)
			tester.Frame()
			header, ok := tester.Find("Workspace header")
			if !ok {
				t.Fatalf("pane %s missing Workspace header", tc.pane)
			}
			back, ok := tester.Find(tc.backLabel)
			if !ok {
				t.Fatalf("pane %s missing unified top-left back button %q; texts=%v", tc.pane, tc.backLabel, tester.Texts())
			}
			if back.Y < header.Y || back.Y+back.H > header.Y+header.H {
				t.Fatalf("pane %s back button outside top header: back=%+v header=%+v", tc.pane, back, header)
			}
			if expectedX < 0 {
				expectedX = back.X
			} else if back.X != expectedX {
				t.Fatalf("pane %s back button X=%v drifted from unified top-left X=%v", tc.pane, back.X, expectedX)
			}
			// Duplicate right-side close/back buttons must not exist on board or media.
			if tc.pane == "board" && tester.HasText("返回工作区") {
				t.Fatal("board still renders misplaced right-side 返回工作区 button")
			}
			if tc.pane == "media" {
				if _, dup := tester.Find("Close media evidence"); dup {
					t.Fatal("media still renders duplicate right-side Close button")
				}
			}
		})
	}
}

func TestWorkspaceRouterMultiHopHistoryAndSettingsReturn(t *testing.T) {
	service := preferenceFixture(t)
	s, err := service.Create(t.Context(), "origin chat", "")
	if err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	page.selected = s.ID
	page.detail, err = service.Store.Detail(t.Context(), s.ID)
	if err != nil {
		t.Fatal(err)
	}
	page.applyDetail()

	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	tester.Frame()

	// Chat -> Board -> Settings (General) -> Settings (Developer)
	page.setPane("board")
	page.ensureModes().kanbanOpen = true
	tester.Frame()
	if page.pane != "board" {
		t.Fatalf("expected board, got %q", page.pane)
	}

	page.openPreferences()
	tester.Frame()
	page.openWorkspaceSettingsCategory("developer")
	tester.Frame()
	if page.pane != "developer" {
		t.Fatalf("expected developer settings, got %q", page.pane)
	}

	// One Esc / Back leaves Settings straight back to Board (never stacked per category).
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.pane != "board" {
		t.Fatalf("Esc from Settings should return to board origin, got %q", page.pane)
	}

	// Next Esc pops Board back to conversation.
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.pane != "" || page.ensureModes().kanbanOpen {
		t.Fatalf("Esc from board should return to chat, got pane=%q kanban=%v", page.pane, page.ensureModes().kanbanOpen)
	}

	// Conversation header now exposes ← / → history buttons, and ⌘] steps forward to board.
	if _, ok := tester.Find("Navigate forward"); !ok {
		t.Fatal("expected Navigate forward history control after stepping back")
	}
	tester.Key(ui.Cmd, ui.KeyBracketRight)
	tester.Frame()
	if page.pane != "board" {
		t.Fatalf("Cmd+] should step forward to board, got %q", page.pane)
	}

	// Hardware Back key (macOS swipe / mouse back) returns to conversation.
	tester.Key(0, ui.KeyBack)
	tester.Frame()
	if page.pane != "" {
		t.Fatalf("KeyBack should return to conversation, got %q", page.pane)
	}

	// Hardware Forward key returns to board again.
	tester.Key(0, ui.KeyForward)
	tester.Frame()
	if page.pane != "board" {
		t.Fatalf("KeyForward should advance to board, got %q", page.pane)
	}
}

func TestWorkspaceRouterEscapePopsNestedSubviewsFirst(t *testing.T) {
	service, _ := fixture(t)
	page := NewNativePage(service)
	page.companions.loaded = true
	page.companions.profiles = []hub.CompanionProfile{{ID: "b-1", Name: "QA 审查员", Enabled: true}}
	page.companions.profile = page.companions.profiles[0]
	page.companions.selected = "b-1"
	page.companions.kind = "profile"

	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	tester.Frame()

	// Memory drawer closes on Esc without leaving conversation.
	page.ensureModes().memoryOpen = true
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.ensureModes().memoryOpen || page.pane != "" {
		t.Fatalf("Esc should close memory drawer in place: memoryOpen=%v pane=%q", page.ensureModes().memoryOpen, page.pane)
	}

	// Companion nested drill-down: companions -> experience -> experience adding form.
	page.setPane("companions")
	page.companions.experience.open = true
	page.companions.experience.adding = true
	tester.Frame()

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.companions.experience.adding || !page.companions.experience.open || page.pane != "companions" {
		t.Fatalf("first Esc should close add form only: adding=%v open=%v pane=%q",
			page.companions.experience.adding, page.companions.experience.open, page.pane)
	}

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.companions.experience.open || page.pane != "companions" {
		t.Fatalf("second Esc should close experience view only: open=%v pane=%q",
			page.companions.experience.open, page.pane)
	}

	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.pane != "" {
		t.Fatalf("third Esc should leave companions back to workspace, got %q", page.pane)
	}
}

func TestWorkspaceRouterEdgeCasesScopeCompanionsAndWelcome(t *testing.T) {
	service := preferenceFixture(t)
	s1, err := service.Create(t.Context(), "task alpha", "")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := service.Create(t.Context(), "bot internal", "")
	if err != nil {
		t.Fatal(err)
	}
	page := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(page), 1240, 850)
	tester.Frame()

	// 1. Welcome ("") -> Session s1 -> Back returns cleanly to Welcome ("").
	page.selectSession(s1.ID)
	settlePage(t, tester, page)
	tester.Key(ui.Cmd, ui.KeyBracketLeft)
	tester.Frame()
	if page.selected != "" || page.pane != "" {
		t.Fatalf("Back from first session should return to welcome, got selected=%q pane=%q", page.selected, page.pane)
	}
	tester.Key(ui.Cmd, ui.KeyBracketRight)
	settlePage(t, tester, page)
	if page.selected != s1.ID || page.pane != "" {
		t.Fatalf("Forward should return to s1, got selected=%q pane=%q", page.selected, page.pane)
	}

	// 2. automation-index -> workspace-scope -> Esc -> Esc has zero loop.
	page.openWorkspaceAutomations()
	settlePage(t, tester, page)
	page.openWorkspaceSessionChooser("automation")
	tester.Frame()
	if page.pane != "workspace-scope" {
		t.Fatalf("expected workspace-scope, got %q", page.pane)
	}
	tester.Key(0, ui.KeyEscape)
	settlePage(t, tester, page)
	if page.pane != "automation-index" {
		t.Fatalf("first Esc from scope should return to automation-index, got %q", page.pane)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.pane != "" {
		t.Fatalf("second Esc from automation-index must exit to workspace without looping, got %q", page.pane)
	}

	// 3. Explicit top-left Back to workspace in Settings exits even when settingsFind is open.
	page.openPreferences()
	tester.Frame()
	page.settingsFind.open = true
	tester.Frame()
	if err := tester.Click("Back to workspace"); err != nil {
		t.Fatalf("click Back to workspace with find open: %v", err)
	}
	tester.Frame()
	if page.pane != "" {
		t.Fatalf("explicit Back to workspace should exit Settings immediately, got %q", page.pane)
	}

	// 4. Companions bindCompanionSession does not pollute history, and cancelling new draft restores origin.
	page.companions.loaded = true
	page.companions.profiles = []hub.CompanionProfile{{ID: "p-1", Name: "主助理", Enabled: true}}
	page.companions.profile = page.companions.profiles[0]
	page.companions.selected = "p-1"
	page.companions.kind = "profile"
	page.setPane("companions")
	tester.Frame()
	page.bindCompanionSession(s2.ID)
	settlePage(t, tester, page)
	page.newWorkspaceCompanion()
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if page.companions.editor != "" || page.companions.selected != "p-1" {
		t.Fatalf("Esc on new companion draft should restore p-1, got editor=%q selected=%q", page.companions.editor, page.companions.selected)
	}
	tester.Key(0, ui.KeyEscape)
	settlePage(t, tester, page)
	if page.pane != "" || page.selected != s1.ID {
		t.Fatalf("Esc leaving companions should return to original s1 chat, got pane=%q selected=%q", page.pane, page.selected)
	}
}
