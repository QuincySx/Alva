//go:build desktop

package charts

import (
	"fmt"
	"math"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub/desktop/internal/blocks"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

const chartLabel = "attempt/reply#2"

func renderChart(data string) (*Renderer, *ui.Tester) {
	r := New()
	text := "结果如下：\n\n```chart\n" + data + "\n```\n"
	opts := &markdown.Options{Code: map[string]func(*ui.Context, *markdown.CodeBlockView){"chart": r.Render}}
	tester := ui.NewTester(func(c *ui.Context) {
		defer r.Bind(blocks.Scope{SessionID: "session", RowID: "attempt/reply", Text: text})()
		markdown.View(c, text, opts)
	}, 1240, 900)
	tester.Frame()
	return r, tester
}

func TestChartCacheBounds(t *testing.T) {
	p := New()
	for i := range 3 * chartCacheEntries {
		p.entry(fmt.Sprintf(`{"type":"bar","x":["a"],"series":[{"data":[%d]}]}`, i+1))
	}
	if len(p.entries) > chartCacheEntries || p.cached > chartCacheBytes {
		t.Fatal("parse cache is unbounded", len(p.entries), p.cached)
	}
	for i := range 2 * chartViewEntries {
		p.view(chartViewKey{"s", fmt.Sprint(i), 1})
	}
	if len(p.views) > chartViewEntries || len(p.viewOrder) > chartViewEntries {
		t.Fatal("view state is unbounded", len(p.views))
	}
}
func chartSelected(p *Renderer) int {
	for _, v := range p.views {
		return v.selected
	}
	return -2
}

func TestWorkspaceChartStackedAreaNullIsAGap(t *testing.T) {
	value, err := product.ParseChart(`{"type":"area","stacked":true,"x":["a","b","c"],"series":[{"data":[1,null,2]},{"data":[1,1,1]}]}`)
	if err != nil {
		t.Fatal(err)
	}
	p := newChartPlot(value)
	if !math.IsNaN(float64(p.ys[0][1])) || !math.IsNaN(float64(p.lo[0][1])) {
		t.Fatal("stacked null was drawn as zero instead of a gap", p.ys[0], p.lo[0])
	}
	for i := range 3 {
		if math.IsNaN(float64(p.ys[1][i])) || p.lo[1][i] == p.ys[1][i] {
			t.Fatal("series above a gap lost its band", i, p.lo[1], p.ys[1])
		}
	}
	// It takes no room: the upper band sits on zero where the null is.
	if p.lo[1][1] != p.y.At(0) || p.lo[1][0] == p.y.At(0) {
		t.Fatal("null took room in the stack", p.lo[1])
	}
	if len(p.dots[0]) != 2 {
		t.Fatal("points beside the gap are lone runs and need dots", p.dots[0])
	}
}

func TestWorkspaceChartPieReadsFoldedSlices(t *testing.T) {
	data := `{"type":"pie","x":["a","b","c","d","e","f","g","HHH","i","j"],"series":[{"data":[10,9,8,7,6,5,4,33,2,1]}]}`
	p, tester := renderChart(data)
	for selected, text := range map[int]string{7: "HHH：33（38.8%）", 8: "i：2（2.4%）"} {
		for _, v := range p.views {
			v.selected = selected
		}
		tester.Frame()
		if !tester.HasText(text) || !tester.HasText("其他 3 项：36（42.4%）") {
			t.Fatal("folded slice reading missing", selected, tester.Texts())
		}
	}
}

func TestWorkspaceChartPieKeyboardWorksWhileHoveredAndLeavingClears(t *testing.T) {
	p, tester := renderChart(`{"type":"pie","title":"平台分布","x":["macOS","Windows","Linux"],"series":[{"name":"用户","data":[52,33,15]}],"unit":"%"}`)
	ring, _ := tester.Find("Chart plot " + chartLabel)
	tester.ClickAt(ring.X+ring.W*0.6, ring.Y+ring.H*0.3) // the first slice, macOS
	tester.Frame()
	if chartSelected(p) != 0 {
		t.Fatal("hover did not choose the slice under the pointer", chartSelected(p))
	}
	tester.Key(0, ui.KeyRight)
	tester.Frame()
	tester.Frame()
	if chartSelected(p) != 1 || !tester.HasText("Windows：33 %（33.0%）") {
		t.Fatal("arrow key choice was overridden by the resting pointer", chartSelected(p))
	}
	tester.Move(ring.X+ring.W*0.6, ring.Y+ring.H*0.31)
	tester.Frame()
	if chartSelected(p) != 0 {
		t.Fatal("moving the pointer did not choose again", chartSelected(p))
	}
	tester.Move(5, 5)
	tester.Frame()
	if chartSelected(p) != -1 {
		t.Fatal("leaving the pie kept a choice", chartSelected(p))
	}
}

func TestWorkspaceChartAreaReductionAndCacheEstimate(t *testing.T) {
	xs, hi := make([]float32, 2000), make([]float32, 2000)
	for i := range xs {
		xs[i], hi[i] = float32(i)/1999, float32(i%97)/97
	}
	hi[1000] = float32(math.NaN())
	idx := chartColumns(nil, xs, nil, hi, 300)
	breaks := 0
	for _, i := range idx {
		if i < 0 {
			breaks++
		}
	}
	if len(idx) > 4*301+2 || breaks != 1 || idx[0] != 0 || idx[len(idx)-1] != 1999 {
		t.Fatal("area reduction is not bounded by pixel columns or lost run ends/breaks", len(idx), breaks)
	}
	// The estimate covers what the entry keeps after drawing.
	points, a, b := make([]string, 2000), make([]string, 2000), make([]string, 2000)
	for i := range points {
		points[i], a[i], b[i] = fmt.Sprint(i), fmt.Sprint(i%97), fmt.Sprint((i*7)%89-40)
	}
	labels := make([]string, 2000)
	for i := range labels {
		labels[i] = fmt.Sprintf("%q", fmt.Sprintf("d%d", i))
	}
	data := `{"type":"area","x":[` + strings.Join(labels, ",") + `],"series":[{"data":[` + strings.Join(a, ",") + `]},{"data":[` + strings.Join(b, ",") + `]}]}`
	p, tester := renderChart(data)
	tester.Frame()
	e := p.entries[data+"\n"]
	if e == nil || e.err != nil {
		t.Fatal("bench-sized area chart not cached", e)
	}
	kept := len(data+"\n") + len(e.chart.Labels)*16 + cap(e.plot.xs)*4 + cap(e.plot.bx)*4 + cap(e.plot.by)*4 + cap(e.plot.idx)*8
	for _, label := range e.chart.Labels {
		kept += len(label)
	}
	for s, series := range e.chart.Series {
		kept += cap(series.Values)*8 + cap(e.plot.ys[s])*4
	}
	if e.bytes < kept {
		t.Fatal("cache byte estimate is below what the entry keeps", e.bytes, kept)
	}
}
