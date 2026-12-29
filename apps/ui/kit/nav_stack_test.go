package kit

import "testing"

func TestNavStackPushReplaceBackForward(t *testing.T) {
	var nav NavStack[string]
	nav.Reset("chat:1")
	if cur, ok := nav.Current(); !ok || cur != "chat:1" || nav.CanBack() || nav.CanForward() {
		t.Fatalf("unexpected initial state: %q %v", cur, ok)
	}

	// Pushing identical route is a no-op.
	nav.Push("chat:1")
	if nav.CanBack() {
		t.Fatal("pushing current route should not append history")
	}

	// Navigating across routes builds back history.
	nav.Push("board")
	nav.Push("settings:general")
	// Switching peer categories inside Settings replaces without inflating Back.
	nav.Replace("settings:models")
	nav.Replace("settings:plugins")
	if nav.BackDepth() != 2 {
		t.Fatalf("expected back depth 2 after settings category replace, got %d", nav.BackDepth())
	}
	if prev, ok := nav.Previous(); !ok || prev != "board" {
		t.Fatalf("expected previous route 'board', got %q %v", prev, ok)
	}

	// Back steps directly from settings to board, then chat:1.
	got, ok := nav.Back()
	if !ok || got != "board" || !nav.CanForward() {
		t.Fatalf("first Back expected board, got %q %v", got, ok)
	}
	got, ok = nav.Back()
	if !ok || got != "chat:1" || nav.CanBack() {
		t.Fatalf("second Back expected chat:1, got %q %v", got, ok)
	}

	// Forward steps back to board, then settings:plugins.
	got, ok = nav.Forward()
	if !ok || got != "board" {
		t.Fatalf("first Forward expected board, got %q %v", got, ok)
	}
	// New Push clears forward stack.
	nav.Push("bot")
	if nav.CanForward() {
		t.Fatal("Push should clear forward stack")
	}
	if cur, _ := nav.Current(); cur != "bot" {
		t.Fatalf("expected current bot, got %q", cur)
	}
}

func TestNavStackRespectsLimit(t *testing.T) {
	nav := NavStack[int]{limit: 3}
	nav.Reset(0)
	for i := 1; i <= 5; i++ {
		nav.Push(i)
	}
	if nav.BackDepth() != 3 {
		t.Fatalf("expected bounded back depth 3, got %d", nav.BackDepth())
	}
	// Back stack should hold [2, 3, 4] with current 5.
	for _, want := range []int{4, 3, 2} {
		got, ok := nav.Back()
		if !ok || got != want {
			t.Fatalf("Back expected %d, got %d %v", want, got, ok)
		}
	}
	if nav.CanBack() {
		t.Fatal("expected back stack exhausted")
	}
}
