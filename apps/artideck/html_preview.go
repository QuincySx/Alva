package artideck

import (
	"fmt"
	"html"
	"regexp"
	"strings"
)

// MaxPreviewHTMLBytes bounds the generated self-contained Artideck HTML preview.
const MaxPreviewHTMLBytes = 256 << 10

var reSafeHexColor = regexp.MustCompile(`^#(?:[0-9a-fA-F]{3}|[0-9a-fA-F]{6}|[0-9a-fA-F]{8})$`)

func safeAccent(raw, fallback string) string {
	trimmed := strings.TrimSpace(raw)
	if reSafeHexColor.MatchString(trimmed) {
		return trimmed
	}
	return fallback
}

// RenderArtifactPreviewHTML renders an Artifact into a crisp, self-contained,
// offline-safe HTML5 document (`alva-html://preview` CSP compatible) with all
// untrusted strings strictly escaped via html.EscapeString.
func RenderArtifactPreviewHTML(a Artifact, dark bool) (string, error) {
	if err := a.Validate(); err != nil {
		return "", err
	}
	appearance := "light"
	if dark {
		appearance = "dark"
	}
	var b strings.Builder
	b.WriteString("<!doctype html>\n<html lang=\"zh-CN\" data-appearance=\"")
	b.WriteString(appearance)
	b.WriteString("\">\n<head>\n<meta charset=\"utf-8\">\n")
	b.WriteString("<meta name=\"viewport\" content=\"width=device-width,initial-scale=1\">\n")
	b.WriteString("<title>")
	b.WriteString(html.EscapeString(a.Title))
	b.WriteString("</title>\n<style>\n")
	b.WriteString(artideckPreviewCSS)
	b.WriteString("\n</style>\n</head>\n<body>\n<main class=\"deck\">\n")

	// Header.
	b.WriteString("<header class=\"deck-head\">")
	b.WriteString("<div class=\"head-row\">")
	b.WriteString("<span class=\"badge\">")
	b.WriteString(html.EscapeString(KindLabel(a.Kind)))
	b.WriteString("</span>")
	b.WriteString("<h1>")
	b.WriteString(html.EscapeString(a.Title))
	b.WriteString("</h1>")
	if a.Revision > 0 {
		fmt.Fprintf(&b, "<span class=\"rev\">v%d</span>", a.Revision)
	}
	b.WriteString("</div>")
	if s := strings.TrimSpace(a.Summary); s != "" {
		b.WriteString("<p class=\"summary\">")
		b.WriteString(html.EscapeString(s))
		b.WriteString("</p>")
	}
	b.WriteString("</header>\n")

	switch a.Kind {
	case KindArtboard:
		renderArtboardHTML(&b, a)
	case KindDecision:
		renderDecisionHTML(&b, a)
	case KindWhiteboard:
		renderWhiteboardHTML(&b, a)
	case KindReport:
		renderReportHTML(&b, a)
	}

	b.WriteString("</main>\n</body>\n</html>\n")
	out := b.String()
	if len(out) > MaxPreviewHTMLBytes {
		return out[:MaxPreviewHTMLBytes], nil
	}
	return out, nil
}

func renderArtboardHTML(b *strings.Builder, a Artifact) {
	for _, g := range a.Groups {
		b.WriteString("<section class=\"card-section\">")
		b.WriteString("<h2>")
		b.WriteString(html.EscapeString(g.Title))
		b.WriteString("</h2>")
		if p := strings.TrimSpace(g.Prompt); p != "" {
			b.WriteString("<p class=\"muted\">")
			b.WriteString(html.EscapeString(p))
			b.WriteString("</p>")
		}
		b.WriteString("<div class=\"opt-grid\">")
		for _, o := range g.Options {
			accent := safeAccent(o.Accent, "#4D5CCE")
			b.WriteString("<article class=\"opt-card\">")
			b.WriteString("<div class=\"accent-bar\" style=\"background:")
			b.WriteString(accent)
			b.WriteString("\"></div>")
			b.WriteString("<div class=\"opt-head\"><strong>")
			b.WriteString(html.EscapeString(o.Label))
			b.WriteString("</strong>")
			if o.Recommended {
				b.WriteString("<span class=\"pill pill-accent\">推荐</span>")
			}
			b.WriteString("</div>")
			if o.Subtitle != "" {
				b.WriteString("<p class=\"muted\">")
				b.WriteString(html.EscapeString(o.Subtitle))
				b.WriteString("</p>")
			}
			for _, line := range o.Preview {
				b.WriteString("<div class=\"preview-line\">")
				b.WriteString(html.EscapeString(line))
				b.WriteString("</div>")
			}
			if len(o.Tags) > 0 {
				b.WriteString("<div class=\"tags\">")
				for _, tag := range o.Tags {
					b.WriteString("<span class=\"pill\">")
					b.WriteString(html.EscapeString(tag))
					b.WriteString("</span>")
				}
				b.WriteString("</div>")
			}
			b.WriteString("</article>")
		}
		b.WriteString("</div></section>\n")
	}
}

