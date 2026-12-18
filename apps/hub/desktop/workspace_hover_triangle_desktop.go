//go:build desktop

package hubdesktop

import (
	"time"

	"github.com/egoist/mygo/ui"
)

const (
	modelHoverOpenDelay     = 90 * time.Millisecond
	modelHoverTriangleGrace = 240 * time.Millisecond
)

type safeTriangleHoverState struct {
	initialized   bool
	prevPointer   ui.Point
	anchorPointer ui.Point
	pendingKey    string
	pendingAt     time.Time
}

func (s *safeTriangleHoverState) reset() {
	*s = safeTriangleHoverState{}
}

func (s *safeTriangleHoverState) lockKey(key string, pointer ui.Point, hasPointer bool) {
	s.pendingKey = ""
	s.pendingAt = time.Time{}
	if hasPointer {
		s.anchorPointer = pointer
		s.prevPointer = pointer
		s.initialized = true
	}
}

func (s *safeTriangleHoverState) update(
	now time.Time,
	cur ui.Point,
	hasPointer bool,
	hoveredRow string,
	pickerRect, optionsRect ui.Rect,
	activeKey string,
	optionsHovered bool,
) (nextKey string, schedule time.Duration) {
	if !hasPointer {
		return activeKey, 0
	}
	moved := !s.initialized || cur.X != s.prevPointer.X || cur.Y != s.prevPointer.Y
	prev := s.prevPointer
	if !s.initialized {
		prev = cur
		s.anchorPointer = cur
		s.initialized = true
	}
	defer func() { s.prevPointer = cur }()

	// Inside the floating options panel: always keep active row locked.
	if optionsHovered {
		s.pendingKey = ""
		return activeKey, 0
	}

	// Opening from closed state: brief hover-intent delay avoids flash on graze.
	if activeKey == "" {
		if hoveredRow == "" {
			s.pendingKey = ""
			return "", 0
		}
		if s.pendingKey != hoveredRow {
			s.pendingKey = hoveredRow
			s.pendingAt = now
			return "", modelHoverOpenDelay
		}
		if elapsed := now.Sub(s.pendingAt); elapsed < modelHoverOpenDelay {
			return "", modelHoverOpenDelay - elapsed
		}
		s.pendingKey = ""
		s.anchorPointer = cur
		return hoveredRow, 0
	}

	// Already open for activeKey.
	if optionsRect.W > 0 && inOptionsBridge(cur, pickerRect, optionsRect) {
		s.pendingKey = ""
		return activeKey, 0
	}
	if hoveredRow == activeKey {
		s.pendingKey = ""
		if moved {
			// Refresh the triangle apex while the cursor rests on the active row
			// unless it is actively moving diagonally toward the options panel.
			if !movingTowardOptions(prev, cur, pickerRect, optionsRect) {
				s.anchorPointer = cur
			}
		}
		return activeKey, 0
	}
	if hoveredRow == "" {
		// Crossing a 4px row gap inside the picker keeps the active options steady.
		s.pendingKey = ""
		return activeKey, 0
	}

	// Moving onto a different row: protect diagonal travel toward the options panel
	// using a dynamic safe triangle from anchorPointer to the panel's facing edge.
	if optionsRect.W > 0 {
		top, bottom := optionsFacingEdge(pickerRect, optionsRect)
		if pointInTriangle(cur, s.anchorPointer, top, bottom) {
			if s.pendingKey != hoveredRow || movingTowardOptions(prev, cur, pickerRect, optionsRect) {
				s.pendingKey = hoveredRow
				s.pendingAt = now
				return activeKey, modelHoverTriangleGrace
			}
			if elapsed := now.Sub(s.pendingAt); elapsed < modelHoverTriangleGrace {
				return activeKey, modelHoverTriangleGrace - elapsed
			}
		}
	}

	// Warm-up switch: outside the safe triangle (vertical browse) or grace expired.
	s.pendingKey = ""
	s.anchorPointer = cur
	return hoveredRow, 0
}

func optionsFacingEdge(pickerRect, optionsRect ui.Rect) (top, bottom ui.Point) {
	const pad float32 = 12
	x := optionsRect.X
	if optionsRect.X+optionsRect.W <= pickerRect.X+2 {
		x = optionsRect.X + optionsRect.W
	}
	return ui.Point{X: x, Y: optionsRect.Y - pad}, ui.Point{X: x, Y: optionsRect.Y + optionsRect.H + pad}
}

func movingTowardOptions(prev, cur ui.Point, pickerRect, optionsRect ui.Rect) bool {
	if optionsRect.W <= 0 {
		return false
	}
	if optionsRect.X+optionsRect.W <= pickerRect.X+2 {
		return cur.X < prev.X-0.5
	}
	return cur.X > prev.X+0.5
}

func inOptionsBridge(p ui.Point, pickerRect, optionsRect ui.Rect) bool {
	if pickerRect.W <= 0 || optionsRect.W <= 0 {
		return false
	}
	const pad float32 = 10
	minY := min(pickerRect.Y, optionsRect.Y) - pad
	maxY := max(pickerRect.Y+pickerRect.H, optionsRect.Y+optionsRect.H) + pad
	if p.Y < minY || p.Y > maxY {
		return false
	}
	if optionsRect.X+optionsRect.W <= pickerRect.X+2 {
		return p.X >= optionsRect.X+optionsRect.W-2 && p.X <= pickerRect.X+2
	}
	return p.X >= pickerRect.X+pickerRect.W-2 && p.X <= optionsRect.X+2
}

func pointInTriangle(p, a, b, c ui.Point) bool {
	sign := func(p1, p2, p3 ui.Point) float32 {
		return (p1.X-p3.X)*(p2.Y-p3.Y) - (p2.X-p3.X)*(p1.Y-p3.Y)
	}
	d1 := sign(p, a, b)
	d2 := sign(p, b, c)
	d3 := sign(p, c, a)
	hasNeg := d1 < 0 || d2 < 0 || d3 < 0
	hasPos := d1 > 0 || d2 > 0 || d3 > 0
	return !(hasNeg && hasPos)
}
