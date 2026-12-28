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
	return RenderPreview(root, pkgRel, pageRel, PreviewOptions{Dark: dark})
}

// PreviewOptions are local to a preview. They do not modify the design package.
type PreviewOptions struct {
	Dark, ActualSize bool
	Component        bool
	Props            map[string]string
}

// RenderPreview builds an offline page or an instance of a component.
func RenderPreview(root, pkgRel, pageRel string, options PreviewOptions) (string, error) {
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
	base := "pages/"
	if options.Component {
		base = "components/"
	}
	if !strings.HasPrefix(relSlash, base) || !strings.HasSuffix(relSlash, ".html") {
		return "", ErrInvalidPath
	}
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

	src, err := expandPreviewMarkup(pkgRoot, string(raw), options.Component, options.Props)
	if err != nil {
		return "", err
	}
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
	if options.Dark {
		appearance = "dark"
	}

	canvasClasses := parseAttrs(bodyAttrs)["class"]
	bodyClass := "sp-preview-body"
	if options.Component {
		bodyClass += " sp-component"
		if m := previewClasses.FindStringSubmatch(sanitizedBody); m != nil {
			canvasClasses = m[1]
		}
	} else {
		sanitizedBody = "<div " + strings.TrimSpace(bodyAttrs) + ">" + sanitizedBody + "</div>"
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
	b.WriteString(previewLayoutCSS(sanitizedBody, canvasClasses, safeTokensCSS, options.ActualSize))
	for _, st := range inlineStyles {
		b.WriteString("\n")
		b.WriteString(st)
	}
	b.WriteString("\n</style>\n</head>\n<body class=\"" + bodyClass + "\">\n<div class=\"sp-preview-frame\">\n")
	b.WriteString(sanitizedBody)
	b.WriteString("\n</div>\n</body>\n</html>\n")

	out := b.String()
	if len(out) > MaxPreviewHTMLBytes {
		return "", errors.New("设计预览超出大小限制")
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
	if info.Size() > maxBytes {
		return nil, errors.New("设计文件超出大小限制")
	}
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if int64(len(data)) > maxBytes {
		return nil, errors.New("设计文件超出大小限制")
	}
	return data, err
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
  --color-on-accent:#fff;
  --size-viewport-width:1440px;
  --size-viewport-height:960px;
  --size-control-height:32px;
  --opacity-disabled:.6;
  --radius-pane:14px;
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