func renderDecisionHTML(b *strings.Builder, a Artifact) {
	for _, s := range a.Sections {
		b.WriteString("<section class=\"card-section\">")
		b.WriteString("<h2>")
		b.WriteString(html.EscapeString(s.Title))
		b.WriteString("</h2>")
		if s.Body != "" {
			b.WriteString("<p>")
			b.WriteString(html.EscapeString(s.Body))
			b.WriteString("</p>")
		}
		if len(s.Bullets) > 0 {
			b.WriteString("<ul class=\"bullets\">")
			for _, item := range s.Bullets {
				b.WriteString("<li>")
				b.WriteString(html.EscapeString(item))
				b.WriteString("</li>")
			}
			b.WriteString("</ul>")
		}
		b.WriteString("</section>\n")
	}
	for _, q := range a.Questions {
		b.WriteString("<section class=\"card-section\">")
		b.WriteString("<div class=\"q-head\"><span class=\"badge\">")
		b.WriteString(html.EscapeString(q.ID))
		b.WriteString("</span><h2>")
		b.WriteString(html.EscapeString(q.Prompt))
		b.WriteString("</h2></div>")
		b.WriteString("<div class=\"q-opts\">")
		for _, o := range q.Options {
			b.WriteString("<div class=\"q-opt\"><div class=\"opt-head\"><strong>")
			b.WriteString(html.EscapeString(o.Label))
			b.WriteString("</strong>")
			if o.ID == q.Recommended {
				b.WriteString("<span class=\"pill pill-accent\">推荐</span>")
			}
			b.WriteString("</div>")
			if o.Description != "" {
				b.WriteString("<p class=\"muted\">")
				b.WriteString(html.EscapeString(o.Description))
				b.WriteString("</p>")
			}
			b.WriteString("</div>")
		}
		b.WriteString("</div></section>\n")
	}
}

func renderWhiteboardHTML(b *strings.Builder, a Artifact) {
	n := len(a.Nodes)
	if n == 0 {
		return
	}
	const (
		cols   = 2
		nodeW  = 210
		nodeH  = 78
		gapX   = 56
		gapY   = 52
		pad    = 20
	)
	rows := (n + cols - 1) / cols
	svgW := pad*2 + cols*nodeW + (cols-1)*gapX
	if n == 1 {
		svgW = pad*2 + nodeW
	}
	svgH := pad*2 + rows*nodeH + (rows-1)*gapY

	type pos struct{ x, y int }
	coords := make(map[string]pos, n)
	for i, node := range a.Nodes {
		col := i % cols
		row := i / cols
		coords[node.ID] = pos{
			x: pad + col*(nodeW+gapX),
			y: pad + row*(nodeH+gapY),
		}
	}

	b.WriteString("<section class=\"card-section\">")
	fmt.Fprintf(b, "<svg class=\"board-svg\" viewBox=\"0 0 %d %d\" width=\"100%%\" role=\"img\" aria-label=\"%s\">\n", svgW, svgH, html.EscapeString(a.Title))
	b.WriteString("<defs><marker id=\"arrow\" viewBox=\"0 0 10 10\" refX=\"9\" refY=\"5\" markerWidth=\"6\" markerHeight=\"6\" orient=\"auto-start-reverse\"><path d=\"M 0 1 L 10 5 L 0 9 z\" fill=\"currentColor\"/></marker></defs>\n")

	for _, e := range a.Edges {
		from, ok1 := coords[e.From]
		to, ok2 := coords[e.To]
		if !ok1 || !ok2 {
			continue
		}
		x1 := from.x + nodeW/2
		y1 := from.y + nodeH/2
		x2 := to.x + nodeW/2
		y2 := to.y + nodeH/2
		if from.x < to.x {
			x1 = from.x + nodeW
			x2 = to.x - 2
		} else if from.x > to.x {
			x1 = from.x
			x2 = to.x + nodeW + 2
		}
		if from.y < to.y {
			y1 = from.y + nodeH
			y2 = to.y - 2
		} else if from.y > to.y {
			y1 = from.y
			y2 = to.y + nodeH + 2
		}
		fmt.Fprintf(b, "<line class=\"edge\" x1=\"%d\" y1=\"%d\" x2=\"%d\" y2=\"%d\" marker-end=\"url(#arrow)\"/>\n", x1, y1, x2, y2)
		if label := strings.TrimSpace(e.Label); label != "" {
			mx := (x1 + x2) / 2
			my := (y1 + y2)/2 - 4
			fmt.Fprintf(b, "<text class=\"edge-label\" x=\"%d\" y=\"%d\" text-anchor=\"middle\">%s</text>\n", mx, my, html.EscapeString(label))
		}
	}

	for _, node := range a.Nodes {
		p := coords[node.ID]
		toneClass := "tone-neutral"
		switch node.Tone {
		case "accent", "success", "warning", "danger":
			toneClass = "tone-" + node.Tone
		}
		fmt.Fprintf(b, "<g class=\"node %s\" transform=\"translate(%d,%d)\">\n", toneClass, p.x, p.y)
		fmt.Fprintf(b, "<rect width=\"%d\" height=\"%d\" rx=\"10\"/>\n", nodeW, nodeH)
		if node.Group != "" {
			fmt.Fprintf(b, "<text class=\"node-group\" x=\"12\" y=\"20\">%s</text>\n", html.EscapeString(node.Group))
		}
		fmt.Fprintf(b, "<text class=\"node-label\" x=\"12\" y=\"42\">%s</text>\n", html.EscapeString(node.Label))
		if node.Note != "" {
			fmt.Fprintf(b, "<text class=\"node-note\" x=\"12\" y=\"62\">%s</text>\n", html.EscapeString(truncateRunes(node.Note, 26)))
		}
		b.WriteString("</g>\n")
	}
	b.WriteString("</svg>\n</section>\n")
}

