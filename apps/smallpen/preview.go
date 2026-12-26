package smallpen

import (
	"errors"
	"html"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// MaxPreviewHTMLBytes bounds the generated self-contained offline preview HTML.
const MaxPreviewHTMLBytes = 512 << 10

var (
	reFontFace      = regexp.MustCompile(`(?is)@font-face\s*\{[^}]*\}`)
	reCSSImport     = regexp.MustCompile(`(?is)@import\s+[^;]+;`)
	reCSSURL        = regexp.MustCompile(`(?is)url\s*\([^)]*\)`)
	reCloseStyleTag = regexp.MustCompile(`(?is)</\s*style\b[^>]*>`)
	reOpenScriptTag = regexp.MustCompile(`(?is)<\s*script\b.*$`)
	reBodyExtract   = regexp.MustCompile(`(?is)<body\b([^>]*)>(.*)</body>`)
	reScriptBlock   = regexp.MustCompile(`(?is)<script\b[^>]*>.*?</script>|<script\b[^>]*/?>`)
	reIframeBlock   = regexp.MustCompile(`(?is)<(iframe|object|embed|applet|foreignobject|noscript|template)\b[^>]*>.*?</(iframe|object|embed|applet|foreignobject|noscript|template)>|<(iframe|object|embed|applet|foreignobject|noscript|template|link|meta|base)\b[^>]*/?>`)
	reStyleBlock    = regexp.MustCompile(`(?is)<style\b[^>]*>(.*?)</style>`)
	reHTMLComment   = regexp.MustCompile(`(?s)<!--.*?-->`)
	reSpUseOpen     = regexp.MustCompile(`(?is)<sp-use\b([^>]*)>`)
	reSpUseClose    = regexp.MustCompile(`(?is)</sp-use\s*>`)
	reAnyTag        = regexp.MustCompile(`(?is)</?[a-zA-Z0-9_-]+\b[^>]*>`)
	reEventAttr     = regexp.MustCompile(`(?is)\s+on[a-zA-Z0-9_-]*\s*=\s*(?:"[^"]*"|'[^']*'|[^\s>]+)`)
	reURLAttr       = regexp.MustCompile(`(?is)(\s+(?:href|src|action|formaction|xlink:href|poster)\s*=\s*)("([^"]*)"|'([^']*)'|([^\s>]+))`)
	reStyleAttr     = regexp.MustCompile(`(?is)(\s+style\s*=\s*)("([^"]*)"|'([^']*)')`)
	reExternalProto = regexp.MustCompile(`(?is)^\s*(?:javascript:|vbscript:|data\s*:\s*text/html|https?://|//)`)
)

// RenderPagePreviewHTML renders a single *.smallpen page into a self-contained
// offline HTML5 document suitable for Alva's `alva-html://preview` CSP.
// It inlines tokens.css, maps common SmallPen layout classes, transforms
// <sp-use> tags cleanly, and strips scripts, event handlers, and external URLs.
func RenderPagePreviewHTML(root, pkgRel, pageRel string, dark bool) (string, error) {
	_, pkgDir, _, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return "", err
	}
	cleanRel, err := safeRelPath(pageRel)
	if err != nil {
		return "", err
	}
	pkgRoot, err := os.OpenRoot(pkgDir)
	if err != nil {
		return "", err
	}
	defer pkgRoot.Close()
	relSlash := filepath.ToSlash(cleanRel)
	raw, err := readBoundedFromRoot(pkgRoot, relSlash, maxParseFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", ErrItemNotFound
		}
		return "", err
	}
	tokensRaw, err := readBoundedFromRoot(pkgRoot, "tokens.css", maxParseFileBytes)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	safeTokensCSS := sanitizeCSS(string(tokensRaw))

	src := string(raw)
	title := pageRel
	if m := reTitleTag.FindStringSubmatch(src); len(m) > 1 {
		if t := strings.TrimSpace(htmlUnescapeBasic(m[1])); t != "" {
			title = t
		}
	}

	var inlineStyles []string
	for _, m := range reStyleBlock.FindAllStringSubmatch(src, -1) {
		if s := sanitizeCSS(m[1]); s != "" {
			inlineStyles = append(inlineStyles, s)
		}
	}

	bodyAttrs := ""
	bodyInner := src
	if m := reBodyExtract.FindStringSubmatch(src); len(m) == 3 {
		bodyAttrs = sanitizeTagAttrs(m[1])
		bodyInner = m[2]
	}

	sanitizedBody := sanitizePageHTML(bodyInner)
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
	b.WriteString(html.EscapeString(title))
	b.WriteString("</title>\n<style>\n")
	b.WriteString(smallpenFallbackTokensCSS)
	if safeTokensCSS != "" {
		b.WriteString("\n")
		b.WriteString(safeTokensCSS)
	}
	b.WriteString("\n")
	b.WriteString(smallpenBaseUtilityCSS)
	for _, st := range inlineStyles {
		b.WriteString("\n")
		b.WriteString(st)
	}
	b.WriteString("\n</style>\n</head>\n<body class=\"sp-preview-body\">\n")
	b.WriteString("<div class=\"sp-preview-frame\"")
	if strings.TrimSpace(bodyAttrs) != "" {
		b.WriteString(" ")
		b.WriteString(strings.TrimSpace(bodyAttrs))
	}
	b.WriteString(">\n")
	b.WriteString(sanitizedBody)
	b.WriteString("\n</div>\n</body>\n</html>\n")

	out := b.String()
	if len(out) > MaxPreviewHTMLBytes {
		return out[:MaxPreviewHTMLBytes], nil
	}
	return out, nil
}

