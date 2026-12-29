package caffeinate

import "testing"

func TestControllerReferenceCountingAndModeEscalation(t *testing.T) {
	ctrl := NewController()
	starts := 0
	stops := 0
	var lastMode Mode
	ctrl.startFn = func(m Mode) (func(), error) {
		starts++
		lastMode = m
		return func() { stops++ }, nil
	}

	if err := ctrl.Acquire("agent-1", ModeSystemIdle); err != nil {
		t.Fatal(err)
	}
	if active, mode := ctrl.Active(); !active || mode != ModeSystemIdle || starts != 1 {
		t.Fatalf("unexpected state after first acquire: active=%v mode=%v starts=%d", active, mode, starts)
	}

	// Second lease escalates to ModeDisplayAwake cleanly.
	if err := ctrl.Acquire("privacy-veil", ModeDisplayAwake); err != nil {
		t.Fatal(err)
	}
	if active, mode := ctrl.Active(); !active || mode != ModeDisplayAwake || lastMode != ModeDisplayAwake || starts != 2 || stops != 1 {
		t.Fatalf("expected escalation to display awake: active=%v mode=%v starts=%d stops=%d", active, mode, starts, stops)
	}

	// Releasing privacy-veil downgrades back to ModeSystemIdle while agent-1 still runs.
	ctrl.Release("privacy-veil")
	if active, mode := ctrl.Active(); !active || mode != ModeSystemIdle {
		t.Fatalf("expected downgrade to system idle: active=%v mode=%v", active, mode)
	}

	// Releasing final lease stops OS assertion completely.
	ctrl.Release("agent-1")
	if active, _ := ctrl.Active(); active {
		t.Fatal("expected controller inactive after last release")
	}
}