func renderReportHTML(b *strings.Builder, a Artifact) {
	if len(a.Metrics) > 0 {
		b.WriteString("<section class=\"metric-grid\">")
		for _, m := range a.Metrics {
			toneClass := ""
			switch m.Tone {
			case "success", "warning", "danger":
				toneClass = " tone-" + m.Tone
			}
			b.WriteString("<div class=\"metric-card")
			b.WriteString(toneClass)
			b.WriteString("\"><span class=\"muted\">")
			b.WriteString(html.EscapeString(m.Label))
			b.WriteString("</span><strong class=\"metric-val\">")
			b.WriteString(html.EscapeString(m.Value))
			b.WriteString("</strong></div>")
		}
		b.WriteString("</section>\n")
	}
	if len(a.Checks) > 0 {
		b.WriteString("<section class=\"card-section\"><h2>检查项</h2><div class=\"checks\">")
		for _, ch := range a.Checks {
			pillLabel := "通过"
			pillClass := "pill-success"
			switch ch.Status {
			case "warn":
				pillLabel = "警告"
				pillClass = "pill-warning"
			case "fail":
				pillLabel = "失败"
				pillClass = "pill-danger"
			}
			b.WriteString("<div class=\"check-row\"><div class=\"opt-head\"><strong>")
			b.WriteString(html.EscapeString(ch.Name))
			b.WriteString("</strong><span class=\"pill ")
			b.WriteString(pillClass)
			b.WriteString("\">")
			b.WriteString(pillLabel)
			b.WriteString("</span></div>")
			if ch.Detail != "" {
				b.WriteString("<p class=\"muted\">")
				b.WriteString(html.EscapeString(ch.Detail))
				b.WriteString("</p>")
			}
			if ch.Evidence != "" {
				b.WriteString("<code class=\"evidence\">")
				b.WriteString(html.EscapeString(ch.Evidence))
				b.WriteString("</code>")
			}
			b.WriteString("</div>")
		}
		b.WriteString("</div></section>\n")
	}
}