func readBoundedFromRoot(r *os.Root, rel string, maxBytes int64) ([]byte, error) {
	info, err := r.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, ErrInvalidPath
	}
	f, err := r.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, maxBytes))
}

func sanitizeCSS(css string) string {
	if strings.TrimSpace(css) == "" {
		return ""
	}
	s := reFontFace.ReplaceAllString(css, "")
	s = reCSSImport.ReplaceAllString(s, "")
	s = reCSSURL.ReplaceAllString(s, "none")
	s = reCloseStyleTag.ReplaceAllString(s, "")
	s = reScriptBlock.ReplaceAllString(s, "")
	s = reOpenScriptTag.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "<", "")
	return strings.TrimSpace(s)
}

func sanitizePageHTML(body string) string {
	s := reHTMLComment.ReplaceAllString(body, "")
	s = reScriptBlock.ReplaceAllString(s, "")
	s = reOpenScriptTag.ReplaceAllString(s, "")
	s = reIframeBlock.ReplaceAllString(s, "")
	s = reStyleBlock.ReplaceAllString(s, "")
	// Expand <sp-use component="X" ...> into clean <div data-sp-use="1" data-sp-component="X" ...>.
	s = reSpUseOpen.ReplaceAllStringFunc(s, func(tag string) string {
		m := reSpUseOpen.FindStringSubmatch(tag)
		attrs := ""
		if len(m) > 1 {
			attrs = sanitizeTagAttrs(m[1])
		}
		parsed := parseAttrs(attrs)
		comp := html.EscapeString(strings.TrimSpace(parsed["component"]))
		extra := `data-sp-use="1"`
		if comp != "" {
			extra += ` data-sp-component="` + comp + `"`
		}
		if strings.HasSuffix(strings.TrimSpace(tag), "/>") {
			if comp != "" {
				return `<div ` + extra + attrs + `><span class="sp-use-label">` + comp + `</span></div>`
			}
			return `<div ` + extra + attrs + `></div>`
		}
		return `<div ` + extra + attrs + `>`
	})
	s = reSpUseClose.ReplaceAllString(s, "</div>")
	// Sanitize attributes on all remaining tags.
	s = reAnyTag.ReplaceAllStringFunc(s, func(tag string) string {
		if strings.HasPrefix(tag, "</") {
			return tag
		}
		idx := strings.IndexAny(tag, " \t\r\n/>")
		if idx < 0 {
			return tag
		}
		name := tag[:idx]
		rest := tag[idx:]
		selfClose := false
		if strings.HasSuffix(rest, "/>") {
			selfClose = true
			rest = rest[:len(rest)-2]
		} else if strings.HasSuffix(rest, ">") {
			rest = rest[:len(rest)-1]
		}
		cleaned := sanitizeTagAttrs(rest)
		if selfClose {
			return name + cleaned + "/>"
		}
		return name + cleaned + ">"
	})
	return s
}

