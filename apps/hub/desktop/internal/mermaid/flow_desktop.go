// INPUT: The pinned renderer's diamond vertices, edge waypoints and label bounds.
// OUTPUT: Connectors clipped to their decision outlines, and short labels beside clear bends.
// POS: [L7 Hub UI] Refines the generated positions without replacing flowchart layout.
//go:build desktop

package mermaid

import (
	"encoding/xml"
	"math"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit/theme"
)

type flowPoint struct{ x, y float64 }

type flowDecision struct{ center, radius flowPoint }

type flowLayout struct {
	decisions []flowDecision
	bend      [4]flowPoint
	hasBend   bool
	labelMove flowPoint
}

func (f *flowLayout) readDecisions(raw []byte) error {
	return visitStaticSVG(raw, func(token xml.Token) error {
		e, ok := token.(xml.StartElement)
		if ok && e.Name.Local == "polygon" {
			if d, ok := decisionOutline(svgAttr(e, "points")); ok {
				f.decisions = append(f.decisions, d)
			}
		}
		return nil
	})
}

// The renderer emits diamond vertices in top, right, bottom, left order.
func decisionOutline(points string) (flowDecision, bool) {
	v := strings.Fields(points)
	if len(v) != 4 {
		return flowDecision{}, false
	}
	top, right, bottom, left := readFlowPoint(v[0]), readFlowPoint(v[1]), readFlowPoint(v[2]), readFlowPoint(v[3])
	if top.x != bottom.x || right.y != left.y || right.x <= left.x || bottom.y <= top.y {
		return flowDecision{}, false
	}
	return flowDecision{
		center: flowPoint{top.x, right.y}, radius: flowPoint{(right.x - left.x) / 2, (bottom.y - top.y) / 2},
	}, true
}

// Upstream routes to the node's bounding box. Intersect its existing
// horizontal or vertical terminal segment with the actual diamond outline.
func (f *flowLayout) clip(p, neighbor flowPoint) flowPoint {
	const roundingTolerance = .02 // upstream writes coordinates to two decimals
	for _, d := range f.decisions {
		x, y := math.Abs(p.x-d.center.x), math.Abs(p.y-d.center.y)
		switch {
		case p.y == neighbor.y && math.Abs(x-d.radius.x) <= roundingTolerance && y < d.radius.y:
			p.x = d.center.x + math.Copysign(d.radius.x*(1-y/d.radius.y), p.x-d.center.x)
			return p
		case p.x == neighbor.x && math.Abs(y-d.radius.y) <= roundingTolerance && x < d.radius.x:
			p.y = d.center.y + math.Copysign(d.radius.y*(1-x/d.radius.x), p.y-d.center.y)
			return p
		}
	}
	return p
}

func (f *flowLayout) edge(e *xml.StartElement) {
	f.hasBend, f.labelMove = false, flowPoint{}
	d := strings.Fields(svgAttr(*e, "d"))
	n := len(d)
	if n < 2 || !strings.HasPrefix(d[0], "M") || !strings.HasPrefix(d[n-1], "L") {
		return
	}
	first, last := readFlowPoint(d[0][1:]), readFlowPoint(d[n-1][1:])
	if n == 2 {
		start, end := f.clip(first, last), f.clip(last, first)
		if start != first || end != last {
			setSVGAttr(e, "d", "M"+start.svg()+" L"+end.svg())
		}
		return
	}
	if n < 6 || d[1][0] != 'Q' || d[3][0] != 'Q' || d[n-3][0] != 'Q' {
		return
	}
	// Each Q control is a waypoint. Keep the outer curve midpoints in
	// sync when clipping an endpoint further into its bounding box.
	a, b := readFlowPoint(d[3][1:]), readFlowPoint(d[n-3][1:])
	f.hasBend, f.bend = n == 8, [4]flowPoint{first, a, b, last}
	start, end := f.clip(first, a), f.clip(last, b)
	if start != first {
		d[0], d[1], d[2] = "M"+start.svg(), "Q"+start.svg(), start.midpoint(a).svg()
	}
	if end != last {
		d[n-2], d[n-1] = b.midpoint(end).svg(), "L"+end.svg()
	}
	if start != first || end != last {
		setSVGAttr(e, "d", strings.Join(d, " "))
	}
}

func (f *flowLayout) labelBox(e *xml.StartElement) {
	if !f.hasBend {
		return
	}
	pos := flowPoint{svgNumber(svgAttr(*e, "x")), svgNumber(svgAttr(*e, "y"))}
	w, h := svgNumber(svgAttr(*e, "width")), svgNumber(svgAttr(*e, "height"))
	if h != theme.FontSizeBody+4 || w > theme.Space8 {
		return
	}
	from, a, b, to := f.bend[0], f.bend[1], f.bend[2], f.bend[3]
	center := a.midpoint(b)
	// Preserve anchors already staggered along parallel paths by the layout.
	if math.Abs(pos.x+w/2-center.x) > theme.Space1 || math.Abs(pos.y+h-4-center.y) > theme.Space1 {
		return
	}
	next := pos
	switch {
	case a.x == b.x && math.Abs(a.y-b.y) >= h+2*theme.Space2:
		// Fit the entire chip in the gap between the two node columns.
		if gap := center.x - min(from.x, to.x) - w; gap >= theme.Space1 {
			next = flowPoint{center.x - w - min(gap, theme.Space2), center.y - h/2}
		}
	case a.y == b.y && math.Abs(a.x-b.x) >= w+2*theme.Space2:
		if gap := center.y - min(from.y, to.y) - h; gap >= theme.Space1 {
			next = flowPoint{center.x - w/2, center.y - h - min(gap, theme.Space2)}
		}
	}
	f.labelMove = flowPoint{next.x - pos.x, next.y - pos.y}
	setSVGAttr(e, "x", flowNumber(next.x))
	setSVGAttr(e, "y", flowNumber(next.y))
}

func (f *flowLayout) labelText(e *xml.StartElement) {
	if f.labelMove == (flowPoint{}) {
		return
	}
	setSVGAttr(e, "x", flowNumber(svgNumber(svgAttr(*e, "x"))+f.labelMove.x))
	setSVGAttr(e, "y", flowNumber(svgNumber(svgAttr(*e, "y"))+f.labelMove.y))
}

func readFlowPoint(s string) flowPoint {
	x, y, _ := strings.Cut(s, ",")
	return flowPoint{svgNumber(x), svgNumber(y)}
}

func (p flowPoint) midpoint(q flowPoint) flowPoint {
	return flowPoint{(p.x + q.x) / 2, (p.y + q.y) / 2}
}
func (p flowPoint) svg() string   { return flowNumber(p.x) + "," + flowNumber(p.y) }
func flowNumber(f float64) string { return strconv.FormatFloat(f, 'f', 2, 64) }

func svgNumber(s string) float64 {
	f, _ := strconv.ParseFloat(s, 64)
	return f
}
