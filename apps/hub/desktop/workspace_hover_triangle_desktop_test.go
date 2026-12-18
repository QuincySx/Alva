//go:build desktop

package hubdesktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestSafeTriangleProtectsDiagonalMoveToLeftOptionsPanel(t *testing.T) {
	picker := ui.Rect{X: 500, Y: 200, W: 640, H: 460}
	options := ui.Rect{X: 188, Y: 200, W: 300, H: 360}
	var state safeTriangleHoverState
	t0 := time.Unix(1000, 0)

	// Initial hover waits modelHoverOpenDelay before opening.
	next, wait := state.update(t0, ui.Point{X: 800, Y: 260}, true, "row-a", picker, options, "", false)
	if next != "" || wait != modelHoverOpenDelay {
		t.Fatalf("expected initial hover delay, got next=%q wait=%v", next, wait)
	}
	next, wait = state.update(t0.Add(modelHoverOpenDelay), ui.Point{X: 800, Y: 260}, true, "row-a", picker, options, "", false)
	if next != "row-a" || wait != 0 {
		t.Fatalf("expected row-a to open after delay, got next=%q wait=%v", next, wait)
	}

	// Diagonal move left-and-down across row-b toward the left options panel stays locked on row-a.
	next, wait = state.update(t0.Add(120*time.Millisecond), ui.Point{X: 700, Y: 310}, true, "row-b", picker, options, "row-a", false)
	if next != "row-a" || wait != modelHoverTriangleGrace {
		t.Fatalf("diagonal move toward options should freeze row-a, got next=%q wait=%v", next, wait)
	}

	// Crossing the 12px gap between picker and options keeps row-a locked.
	next, wait = state.update(t0.Add(160*time.Millisecond), ui.Point{X: 494, Y: 340}, true, "", picker, options, "row-a", false)
	if next != "row-a" || wait != 0 {
		t.Fatalf("gap bridge should keep row-a locked, got next=%q wait=%v", next, wait)
	}

	// Moving straight vertically down (outside triangle) switches immediately (0ms warm-up).
	state.lockKey("row-a", ui.Point{X: 800, Y: 260}, true)
	next, wait = state.update(t0.Add(200*time.Millisecond), ui.Point{X: 820, Y: 350}, true, "row-b", picker, options, "row-a", false)
	if next != "row-b" || wait != 0 {
		t.Fatalf("vertical browse away from options should switch immediately, got next=%q wait=%v", next, wait)
	}
}
