// INPUT: Mermaid source, desktop appearance and chart colors, pinned go-mermaid and MyGo static SVG/bitmap painter
// OUTPUT: Render produces a bounded native bitmap at the diagram's intrinsic size in DIPs
// POS: [L7 Hub UI] Offline Mermaid rendering without a window, interpreter or active document
//go:build desktop

package mermaid

import (
	"bytes"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"math"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/egoist/mygo/ui"
	gomerm "github.com/zkrebbekx/go-mermaid"
)

const (
	maxSourceBytes    = 8 << 10
	maxStatements     = 256
	maxFlowchartEdges = 224
	maxPacketBit      = 1023
	maxSVGBytes       = 512 << 10
	maxImageSide      = 4096
	maxRasterPixels   = 2 << 20
)

var (
	errBudget = errors.New("Mermaid diagram exceeds the preview budget")
	errSVG    = errors.New("Mermaid renderer returned an invalid static drawing")
	connector = regexp.MustCompile(`[-.=<>~]+`)
	markerURL = regexp.MustCompile(`^url\(#[a-z0-9_-]+\)$`)
)

type Diagram struct {
	Image         *ui.Bitmap
	Width, Height float32 // DIPs, independent of the bitmap's pixel density
}

// Render parses, lays out and rasterizes one diagram. Call it off the UI thread.
func Render(source string, dark bool, chartColors []ui.Color) (Diagram, error) {
	svg, err := diagramSVG(source, dark, chartColors)
	if err != nil {
		return Diagram{}, err
	}
	w, h := svg.Size()
	if !(w > 0 && h > 0 && w <= maxImageSide && h <= maxImageSide) {
		return Diagram{}, errBudget
	}
	pixelW, pixelH := int(math.Ceil(float64(w))), int(math.Ceil(float64(h)))
	if pixelW*pixelH > maxRasterPixels {
		return Diagram{}, errBudget
	}
	if pixelW <= maxImageSide/2 && pixelH <= maxImageSide/2 && pixelW*pixelH <= maxRasterPixels/4 {
		pixelW, pixelH = pixelW*2, pixelH*2
	}
	return Diagram{Image: ui.NewBitmap(svg.Image(pixelW, pixelH, nil)), Width: w, Height: h}, nil
}

func diagramSVG(source string, dark bool, chartColors []ui.Color) (*ui.SVG, error) {
	raw, err := renderSVG(source, dark, chartColors)
	if err != nil {
		return nil, err
	}
	return ui.ParseSVG(raw)
}

func renderSVG(source string, dark bool, chartColors []ui.Color) ([]byte, error) {
	source, kind, err := prepareSource(source)
	if err != nil {
		return nil, err
	}
	style := newDiagramStyle(kind, dark, chartColors)
	raw, err := gomerm.Render(source, style.options()...)
	if err != nil {
		return nil, err
	}
	if len(raw) > maxSVGBytes {
		return nil, errBudget
	}
	return style.svg(raw)
}