const artideckPreviewCSS = `:root {
  --bg: #ECEFF5;
  --surface: #FFFFFF;
  --subtle: #F5F6F8;
  --border: #E2E5EB;
  --text: #272A34;
  --muted: #525D7D;
  --accent: #4D5CCE;
  --accent-bg: #E2E8FF;
  --success: #32704F;
  --success-bg: #EDF4EE;
  --warning: #856029;
  --warning-bg: #F8F1E5;
  --danger: #AC4050;
  --danger-bg: #F8ECEE;
}
:root[data-appearance="dark"] {
  --bg: #14161B;
  --surface: #1C1F26;
  --subtle: #242832;
  --border: #2D323E;
  --text: #E8EAF0;
  --muted: #9AA3B5;
  --accent: #7C8CFF;
  --accent-bg: #262E4D;
  --success: #63C08C;
  --success-bg: #1D3026;
  --warning: #E0B262;
  --warning-bg: #332A1B;
  --danger: #E67E8D;
  --danger-bg: #362025;
}
*, *::before, *::after { box-sizing: border-box; }
body {
  margin: 0;
  padding: 16px;
  background: var(--bg);
  color: var(--text);
  font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", sans-serif;
  font-size: 13px;
  line-height: 1.5;
}
.deck { display: flex; flex-direction: column; gap: 12px; max-width: 680px; margin: 0 auto; }
.deck-head { background: var(--surface); border: 1px solid var(--border); border-radius: 10px; padding: 12px 14px; }
.head-row { display: flex; align-items: center; gap: 8px; }
h1 { margin: 0; font-size: 15px; font-weight: 600; flex: 1; }
h2 { margin: 0 0 6px; font-size: 13px; font-weight: 600; }
p { margin: 0; }
.summary, .muted { color: var(--muted); font-size: 12px; }
.summary { margin-top: 4px; }
.badge, .pill { font-size: 11px; padding: 2px 7px; border-radius: 5px; background: var(--subtle); color: var(--muted); white-space: nowrap; }
.rev { font-size: 11px; color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.pill-accent { background: var(--accent-bg); color: var(--accent); }
.pill-success { background: var(--success-bg); color: var(--success); }
.pill-warning { background: var(--warning-bg); color: var(--warning); }
.pill-danger { background: var(--danger-bg); color: var(--danger); }
.card-section { background: var(--surface); border: 1px solid var(--border); border-radius: 10px; padding: 12px 14px; display: flex; flex-direction: column; gap: 8px; }
.opt-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(175px, 1fr)); gap: 8px; }
.opt-card { border: 1px solid var(--border); border-radius: 8px; padding: 10px; background: var(--subtle); display: flex; flex-direction: column; gap: 6px; }
.accent-bar { height: 3px; width: 28px; border-radius: 2px; }
.opt-head { display: flex; align-items: center; justify-content: space-between; gap: 6px; }
.preview-line { font-size: 11px; color: var(--muted); background: var(--surface); border: 1px solid var(--border); border-radius: 5px; padding: 3px 6px; font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.tags { display: flex; flex-wrap: wrap; gap: 4px; }
.bullets { margin: 0; padding-left: 18px; display: flex; flex-direction: column; gap: 4px; }
.q-head { display: flex; align-items: center; gap: 8px; }
.q-head h2 { margin: 0; }
.q-opts, .checks { display: flex; flex-direction: column; gap: 6px; }
.q-opt, .check-row { border: 1px solid var(--border); border-radius: 8px; padding: 8px 10px; background: var(--subtle); display: flex; flex-direction: column; gap: 3px; }
.evidence { font-size: 11px; color: var(--muted); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
.metric-grid { display: grid; grid-template-columns: repeat(auto-fit, minmax(120px, 1fr)); gap: 8px; }
.metric-card { background: var(--surface); border: 1px solid var(--border); border-radius: 10px; padding: 10px 12px; display: flex; flex-direction: column; gap: 2px; }
.metric-val { font-size: 20px; font-weight: 600; }
.metric-card.tone-success .metric-val { color: var(--success); }
.metric-card.tone-warning .metric-val { color: var(--warning); }
.metric-card.tone-danger .metric-val { color: var(--danger); }
.board-svg { display: block; color: var(--muted); }
.board-svg .edge { stroke: var(--muted); stroke-width: 1.5; }
.board-svg .edge-label { fill: var(--muted); font-size: 10px; }
.board-svg .node rect { fill: var(--subtle); stroke: var(--border); stroke-width: 1.2; }
.board-svg .node.tone-accent rect { stroke: var(--accent); fill: var(--accent-bg); }
.board-svg .node.tone-success rect { stroke: var(--success); fill: var(--success-bg); }
.board-svg .node.tone-warning rect { stroke: var(--warning); fill: var(--warning-bg); }
.board-svg .node.tone-danger rect { stroke: var(--danger); fill: var(--danger-bg); }
.board-svg .node-group { fill: var(--muted); font-size: 10px; }
.board-svg .node-label { fill: var(--text); font-size: 12px; font-weight: 600; }
.board-svg .node-note { fill: var(--muted); font-size: 10px; }`