func sanitizeTagAttrs(attrs string) string {
	s := reEventAttr.ReplaceAllString(attrs, "")
	s = reURLAttr.ReplaceAllStringFunc(s, func(m string) string {
		parts := reURLAttr.FindStringSubmatch(m)
		if len(parts) < 6 {
			return ""
		}
		val := parts[3]
		if val == "" {
			val = parts[4]
		}
		if val == "" {
			val = parts[5]
		}
		if reExternalProto.MatchString(val) || strings.Contains(strings.ToLower(val), "javascript:") {
			return parts[1] + `"#"`
		}
		return m
	})
	s = reStyleAttr.ReplaceAllStringFunc(s, func(m string) string {
		parts := reStyleAttr.FindStringSubmatch(m)
		if len(parts) < 5 {
			return ""
		}
		val := parts[3]
		if val == "" {
			val = parts[4]
		}
		val = reCSSURL.ReplaceAllString(val, "none")
		return parts[1] + `"` + strings.ReplaceAll(val, `"`, "'") + `"`
	})
	return s
}

const smallpenFallbackTokensCSS = `:root {
  --color-canvas: #ECEFF5;
  --color-surface: #FFFFFF;
  --color-subtle: #F5F6F8;
  --color-hover: #E9EBF0;
  --color-sidebar: #F5F6FA;
  --color-text: #272A34;
  --color-secondary: #525D7D;
  --color-border: #E2E5EB;
  --color-accent: #4D5CCE;
  --color-accent-soft: #E2E8FF;
  --color-success: #32704F;
  --color-success-bg: #EDF4EE;
  --color-warning: #856029;
  --color-warning-bg: #F8F1E5;
  --color-danger: #AC4050;
  --color-danger-bg: #F8ECEE;
  --spacing-1: 4px;
  --spacing-2: 8px;
  --spacing-3: 12px;
  --spacing-4: 16px;
  --radius-small: 6px;
  --radius-ctrl: 8px;
  --radius-card: 12px;
  --text-caption: 11px;
  --text-body: 13px;
  --text-subtitle: 14px;
  --text-heading: 20px;
}
:root[data-appearance="dark"] {
  --color-canvas: #14161B;
  --color-surface: #1C1F26;
  --color-subtle: #242832;
  --color-hover: #2C313D;
  --color-sidebar: #181B21;
  --color-text: #E8EAF0;
  --color-secondary: #9AA3B5;
  --color-border: #2D323E;
  --color-accent: #7C8CFF;
  --color-accent-soft: #262E4D;
}`