func prepareSource(source string) (string, string, error) {
	if len(source) > maxSourceBytes || strings.Count(source, "\n")+strings.Count(source, ";") >= maxStatements {
		return "", "", errBudget
	}
	if !utf8.ValidString(source) {
		return "", "", errors.New("Mermaid source is not UTF-8")
	}
	lines := strings.Split(strings.TrimSpace(strings.TrimPrefix(source, "\uFEFF")), "\n")
	frontmatter := strings.TrimSpace(lines[0]) == "---"
	directive, kind := false, ""
	flowConnectors, flowJoins := 0, 0
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if frontmatter {
			if i > 0 && trimmed == "---" {
				frontmatter = false
			}
			continue // The renderer reads title only from front matter.
		}
		if directive || strings.HasPrefix(trimmed, "%%{") {
			directive = !strings.Contains(trimmed, "}%%")
			lines[i] = ""
			continue
		}
		if trimmed == "" || strings.HasPrefix(trimmed, "%%") || strings.HasPrefix(trimmed, "accTitle:") || strings.HasPrefix(trimmed, "accDescr:") {
			continue
		}
		if kind == "" {
			header, rest, inline := strings.Cut(trimmed, ";")
			if fields := strings.Fields(header); len(fields) > 0 {
				kind = strings.ToLower(strings.TrimRight(fields[0], ":"))
			}
			// The upstream lexer accepts a semicolon as a statement break,
			// but its diagram detector only looks at the first word.
			if inline && (kind == "graph" || kind == "flowchart") {
				lines[i] = header + "\n" + rest
			}
		}
		switch kind {
		case "graph", "flowchart":
			if strings.HasPrefix(trimmed, "click ") {
				lines[i] = "" // Keep the node, discard its navigation target.
				continue
			}
			// The pinned renderer interpolates custom edge stroke widths into
			// SVG quotes. Reject a quoted style before it reaches that renderer.
			if strings.HasPrefix(trimmed, "linkStyle ") && strings.Contains(trimmed, `"`) {
				return "", "", errSVG
			}
			flowConnectors += len(connector.FindAllStringIndex(trimmed, -1))
			flowJoins += strings.Count(trimmed, "&")
		case "statediagram", "statediagram-v2":
			// This version of the renderer recurses through composite members
			// without detecting cycles. Only flat state diagrams can be previewed.
			data, _, _ := strings.Cut(trimmed, "%%")
			if strings.HasPrefix(data, "state ") && strings.HasSuffix(strings.TrimSpace(data), "{") {
				return "", "", fmt.Errorf("%w: composite state diagram", gomerm.ErrUnsupported)
			}
		case "packet", "packet-beta":
			// Packet output expands a single bit range into 32-bit rows.
			data, _, _ := strings.Cut(trimmed, "%%")
			if bitRange, _, ok := strings.Cut(data, ":"); ok {
				for _, index := range strings.Split(bitRange, "-") {
					if bit, err := strconv.Atoi(strings.TrimSpace(index)); err == nil && bit > maxPacketBit {
						return "", "", errBudget
					}
				}
			}
		}
	}
	// In A & B --> C & D the two endpoint lists multiply. Count the
	// upper bound before handing the source to the upstream graph builder.
	if flowConnectors+2*flowJoins+flowJoins*flowJoins/4 > maxFlowchartEdges {
		return "", "", errBudget
	}
	return strings.Join(lines, "\n"), kind, nil
}

// visitStaticSVG admits only the primitive drawing types produced by the pinned
// renderer. Even its output stays out of a browser and carries no external
// references, CSS or executable attributes into the native painter.
func visitStaticSVG(raw []byte, visit func(xml.Token) error) error {
	decoder := xml.NewDecoder(bytes.NewReader(raw))
	depth, elements := 0, 0
	const svgNamespace = "http://www.w3.org/2000/svg"
	for {
		token, err := decoder.Token()
		if err == io.EOF {
			if depth != 0 || elements == 0 {
				return errSVG
			}
			return nil
		}
		if err != nil {
			return fmt.Errorf("%w: %w", errSVG, err)
		}
		switch node := token.(type) {
		case xml.StartElement:
			if node.Name.Space != svgNamespace || (depth == 0) != (node.Name.Local == "svg") || (depth == 0 && elements != 0) {
				return errSVG
			}
			switch node.Name.Local {
			case "svg", "defs", "marker", "desc", "title", "g", "text", "tspan", "rect", "circle", "ellipse", "line", "polygon", "polyline", "path":
			default:
				return errSVG
			}
			depth++
			elements++
			if depth > 24 || elements > 4096 {
				return errBudget
			}
			for _, attr := range node.Attr {
				name := strings.ToLower(attr.Name.Local)
				value := strings.ToLower(strings.TrimSpace(attr.Value))
				if attr.Name.Space != "" || name == "href" || name == "style" || strings.HasPrefix(name, "on") {
					return errSVG
				}
				marker := name == "marker-start" || name == "marker-mid" || name == "marker-end"
				if strings.Contains(value, "url(") && (!marker || !markerURL.MatchString(value)) {
					return errSVG
				}
			}
		case xml.EndElement:
			depth--
		case xml.CharData:
			if depth == 0 && len(bytes.TrimSpace(node)) > 0 {
				return errSVG
			}
		case xml.Comment:
		default:
			return errSVG
		}
		if visit != nil {
			if err := visit(token); err != nil {
				return err
			}
		}
	}
}
