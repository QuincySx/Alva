//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

// The overview has about 28 px per lane. Keep at most three tracks so that
// even a dense batch has usable targets. The waterfall has one row per step.
const maxTraceTracks = 3

type traceTracks struct {
	row   []int
	count [3]int
}

// Bars arrive in start order within each scale. Reuse a track as soon as
// its call finishes, except for simultaneous point events.
func packTraceTracks(bars []product.TraceBar) traceTracks {
	tracks := traceTracks{row: make([]int, len(bars))}
	var last [3][maxTraceTracks]product.TraceBar
	for i, bar := range bars {
		lane := bar.Lane
		row := 0
		for ; row < tracks.count[lane] && row < maxTraceTracks-1; row++ {
			prev := last[lane][row]
			if bar.X0 >= prev.X1 && bar.X0 > prev.X0 {
				break
			}
		}
		last[lane][row] = bar
		tracks.row[i] = row
		tracks.count[lane] = max(tracks.count[lane], row+1)
	}
	return tracks
}

func (tracks traceTracks) rect(r ui.Rect, i int, bar product.TraceBar) ui.Rect {
	box := traceBarRect(r, bar)
	laneHeight := r.H / 3
	height := laneHeight / float32(tracks.count[bar.Lane])
	box.H = min(12, height*0.68)
	box.Y = r.Y + laneHeight*float32(bar.Lane) + height*(float32(tracks.row[i])+0.5) - box.H/2
	return box
}

// Use the same pixel bounds for hover, click and paint. A small, fixed
// tolerance keeps point events reachable without selecting across idle gaps.
func (tracks traceTracks) hit(bars []product.TraceBar, bounds ui.Rect, x, y float32, selected int) int {
	if bounds.W <= 0 || bounds.H <= 0 {
		return -1
	}
	bounds.X, bounds.Y = 0, 0
	best, distance := -1, float32(4)
	for i, bar := range bars {
		box := tracks.rect(bounds, i, bar)
		dy := y - (box.Y + box.H/2)
		if dy < -box.H/2-2 || dy > box.H/2+2 {
			continue
		}
		d := max(box.X-x, x-box.X-box.W, 0)
		// With more than three concurrent calls, repeated clicks on the
		// shared track cycle through the calls under the pointer.
		if d < distance || d == distance && best >= 0 && best <= selected && i > selected {
			best, distance = i, d
		}
	}
	return best
}
