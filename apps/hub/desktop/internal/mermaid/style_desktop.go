// INPUT: Alva Kit design tokens, the transcript chart palette and the pinned Mermaid renderer's static SVG.
// OUTPUT: Alva light and dark diagram styling with native-size labels and consistent categorical colors.
// POS: [L7 Hub UI] Adapts generated diagram primitives to the message stream's appearance.
//go:build desktop

package mermaid

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"

	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	gomerm "github.com/zkrebbekx/go-mermaid"
)

type diagramStyle struct {
	kind, name                       string
	paper, node, outline, text, edge string
	accent, accentSoft               string
	note, noteOutline                string
	series                           []ui.Color
}

func newDiagramStyle(kind string, dark bool, colors []ui.Color) diagramStyle {
	p := theme.For(dark)
	name := "alva-light"
	if dark {
		name = "alva-dark"
	}
	return diagramStyle{
		kind: kind, name: name, series: colors,
		paper: svgColor(theme.UI(p.Surface)), node: svgColor(theme.UI(p.Subtle)),
		outline: svgColor(theme.UI(p.ControlBorder)), text: svgColor(theme.UI(p.Text)), edge: svgColor(theme.UI(p.Secondary)),
		accent: svgColor(theme.UI(p.Accent)), accentSoft: svgColor(theme.UI(p.AccentSoft)),
		note: svgColor(theme.UI(p.WarningBg)), noteOutline: svgColor(theme.UI(p.Warning)),
	}
}

func (s diagramStyle) options() []gomerm.Option {
	return []gomerm.Option{
		gomerm.WithCustomTheme(s.name, gomerm.Palette{
			Background: s.paper, NodeFill: s.node, NodeStroke: s.outline, Text: s.text, Edge: s.edge,
		}),
		gomerm.WithFont(theme.FontFamily, theme.FontSizeBody),
		gomerm.WithPadding(theme.Space3),
		gomerm.WithCurvedEdges(true),
	}
}

func (s diagramStyle) svg(raw []byte) ([]byte, error) {
	var out bytes.Buffer
	enc := xml.NewEncoder(&out)
	wedge, swatch := 0, 0
	var flow flowLayout
	if s.kind == "graph" || s.kind == "flowchart" {
		if err := flow.readDecisions(raw); err != nil {
			return nil, err
		}
	}
	err := visitStaticSVG(raw, func(token xml.Token) error {
		switch e := token.(type) {
		case xml.StartElement:
			// The validated tree already declares the SVG namespace at the root.
			e.Name.Space = ""
			switch s.kind {
			case "graph", "flowchart":
				s.flowchart(&e, &flow)
			case "sequencediagram":
				s.sequence(&e)
			case "pie":
				if svgAttr(e, "stroke") == s.paper && (e.Name.Local == "path" || e.Name.Local == "circle") {
					s.colorSeries(&e, wedge)
					setSVGAttr(&e, "stroke-width", "2")
					wedge++
				} else if e.Name.Local == "rect" && svgAttr(e, "x") != "" {
					s.colorSeries(&e, swatch)
					setSVGAttr(&e, "rx", "3")
					swatch++
				}
			}
			token = e
		case xml.EndElement:
			e.Name.Space = ""
			token = e
		}
		return enc.EncodeToken(token)
	})
	if err != nil {
		return nil, err
	}
	if err = enc.Close(); err != nil {
		return nil, err
	}
	if out.Len() > maxSVGBytes {
		return nil, errBudget
	}
	return out.Bytes(), nil
}

func (s diagramStyle) flowchart(e *xml.StartElement, flow *flowLayout) {
	fill, stroke := svgAttr(*e, "fill"), svgAttr(*e, "stroke")
	switch e.Name.Local {
	case "marker":
		setSVGAttr(e, "markerWidth", "6")
		setSVGAttr(e, "markerHeight", "6")
		setSVGAttr(e, "refX", "10")
	case "path":
		if stroke != "" && fill == "none" {
			if svgAttr(*e, "stroke-width") != "" {
				flow.edge(e)
			}
			setSVGAttr(e, "stroke-linecap", "round")
			setSVGAttr(e, "stroke-linejoin", "round")
		}
	case "rect":
		if fill == s.paper && stroke == "" && svgAttr(*e, "x") != "" {
			// The renderer masks the connector behind the label. Give that
			// mask a visible surface so it reads as part of the connection.
			setSVGAttr(e, "fill", s.node)
			setSVGAttr(e, "rx", strconv.Itoa(theme.RadiusSmall))
			flow.labelBox(e)
		} else if stroke != "" && svgAttr(*e, "rx") == "" {
			setSVGAttr(e, "rx", strconv.Itoa(theme.RadiusSmall))
		}
	case "polygon":
		if _, decision := decisionOutline(svgAttr(*e, "points")); decision && fill == s.node && stroke == s.outline {
			setSVGAttr(e, "fill", s.accentSoft)
			setSVGAttr(e, "stroke", s.accent)
			setSVGAttr(e, "stroke-linejoin", "round")
		}
	case "text":
		if svgAttr(*e, "dy") == "-2" {
			setSVGAttr(e, "fill", s.edge)
			flow.labelText(e)
		}
	}
}

func (s diagramStyle) sequence(e *xml.StartElement) {
	switch e.Name.Local {
	case "line":
		if svgAttr(*e, "stroke-dasharray") == "3,3" {
			setSVGAttr(e, "stroke", s.outline)
		}
	case "rect":
		switch {
		case svgAttr(*e, "rx") == "3":
			setSVGAttr(e, "fill", s.accentSoft)
			setSVGAttr(e, "rx", strconv.Itoa(theme.RadiusCtrl))
		case svgAttr(*e, "fill") == "#FFF5AD":
			setSVGAttr(e, "fill", s.note)
			setSVGAttr(e, "stroke", s.noteOutline)
			setSVGAttr(e, "rx", strconv.Itoa(theme.RadiusSmall))
		}
	}
}

func (s diagramStyle) colorSeries(e *xml.StartElement, i int) {
	if len(s.series) != 0 {
		setSVGAttr(e, "fill", svgColor(s.series[i%len(s.series)]))
	}
}

func svgColor(c ui.Color) string { return fmt.Sprintf("#%02x%02x%02x", c.R, c.G, c.B) }

func svgAttr(e xml.StartElement, name string) string {
	for _, attr := range e.Attr {
		if attr.Name.Local == name {
			return attr.Value
		}
	}
	return ""
}

func setSVGAttr(e *xml.StartElement, name, value string) {
	for i, attr := range e.Attr {
		if attr.Name.Local == name {
			e.Attr[i].Value = value
			return
		}
	}
	e.Attr = append(e.Attr, xml.Attr{Name: xml.Name{Local: name}, Value: value})
}
