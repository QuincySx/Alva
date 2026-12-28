//go:build desktop

package hubdesktop

import (
	"fmt"
	"os"
	"testing"
)

func TestWorkspaceTurnScrubberHoverClickAndDrag(t *testing.T) {
	p, tester, _ := transcriptScrollPage(t, 12)
	// Confirm the scrubber rail is present on the right edge of a multi-turn conversation.
	rail, ok := tester.Find("Conversation turn scrubber")
	if !ok || rail.W <= 0 || rail.H <= 0 {
		t.Fatalf("turn scrubber rail not rendered: %+v %t", rail, ok)
	}
	viewport, _ := tester.Find("Message history")
	paper, _ := tester.Find("Workspace main surface")
	if gap := paper.X + paper.W - viewport.X - viewport.W; gap < 0 || gap > 1 {
		t.Fatalf("scrollbar is inset %.1f px from the paper edge", gap)
	}
	if rail.X+rail.W > viewport.X+viewport.W-12 {
		t.Fatal("turn scrubber overlaps scrollbar track", rail, viewport)
	}
	if rail.X+rail.W < viewport.X+viewport.W-40 {
		t.Fatalf("turn scrubber rail should sit on the right edge: rail=%+v viewport=%+v", rail, viewport)
	}

	// Capture idle state if screenshot audit dir requested.
	shotDir := os.Getenv("ALVA_TURN_SCRUBBER_SHOT_DIR")
	if shotDir != "" {
		saveADEAuditShot(t, shotDir, tester, "scrubber-idle-light.png")
	}

	// Hover near the 3rd tick (index 2): preview card should appear beside the rail.
	step := turnScrubberTickStep(len(p.turnScrubber.ticks))
	hoverX := rail.X + rail.W/2
	tick3Y := rail.Y + turnScrubberTickCenterY(2, step)
	tester.Move(hoverX, tick3Y)
	tester.Frame()
	if p.turnScrubber.hoveredIdx != 2 {
		t.Fatalf("expected hoveredIdx=2, got %d", p.turnScrubber.hoveredIdx)
	}
	card, hasCard := tester.Find("Jump to turn 3")
	if !hasCard || card.W <= 0 || card.X+card.W > rail.X {
		t.Fatalf("expected floating preview card to the left of rail: card=%+v rail=%+v", card, rail)
	}
	if shotDir != "" {
		saveADEAuditShot(t, shotDir, tester, "scrubber-hover-light.png")
		tester.SetDark(true)
		tester.Move(hoverX, tick3Y)
		tester.Frame()
		saveADEAuditShot(t, shotDir, tester, "scrubber-hover-dark.png")
		tester.SetDark(false)
		tester.Move(hoverX, tick3Y)
		tester.Frame()
	}

	// Click tick 1 (first turn): viewport must jump up to turn 1.
	tick1Y := rail.Y + turnScrubberTickCenterY(0, step)
	tester.ClickAt(hoverX, tick1Y)
	tester.Frame()
	first, _ := p.chat.VisibleRows()
	if first > p.turnScrubber.ticks[0].RowIndex+1 {
		t.Fatalf("clicking turn 1 did not jump to top: visible first=%d want <= %d", first, p.turnScrubber.ticks[0].RowIndex+1)
	}

	// Press and drag down to turn 9: viewport must scrub down as pointer moves.
	tick9Y := rail.Y + turnScrubberTickCenterY(8, step)
	tester.Press(hoverX, tick1Y)
	tester.Frame()
	tester.Move(hoverX, tick9Y)
	tester.Frame()
	tester.Release(hoverX, tick9Y)
	tester.Frame()
	if p.turnScrubber.dragging {
		t.Fatal("dragging did not release on pointer up")
	}
	afterFirst, afterLast := p.chat.VisibleRows()
	targetRow := p.turnScrubber.ticks[8].RowIndex
	if afterLast < targetRow || afterFirst > targetRow+2 {
		t.Fatalf("dragging to turn 9 did not scrub viewport to row %d: visible=[%d,%d]", targetRow, afterFirst, afterLast)
	}

	// Moving pointer away from rail and card clears the floating preview card.
	tester.Move(viewport.X+40, viewport.Y+40)
	tester.Frame()
	if _, stillOpen := tester.Find("Jump to turn 9"); stillOpen {
		t.Fatal("floating preview card stayed visible after pointer left")
	}
}

func TestWorkspaceTurnScrubberHiddenForSingleTurnAndSamplesHugeSessions(t *testing.T) {
	for _, turns := range []int{1, 2} {
		_, tester, _ := transcriptScrollPage(t, turns)
		if _, shown := tester.Find("Conversation turn scrubber"); shown {
			t.Fatalf("turn scrubber should stay hidden when there are only %d turns", turns)
		}
	}
	_, tester3, _ := transcriptScrollPage(t, 3)
	if _, shown := tester3.Find("Conversation turn scrubber"); !shown {
		t.Fatal("turn scrubber should show when there are at least 3 turns")
	}

	// Huge session sampling caps rendered ticks at turnScrubberMaxTicks while keeping first and last turns.
	huge := make([]workspaceTurnAnchor, 200)
	for i := range huge {
		huge[i] = workspaceTurnAnchor{TurnNumber: i + 1, RowIndex: i * 2, EndRow: i*2 + 1, Prompt: fmt.Sprintf("Turn %d", i+1)}
	}
	sampled := sampleTurnScrubberTicks(huge, turnScrubberMaxTicks)
	if len(sampled) != turnScrubberMaxTicks || sampled[0].TurnNumber != 1 || sampled[len(sampled)-1].TurnNumber != 200 {
		t.Fatalf("unexpected sampled ticks: len=%d first=%d last=%d", len(sampled), sampled[0].TurnNumber, sampled[len(sampled)-1].TurnNumber)
	}
}
