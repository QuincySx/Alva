// INPUT: Representative Mermaid source, MyGo's offline SVG rasterizer and preview resource limits
// OUTPUT: Verification of native bitmaps, visible CJK labels, inert directives and fallback errors
// POS: [L7 Hub UI tests] Exercise the diagram renderer without a window, filesystem or network
//go:build desktop

package mermaid

import (
	"bytes"
	"encoding/xml"
	"errors"
	"math"
	"runtime"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const branchDiagram = `flowchart LR
A["发起请求"] --> B{"是否通过？"}
B -->|是| C["显示结果"]
B -->|否| D["返回修改"]`

func TestRenderDiagrams(t *testing.T) {
	for name, source := range map[string]string{
		"branches":    branchDiagram,
		"top-down":    "graph TD; A[输入]-->B[输出]; B --> C[完成]",
		"inline":      "flowchart; A --> B",
		"sequence":    "sequenceDiagram\nparticipant A as 用户\nparticipant B as 服务\nA->>B: 验证请求\nB-->>A: 处理成功",
		"pie":         "pie showData\ntitle 处理结果\n\"已完成\": 9\n\"待处理\": 2",
		"state":       "stateDiagram-v2\n[*] --> Waiting\nWaiting --> Running: Start\nRunning --> [*]",
		"packet":      "packet-beta\n0-15: \"来源端口\"\n16-31: \"目标端口\"",
		"frontmatter": "---\ntitle: 示例\nconfig:\n  theme: dark\n---\n" + branchDiagram,
	} {
		t.Run(name, func(t *testing.T) {
			for _, dark := range []bool{false, true} {
				diagram, err := Render(source, dark, nil)
				if err != nil {
					t.Fatal(err)
				}
				w, h := diagram.Image.Size()
				if diagram.Width <= 0 || diagram.Height <= 0 || float32(w) < diagram.Width || float32(h) < diagram.Height || w*h > maxRasterPixels {
					t.Fatalf("unexpected native diagram dimensions %v×%v DIP from %d×%d pixels", diagram.Width, diagram.Height, w, h)
				}
			}
		})
	}
}

func TestRenderPaintsLabelsAndAppearance(t *testing.T) {
	if runtime.GOOS != "darwin" {
		t.Skip("pixel comparison requires macOS's built-in CJK fonts")
	}
	if err := theme.RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	const w, h = 650, 300
	light, err := diagramSVG(branchDiagram, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	dark, err := diagramSVG(branchDiagram, true, nil)
	if err != nil {
		t.Fatal(err)
	}
	lightImage, darkImage := light.Image(w, h, nil), dark.Image(w, h, nil)
	if bytes.Equal(lightImage.Pix, darkImage.Pix) {
		t.Fatal("light and dark bitmaps should differ")
	}
	for _, labels := range [][2]string{{"显示结果", "查看数据"}, {"|是|", "|真|"}} {
		svg, err := diagramSVG(strings.Replace(branchDiagram, labels[0], labels[1], 1), false, nil)
		if err != nil {
			t.Fatal(err)
		}
		wantW, wantH := light.Size()
		if gotW, gotH := svg.Size(); wantW != gotW || wantH != gotH {
			t.Fatalf("same-width label replacement changed bounds from %v×%v to %v×%v", wantW, wantH, gotW, gotH)
		}
		if bytes.Equal(lightImage.Pix, svg.Image(w, h, nil).Pix) {
			t.Fatalf("changing visible CJK label %q made no difference to the rendered pixels", labels[0])
		}
	}
}

func TestMermaidUsesAlvaPaletteAndKeepsExplicitStyles(t *testing.T) {
	for _, dark := range []bool{false, true} {
		p := theme.For(dark)
		color := func(c theme.Color) string { return svgColor(theme.UI(c)) }
		flow := branchDiagram + `
E["#5B8FF9"] --> F{"另一个分支"}
style F fill:#5B8FF9,stroke:#24756d,color:#25203e
linkStyle 3 stroke:#24756d,stroke-width:3`
		svg, err := renderSVG(flow, dark, nil)
		if err != nil {
			t.Fatal(err)
		}
		assertMermaidElement(t, svg, "svg", map[string]string{"font-family": theme.FontFamily})
		assertMermaidElement(t, svg, "rect", map[string]string{"fill": color(p.Surface), "width": "100%"})
		assertMermaidElement(t, svg, "rect", map[string]string{"fill": color(p.Subtle), "rx": "4"})
		assertMermaidElement(t, svg, "polygon", map[string]string{"fill": color(p.AccentSoft), "stroke": color(p.Accent)})
		assertMermaidElement(t, svg, "path", map[string]string{"stroke": color(p.Secondary), "marker-end": "url(#arrow)"})
		assertMermaidElement(t, svg, "text", map[string]string{"fill": color(p.Secondary), "dy": "-2"})
		assertMermaidElement(t, svg, "polygon", map[string]string{"fill": "#5B8FF9", "stroke": "#24756d"})
		assertMermaidElement(t, svg, "path", map[string]string{"stroke": "#24756d", "stroke-width": "3"})
		if !bytes.Contains(svg, []byte(">#5B8FF9<")) {
			t.Fatal("a label that looks like a color was changed")
		}
		sequence, err := renderSVG("sequenceDiagram\nA->>B: 请求\nNote over A,B: 等候", dark, nil)
		if err != nil {
			t.Fatal(err)
		}
		assertMermaidElement(t, sequence, "rect", map[string]string{"fill": color(p.AccentSoft), "rx": "8"})
		assertMermaidElement(t, sequence, "line", map[string]string{"stroke": color(p.ControlBorder), "stroke-dasharray": "3,3"})
		assertMermaidElement(t, sequence, "rect", map[string]string{"fill": color(p.WarningBg), "stroke": color(p.Warning)})
		assertMermaidElement(t, sequence, "text", map[string]string{"fill": color(p.Text)})
	}
}

func TestMermaidPieSharesColorsBetweenWedgesAndLegend(t *testing.T) {
	colors := []ui.Color{ui.Hex("#2a78d6"), ui.Hex("#eb6834")}
	for _, dark := range []bool{false, true} {
		svg, err := renderSVG("pie\n\"网页\": 4\n\"桌面\": 2", dark, colors)
		if err != nil {
			t.Fatal(err)
		}
		for _, c := range colors {
			assertMermaidElement(t, svg, "path", map[string]string{"fill": svgColor(c), "stroke-width": "2"})
			assertMermaidElement(t, svg, "rect", map[string]string{"fill": svgColor(c), "rx": "3"})
		}
	}
}

func TestMermaidBranchArrowsMeetDecisionOutline(t *testing.T) {
	svg, err := renderSVG(branchDiagram, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	var layout flowLayout
	if err := layout.readDecisions(svg); err != nil || len(layout.decisions) != 1 {
		t.Fatalf("want one decision, got %d: %v", len(layout.decisions), err)
	}
	d := layout.decisions[0]
	ends, labels, bendX := 0, 0, float64(0)
	if err := visitStaticSVG(svg, func(token xml.Token) error {
		e, ok := token.(xml.StartElement)
		if !ok {
			return nil
		}
		if e.Name.Local == "path" && svgAttr(e, "marker-end") == "url(#arrow)" {
			path := strings.Fields(svgAttr(e, "d"))
			for _, point := range []string{path[0][1:], path[len(path)-1][1:]} {
				p := readFlowPoint(point)
				x, y := math.Abs(p.x-d.center.x), math.Abs(p.y-d.center.y)
				if x <= d.radius.x+.02 && y <= d.radius.y+.02 {
					ends++
					if math.Abs(x/d.radius.x+y/d.radius.y-1) > .002 {
						t.Errorf("connector at %v misses the diamond outline %v", p, d)
					}
				}
			}
			if len(path) == 8 {
				bendX = readFlowPoint(path[3][1:]).x
			}
		}
		if e.Name.Local == "rect" && svgAttr(e, "rx") == "4" && svgAttr(e, "stroke") == "" {
			labels++
			right := svgNumber(svgAttr(e, "x")) + svgNumber(svgAttr(e, "width"))
			if right >= bendX {
				t.Errorf("branch label obscures the bend at x=%v", bendX)
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if ends != 3 || labels != 2 {
		t.Fatalf("got %d decision connectors and %d branch labels", ends, labels)
	}
}

func assertMermaidElement(t *testing.T, svg []byte, name string, attrs map[string]string) {
	t.Helper()
	found := false
	if err := visitStaticSVG(svg, func(token xml.Token) error {
		e, ok := token.(xml.StartElement)
		if !ok || e.Name.Local != name {
			return nil
		}
		for key, value := range attrs {
			if svgAttr(e, key) != value {
				return nil
			}
		}
		found = true
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if !found {
		t.Fatalf("missing <%s> with %v", name, attrs)
	}
}

func TestPreviewIgnoresClickAndConfig(t *testing.T) {
	want, err := diagramSVG(branchDiagram, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	decorated := "%%{init: {\n  \"theme\": \"dark\"\n}}%%\n" + branchDiagram + "\nclick A href \"https://example.invalid/\""
	got, err := diagramSVG(decorated, false, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(want.Image(420, 210, nil).Pix, got.Image(420, 210, nil).Pix) {
		t.Fatal("interaction or config directive changed the drawing")
	}
}

func TestPreviewRejectsUnsafeOrOversizeDrawing(t *testing.T) {
	for name, source := range map[string]string{
		"oversize source": strings.Repeat("a", maxSourceBytes+1),
		"too many lines":  "flowchart LR\n" + strings.Repeat("A\n", maxStatements),
		"dense flow":      "flowchart LR\n" + strings.Repeat("A & ", 15) + "A --> " + strings.Repeat("B & ", 15) + "B",
		"packet bit span": "---\ntitle: Presentation\n---\naccTitle: header\npacket-beta\n0-8191: \"Long\"",
		"oversize layout": "graph LR\nA[" + strings.Repeat("字", maxImageSide/7) + "]",
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Render(source, false, nil); !errors.Is(err, errBudget) {
				t.Fatalf("got %v, want budget error", err)
			}
		})
	}
	for name, source := range map[string]string{
		"malformed":   "flowchart LR\nA -->",
		"unsupported": "a kind that Mermaid does not parse",
		"composite":   "stateDiagram-v2\nstate Processing { %% waiting and processing\n    [*] --> Waiting\n    Waiting --> Running\n}",
		"edge markup": `graph LR
A --> B
linkStyle default stroke-width:1" onload="alert(1)`,
	} {
		t.Run(name, func(t *testing.T) {
			if _, err := Render(source, false, nil); err == nil {
				t.Fatal("expected an error for source fallback")
			}
		})
	}
}

func TestStaticSVGAllowsOnlyLocalMarkerReferences(t *testing.T) {
	for _, attr := range []string{"marker-start", "marker-mid", "marker-end"} {
		if err := visitStaticSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg"><path `+attr+`="url(#arrow)"/></svg>`), nil); err != nil {
			t.Fatalf("local %s reference rejected: %v", attr, err)
		}
	}
	for _, xml := range []string{
		`<script>console.log(0)</script>`,
		`<a href="https://example.invalid"><rect/></a>`,
		`<image href="file:///file"/>`,
		`<rect fill="url(https://example.invalid)"/>`,
		`<path marker-end="url(https://example.invalid#arrow)"/>`,
		`<path onclick="alert(0)"/>`,
		`<style>rect { fill: red }</style>`,
	} {
		if err := visitStaticSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg">`+xml+`</svg>`), nil); !errors.Is(err, errSVG) {
			t.Fatalf("invalid SVG case %q unexpectedly permitted: %v", xml, err)
		}
	}
}
