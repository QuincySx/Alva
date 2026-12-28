package smallpen

import (
	"fmt"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

// Generate only the utility classes the expanded document needs. Names are
// restricted to identifiers or numeric dimensions, never arbitrary CSS.
var (
	previewClasses       = regexp.MustCompile(`\sclass="([^"]*)"`)
	previewUtility       = regexp.MustCompile(`^([a-z]+(?:-[wh])?)-(?:([a-z0-9][a-z0-9-]{0,63})|\[([0-9.]+(?:px|fr|%)?(?:_[0-9.]+(?:px|fr|%)){0,15})\])$`)
	previewGridColumns   = regexp.MustCompile(`^grid-cols-\[([0-9.]+(?:px|fr)(?:_[0-9.]+(?:px|fr)){0,15})\]$`)
	previewWidth         = regexp.MustCompile(`(?:^|\s)w-\[([0-9]+)px\]`)
	previewHeight        = regexp.MustCompile(`(?:^|\s)h-\[([0-9]+)px\]`)
	previewViewportWidth = regexp.MustCompile(`--size-viewport-width:\s*([0-9]+)px`)
)

var dimensionCSS = map[string]string{
	"w": "width", "h": "height", "min-w": "min-width", "max-w": "max-width", "min-h": "min-height", "max-h": "max-height",
	"gap": "gap", "p": "padding", "px": "padding-inline", "py": "padding-block", "pl": "padding-left", "pr": "padding-right", "pt": "padding-top", "pb": "padding-bottom",
	"m": "margin", "mx": "margin-inline", "my": "margin-block", "mt": "margin-top", "mb": "margin-bottom", "ml": "margin-left", "mr": "margin-right",
	"inset": "inset", "left": "left", "right": "right", "top": "top", "bottom": "bottom",
}

func previewRule(class string) string {
	if len(class) > 160 {
		return ""
	}
	if m := previewGridColumns.FindStringSubmatch(class); m != nil {
		return "grid-template-columns:" + strings.ReplaceAll(m[1], "_", " ")
	}
	m := previewUtility.FindStringSubmatch(class)
	if m == nil {
		return ""
	}
	prefix, key, value := m[1], m[2], m[3]
	if prop := dimensionCSS[prefix]; prop != "" {
		if value == "" {
			switch key {
			case "full":
				value = "100%"
			case "fit":
				value = "fit-content"
			case "0":
				value = "0"
			default:
				if n, err := strconv.ParseUint(key, 10, 16); err == nil {
					value = fmt.Sprintf("var(--spacing-%s,%dpx)", key, 4*n)
				} else if strings.HasSuffix(prop, "width") || strings.HasSuffix(prop, "height") {
					value = "var(--size-" + key + ")"
				} else {
					value = "var(--spacing-" + key + ")"
				}
			}
		}
		return prop + ":" + value
	}
	if value != "" {
		switch prefix {
		case "opacity":
			return "opacity:" + value
		case "rounded":
			return "border-radius:" + value
		case "leading":
			return "line-height:" + value
		}
		return ""
	}
	switch prefix {
	case "bg":
		return "background-color:var(--color-" + key + ")"
	case "text":
		switch key {
		case "caption", "body", "subtitle", "heading", "display", "icon", "icon-small":
			return "font-size:var(--text-" + key + ")"
		case "left", "right", "center":
			return "text-align:" + key
		}
		return "color:var(--color-" + key + ")"
	case "type":
		if strings.HasPrefix(key, "mono-") {
			return "font:var(--type-" + key + ",400 13px/1.5 ui-monospace),ui-monospace,Menlo,monospace"
		}
		fallback := "inherit"
		switch key {
		case "heading", "body", "caption", "subtitle", "display":
			fallback = "400 var(--text-" + key + ")/1.5 system-ui"
		}
		return "font:var(--type-" + key + "," + fallback + "),system-ui,sans-serif"
	case "border":
		switch key {
		case "inside":
			return ""
		case "focus":
			return "border-style:solid;border-width:var(--border-focus,2px)"
		case "b", "l", "r", "t":
			return "border-" + map[string]string{"b": "bottom", "l": "left", "r": "right", "t": "top"}[key] + "-width:1px"
		}
		return "border-color:var(--color-" + key + ")"
	case "opacity":
		return "opacity:var(--opacity-" + key + ")"
	case "shadow":
		return "box-shadow:var(--shadow-" + key + ")"
	case "rounded":
		return "border-radius:var(--radius-" + key + ")"
	}
	return ""
}

func previewLayoutCSS(markup, canvasClasses, tokens string, actualSize bool) string {
	seen := map[string]bool{}
	var classes []string
	for _, m := range previewClasses.FindAllStringSubmatch(markup, -1) {
		for _, v := range strings.Fields(m[1]) {
			if !seen[v] && len(classes) < 1024 {
				seen[v] = true
				classes = append(classes, v)
			}
		}
	}
	// A single-side padding must win over its shorthand, independent of
	// the first node on which a utility happened to appear.
	order := func(s string) int {
		k, _, _ := strings.Cut(s, "-")
		switch k {
		case "px", "py", "mx", "my":
			return 1
		case "pl", "pr", "pt", "pb", "ml", "mr", "mt", "mb":
			return 2
		}
		return 0
	}
	sort.SliceStable(classes, func(i, j int) bool { return order(classes[i]) < order(classes[j]) })
	var b strings.Builder
	for _, class := range classes {
		if rule := previewRule(class); rule != "" {
			fmt.Fprintf(&b, "[class~=\"%s\"]{%s}\n", class, rule)
		}
	}
	// Lay out at the design size before reducing the whole canvas. WebKit
	// clamps small fonts during CSS zoom, causing text to overlap in narrow
	// panes. A transform keeps text and geometry on the same scale.
	if !actualSize {
		width := 0
		if m := previewWidth.FindStringSubmatch(canvasClasses); m != nil {
			width, _ = strconv.Atoi(m[1])
		} else if strings.Contains(canvasClasses, "w-viewport-width") {
			width = 1440
			if m := previewViewportWidth.FindStringSubmatch(tokens); m != nil {
				width, _ = strconv.Atoi(m[1])
			}
		}
		// Intrinsic review boards hold several independent scenes side by side.
		// Wrap only their first row level; never reflow normal page internals.
		if width == 0 && strings.Contains(canvasClasses, "w-fit") {
			b.WriteString(`.sp-preview-frame:has(> [data-canvas].w-fit){width:100%}
.sp-preview-frame>[data-canvas].w-fit{width:100%}
.sp-preview-frame>[data-canvas].w-fit>.w-fit.flex-row{width:100%;flex-wrap:wrap}
.sp-preview-frame>[data-canvas].w-fit>.w-fit.flex-row>*{max-width:100%;min-width:0}
.sp-preview-frame>[data-canvas].w-fit [data-sp-component="EmptyState"].w-full.p-8{padding-inline:0;text-wrap:balance}
`)
		}
		if width > 0 && width <= 20000 {
			height := ""
			if m := previewHeight.FindStringSubmatch(canvasClasses); m != nil {
				height = m[1] + "px"
			} else if strings.Contains(canvasClasses, "h-viewport-height") {
				height = "var(--size-viewport-height)"
			}
			fmt.Fprintf(&b, ".sp-preview-frame{width:calc(%dpx * var(--sp-scale,1));", width)
			if height != "" {
				fmt.Fprintf(&b, "height:calc(%s * var(--sp-scale,1));overflow:clip;", height)
			}
			b.WriteString("}\n.sp-preview-frame>*{transform-origin:top left;transform:scale(var(--sp-scale,1))}\n.sp-preview-body{overflow-x:clip}\n")
			for i := 39; i >= 1; i-- {
				fmt.Fprintf(&b, "@media(max-width:%dpx){.sp-preview-frame{--sp-scale:%.3f}}\n", 24+width*(i+1)/40, float64(i)/40)
			}
		}
	}
	return b.String()
}

const smallpenBaseUtilityCSS = `*,
*::before,*::after{box-sizing:border-box;border:0 solid var(--color-border)}
html,body,p,h1,h2,h3,h4,ul,ol{margin:0;padding:0}
html,body{color:var(--color-text);font:400 var(--text-body,13px)/1.5 -apple-system,BlinkMacSystemFont,"PingFang SC",sans-serif}
.sp-preview-body{padding:12px;display:flex;align-items:flex-start;min-height:100vh;background:var(--color-canvas)}
.sp-preview-frame{flex:none;margin-inline:auto;position:relative}
.sp-preview-frame:has(> .w-full){width:100%}
.sp-component{align-items:safe center;background:var(--color-surface)}
.sp-component .sp-preview-frame{max-width:none}
.hidden{display:none!important}
.flex{display:flex}.inline-flex{display:inline-flex}.grid{display:grid}.grid-cols-2{grid-template-columns:repeat(2,minmax(0,1fr))}
.flex-col{flex-direction:column}.flex-row{flex-direction:row}.flex-wrap{flex-wrap:wrap}
.flex>*,.inline-flex>*{flex-shrink:0}
.flex-1,.flex-row>.w-full,.flex:not(.flex-col)>.w-full{flex:1 1 0%;min-width:0}
.flex-col>.h-full{flex:1 1 0%;min-height:0}
.shrink-0{flex-shrink:0}.grow{flex-grow:1}
.items-start{align-items:flex-start}.items-center{align-items:center}.items-end{align-items:flex-end}.items-stretch{align-items:stretch}
.justify-start{justify-content:flex-start}.justify-center{justify-content:center}.justify-end{justify-content:flex-end}
.justify-between{justify-content:space-between}.justify-around{justify-content:space-around}
.relative{position:relative}.absolute{position:absolute}.overflow-hidden{overflow:hidden}
.whitespace-pre{white-space:pre}.whitespace-pre-wrap{white-space:pre-wrap}
.font-family{font-family:var(--font-family),system-ui,sans-serif}.font-regular{font-weight:400}.font-strong{font-weight:600}
.flip-x{transform:scaleX(-1)}.flip-y{transform:scaleY(-1)}
[data-name="Glyph"] svg{display:block;margin:auto}
.border{border-width:1px}.bg-transparent{background:transparent}
p.w-fit{white-space:nowrap}p{overflow-wrap:anywhere}
`