const smallpenBaseUtilityCSS = `*, *::before, *::after { box-sizing: border-box; }
html, body {
  margin: 0;
  padding: 0;
  background: var(--color-canvas);
  color: var(--color-text);
  font-family: -apple-system, BlinkMacSystemFont, "PingFang SC", "Helvetica Neue", sans-serif;
  font-size: var(--text-body, 13px);
  line-height: 1.5;
}
.sp-preview-body { padding: 16px; display: flex; justify-content: center; align-items: flex-start; min-height: 100vh; }
.sp-preview-frame { max-width: 100%; }
p, h1, h2, h3, h4, ul, ol { margin: 0; }
.hidden { display: none !important; }
.flex { display: flex; }
.inline-flex { display: inline-flex; }
.grid { display: grid; }
.flex-col { flex-direction: column; }
.flex-row { flex-direction: row; }
.flex-wrap { flex-wrap: wrap; }
.flex-1 { flex: 1 1 0%; min-width: 0; min-height: 0; }
.shrink-0 { flex-shrink: 0; }
.grow { flex-grow: 1; }
.items-start { align-items: flex-start; }
.items-center { align-items: center; }
.items-end { align-items: flex-end; }
.items-stretch { align-items: stretch; }
.justify-start { justify-content: flex-start; }
.justify-center { justify-content: center; }
.justify-end { justify-content: flex-end; }
.justify-between { justify-content: space-between; }
.w-full { width: 100%; }
.h-full { height: 100%; }
.h-fit { height: fit-content; }
.w-fit { width: fit-content; }
.min-w-0 { min-width: 0; }
.min-h-0 { min-height: 0; }
.gap-1 { gap: var(--spacing-1, 4px); }
.gap-2 { gap: var(--spacing-2, 8px); }
.gap-3 { gap: var(--spacing-3, 12px); }
.gap-4 { gap: var(--spacing-4, 16px); }
.p-1 { padding: var(--spacing-1, 4px); }
.p-2 { padding: var(--spacing-2, 8px); }
.p-3 { padding: var(--spacing-3, 12px); }
.p-4 { padding: var(--spacing-4, 16px); }
.px-2 { padding-left: 8px; padding-right: 8px; }
.px-3 { padding-left: 12px; padding-right: 12px; }
.px-4 { padding-left: 16px; padding-right: 16px; }
.py-1 { padding-top: 4px; padding-bottom: 4px; }
.py-2 { padding-top: 8px; padding-bottom: 8px; }
.py-3 { padding-top: 12px; padding-bottom: 12px; }
.bg-transparent { background: transparent; }
.bg-canvas { background: var(--color-canvas); }
.bg-surface { background: var(--color-surface); }
.bg-subtle { background: var(--color-subtle); }
.bg-sidebar { background: var(--color-sidebar); }
.bg-hover { background: var(--color-hover); }
.bg-accent { background: var(--color-accent); }
.bg-accent-soft { background: var(--color-accent-soft); }
.bg-success-bg { background: var(--color-success-bg); }
.bg-warning-bg { background: var(--color-warning-bg); }
.bg-danger-bg { background: var(--color-danger-bg); }
.bg-border { background: var(--color-border); height: 1px; }
.text-text { color: var(--color-text); }
.text-secondary { color: var(--color-secondary); }
.text-accent { color: var(--color-accent); }
.text-success { color: var(--color-success); }
.text-warning { color: var(--color-warning); }
.text-danger { color: var(--color-danger); }
.text-caption { font-size: var(--text-caption, 11px); }
.text-body { font-size: var(--text-body, 13px); }
.text-subtitle { font-size: var(--text-subtitle, 14px); }
.text-heading { font-size: var(--text-heading, 20px); }
.font-strong { font-weight: 600; }
.border { border: 1px solid var(--color-border); }
.border-border { border-color: var(--color-border); }
.border-accent { border-color: var(--color-accent); }
.rounded-small { border-radius: var(--radius-small, 6px); }
.rounded-ctrl { border-radius: var(--radius-ctrl, 8px); }
.rounded-card { border-radius: var(--radius-card, 12px); }
.shadow-popup { box-shadow: 0 8px 24px rgba(15, 23, 42, 0.12); }
[data-sp-use="1"] { display: flex; flex-direction: column; gap: 2px; padding: 6px 8px; border-radius: 6px; }
[data-sp-use="1"]:hover { background: var(--color-hover); }
.sp-use-label { font-size: 11px; color: var(--color-secondary); background: var(--color-subtle); border: 1px solid var(--color-border); border-radius: 4px; padding: 2px 6px; display: inline-block; width: fit-content; }
[data-name="Divider"] { width: 100%; height: 1px; background: var(--color-border); margin: 4px 0; }
[data-name="Shortcut"] { font-size: 11px; color: var(--color-secondary); font-family: ui-monospace, SFMono-Regular, Menlo, monospace; }
[data-name="Description"] { font-size: 11px; color: var(--color-secondary); }`
