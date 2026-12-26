package smallpen

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
)

const (
	maxDiscoveryDepth = 4
	maxPackages       = 64
	maxComponentFiles = 512
	maxPageFiles      = 1024
	maxParseFileBytes = 2 << 20 // 2 MiB
	maxReadSourceSize = 16 << 10
	maxNodesPerItem   = 120
)

var (
	ErrPackageNotFound = errors.New("smallpen package not found")
	ErrInvalidPath     = errors.New("path escapes package or workspace root")
	ErrItemNotFound    = errors.New("smallpen item not found")
)

var skippedDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	"build":        true,
	"dist":         true,
	"vendor":       true,
	".alva-deck":   true,
	".ailoom":      true,
}

// Discover walks root (bounded to depth 4) and returns summaries for every
// *.smallpen directory found, sorted deterministically by RelPath.
func Discover(root string) ([]PackageSummary, error) {
	absRoot, err := cleanRoot(root)
	if err != nil {
		return nil, err
	}
	var pkgDirs []string
	if isSmallPenDir(absRoot) {
		pkgDirs = append(pkgDirs, absRoot)
	} else {
		if err := walkPackages(absRoot, absRoot, 0, &pkgDirs); err != nil {
			return nil, err
		}
	}
	sort.Strings(pkgDirs)
	out := make([]PackageSummary, 0, len(pkgDirs))
	for _, dir := range pkgDirs {
		summary, err := summarizePackage(absRoot, dir)
		if err != nil {
			continue
		}
		out = append(out, summary)
	}
	return out, nil
}

func walkPackages(root, dir string, depth int, out *[]string) error {
	if depth > maxDiscoveryDepth || len(*out) >= maxPackages {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) || errors.Is(err, os.ErrPermission) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if len(*out) >= maxPackages {
			return nil
		}
		if !entry.IsDir() {
			continue
		}
		name := entry.Name()
		if skippedDirs[name] {
			continue
		}
		full := filepath.Join(dir, name)
		if strings.HasSuffix(strings.ToLower(name), ".smallpen") {
			if isSmallPenDir(full) {
				*out = append(*out, full)
			}
			continue
		}
		if strings.HasPrefix(name, ".") {
			continue
		}
		if depth < maxDiscoveryDepth {
			if err := walkPackages(root, full, depth+1, out); err != nil {
				return err
			}
		}
	}
	return nil
}

func isSmallPenDir(dir string) bool {
	if !strings.HasSuffix(strings.ToLower(filepath.Base(dir)), ".smallpen") {
		return false
	}
	info, err := os.Stat(dir)
	if err != nil || !info.IsDir() {
		return false
	}
	for _, probe := range []string{"index.html", "tokens.css", "components", "pages"} {
		if _, err := os.Stat(filepath.Join(dir, probe)); err == nil {
			return true
		}
	}
	return false
}

// Inspect parses one *.smallpen package completely. When pkgRel is empty, it
// selects the first discovered package under root.
func Inspect(root, pkgRel string) (PackageDetail, error) {
	absRoot, pkgDir, rel, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return PackageDetail{}, err
	}
	_ = absRoot
	meta := parseIndexHTML(filepath.Join(pkgDir, "index.html"))
	tokens := parseTokensCSS(filepath.Join(pkgDir, "tokens.css"))
	components, err := parseComponentsDir(pkgDir)
	if err != nil {
		return PackageDetail{}, err
	}
	pages, err := parsePagesDir(pkgDir)
	if err != nil {
		return PackageDetail{}, err
	}
	reviews, err := readReviewsFile(filepath.Join(pkgDir, reviewsFileName))
	if err != nil {
		return PackageDetail{}, err
	}
	openReviews := 0
	for _, r := range reviews {
		if !r.Resolved {
			openReviews++
		}
	}
	title := meta.title
	name := strings.TrimSuffix(filepath.Base(pkgDir), ".smallpen")
	if title == "" {
		title = name
	}
	summary := PackageSummary{
		ID:              meta.id,
		Name:            name,
		Title:           title,
		RelPath:         rel,
		Appearance:      meta.appearance,
		Viewport:        meta.viewport,
		PageCount:       len(pages),
		ComponentCount:  len(components),
		TokenCount:      len(tokens.Light),
		OpenReviewCount: openReviews,
	}
	return PackageDetail{
		Summary:    summary,
		Tokens:     tokens,
		Components: components,
		Pages:      pages,
		Reviews:    reviews,
	}, nil
}

// ReadItem reads and parses a single page or component by relative path inside pkgRel.
func ReadItem(root, pkgRel, kind, itemRel string) (ItemDetail, error) {
	_, pkgDir, _, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return ItemDetail{}, err
	}
	cleanRel, err := safeRelPath(itemRel)
	if err != nil {
		return ItemDetail{}, err
	}
	fullPath, err := confineJoin(pkgDir, cleanRel)
	if err != nil {
		return ItemDetail{}, err
	}
	raw, truncated, err := readBoundedFile(fullPath, maxParseFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return ItemDetail{}, ErrItemNotFound
		}
		return ItemDetail{}, err
	}
	source := string(raw)
	srcTruncated := truncated
	if len(source) > maxReadSourceSize {
		source = source[:maxReadSourceSize]
		srcTruncated = true
	}
	relSlash := filepath.ToSlash(cleanRel)
	if kind == "" {
		if strings.HasPrefix(relSlash, "components/") {
			kind = "component"
		} else {
			kind = "page"
		}
	}
	switch kind {
	case "component":
		comp := parseComponentHTML(relSlash, string(raw))
		return ItemDetail{
			Kind:      "component",
			Name:      comp.Name,
			RelPath:   relSlash,
			Component: &comp,
			Source:    source,
			Truncated: srcTruncated,
		}, nil
	case "page":
		page := parsePageHTML(relSlash, string(raw))
		return ItemDetail{
			Kind:      "page",
			Name:      page.Name,
			RelPath:   relSlash,
			Page:      &page,
			Source:    source,
			Truncated: srcTruncated,
		}, nil
	default:
		return ItemDetail{}, fmt.Errorf("unsupported item kind %q", kind)
	}
}

// Digest computes a bounded deterministic SHA-256 across all discovered
// *.smallpen packages (relative paths, file sizes, and mtimes). Returns "" if
// no *.smallpen packages exist under root.
func Digest(root string) (string, error) {
	absRoot, err := cleanRoot(root)
	if err != nil {
		return "", err
	}
	var pkgDirs []string
	if isSmallPenDir(absRoot) {
		pkgDirs = append(pkgDirs, absRoot)
	} else {
		if err := walkPackages(absRoot, absRoot, 0, &pkgDirs); err != nil {
			return "", err
		}
	}
	if len(pkgDirs) == 0 {
		return "", nil
	}
	sort.Strings(pkgDirs)
	h := sha256.New()
	fileCount := 0
	const maxDigestFiles = 4096
	for _, pkgDir := range pkgDirs {
		pkgRel, _ := filepath.Rel(absRoot, pkgDir)
		_, _ = io.WriteString(h, "pkg:"+filepath.ToSlash(pkgRel)+"\n")
		var files []string
		_ = filepath.WalkDir(pkgDir, func(path string, d fs.DirEntry, walkErr error) error {
			if walkErr != nil {
				return nil
			}
			if d.IsDir() {
				if path != pkgDir && (skippedDirs[d.Name()] || d.Name() == "assets") {
					return filepath.SkipDir
				}
				return nil
			}
			if fileCount >= maxDigestFiles {
				return filepath.SkipAll
			}
			fileCount++
			files = append(files, path)
			return nil
		})
		sort.Strings(files)
		for _, f := range files {
			info, statErr := os.Stat(f)
			if statErr != nil {
				continue
			}
			rel, _ := filepath.Rel(pkgDir, f)
			_, _ = fmt.Fprintf(h, "%s|%d|%d\n", filepath.ToSlash(rel), info.Size(), info.ModTime().UnixNano())
		}
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

func summarizePackage(absRoot, pkgDir string) (PackageSummary, error) {
	rel, err := filepath.Rel(absRoot, pkgDir)
	if err != nil {
		return PackageSummary{}, err
	}
	rel = filepath.ToSlash(rel)
	meta := parseIndexHTML(filepath.Join(pkgDir, "index.html"))
	tokens := parseTokensCSS(filepath.Join(pkgDir, "tokens.css"))
	compCount := countHTMLFiles(filepath.Join(pkgDir, "components"), maxComponentFiles)
	pageCount := countHTMLFiles(filepath.Join(pkgDir, "pages"), maxPageFiles)
	reviews, _ := readReviewsFile(filepath.Join(pkgDir, reviewsFileName))
	openReviews := 0
	for _, r := range reviews {
		if !r.Resolved {
			openReviews++
		}
	}
	name := strings.TrimSuffix(filepath.Base(pkgDir), ".smallpen")
	title := meta.title
	if title == "" {
		title = name
	}
	return PackageSummary{
		ID:              meta.id,
		Name:            name,
		Title:           title,
		RelPath:         rel,
		Appearance:      meta.appearance,
		Viewport:        meta.viewport,
		PageCount:       pageCount,
		ComponentCount:  compCount,
		TokenCount:      len(tokens.Light),
		OpenReviewCount: openReviews,
	}, nil
}

func countHTMLFiles(dir string, limit int) int {
	count := 0
	_ = filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return nil
		}
		if d.IsDir() {
			if path != dir && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if strings.HasSuffix(strings.ToLower(d.Name()), ".html") {
			count++
			if count >= limit {
				return filepath.SkipAll
			}
		}
		return nil
	})
	return count
}

func cleanRoot(root string) (string, error) {
	if strings.TrimSpace(root) == "" {
		root = "."
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(abs); err == nil {
		abs = resolved
	}
	info, err := os.Stat(abs)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", fmt.Errorf("root %q is not a directory", root)
	}
	return abs, nil
}

func resolvePackageDir(root, pkgRel string) (absRoot, pkgDir, relSlash string, err error) {
	absRoot, err = cleanRoot(root)
	if err != nil {
		return "", "", "", err
	}
	if strings.TrimSpace(pkgRel) == "" {
		pkgs, derr := Discover(absRoot)
		if derr != nil {
			return "", "", "", derr
		}
		if len(pkgs) == 0 {
			return "", "", "", ErrPackageNotFound
		}
		pkgRel = pkgs[0].RelPath
	}
	if pkgRel == "." && isSmallPenDir(absRoot) {
		return absRoot, absRoot, ".", nil
	}
	cleanRel, err := safeRelPath(pkgRel)
	if err != nil {
		return "", "", "", err
	}
	candidate, err := confineJoin(absRoot, cleanRel)
	if err != nil {
		return "", "", "", err
	}
	if !isSmallPenDir(candidate) {
		return "", "", "", fmt.Errorf("%w: %s", ErrPackageNotFound, pkgRel)
	}
	return absRoot, candidate, filepath.ToSlash(cleanRel), nil
}

func safeRelPath(rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if trimmed == "" {
		return "", ErrInvalidPath
	}
	if filepath.IsAbs(trimmed) || strings.HasPrefix(trimmed, "/") || strings.HasPrefix(trimmed, `\`) {
		return "", ErrInvalidPath
	}
	cleaned := filepath.Clean(trimmed)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, ".."+string(filepath.Separator)) {
		return "", ErrInvalidPath
	}
	return cleaned, nil
}

func confineJoin(base, rel string) (string, error) {
	joined := filepath.Join(base, rel)
	if resolvedBase, err := filepath.EvalSymlinks(base); err == nil {
		base = resolvedBase
	}
	if resolved, err := filepath.EvalSymlinks(joined); err == nil {
		joined = resolved
	}
	check, err := filepath.Rel(base, joined)
	if err != nil || check == ".." || strings.HasPrefix(check, ".."+string(filepath.Separator)) {
		return "", ErrInvalidPath
	}
	return joined, nil
}

func readBoundedFile(path string, maxBytes int64) ([]byte, bool, error) {
	f, err := os.Open(path)
	if err != nil {
		return nil, false, err
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	if err != nil {
		return nil, false, err
	}
	if int64(len(data)) > maxBytes {
		return data[:maxBytes], true, nil
	}
	return data, false, nil
}

type indexMeta struct {
	id         string
	title      string
	appearance string
	viewport   string
}

var (
	reHTMLTag    = regexp.MustCompile(`(?is)<html\b([^>]*)>`)
	reTitleTag   = regexp.MustCompile(`(?is)<title\b[^>]*>(.*?)</title>`)
	reMetaTag    = regexp.MustCompile(`(?is)<meta\b([^>]*)>`)
	reBodyTag    = regexp.MustCompile(`(?is)<body\b([^>]*)>`)
	reSpCompTag  = regexp.MustCompile(`(?is)<sp-component\b([^>]*)>`)
	reSpVarTag   = regexp.MustCompile(`(?is)<sp-variant\b([^>]*)>`)
	reAttr       = regexp.MustCompile(`([a-zA-Z0-9_:-]+)\s*=\s*"([^"]*)"`)
	reCSSBlock   = regexp.MustCompile(`(?s)([^{}]+)\{([^{}]*)\}`)
	reCSSVar     = regexp.MustCompile(`(--[a-zA-Z0-9_-]+)\s*:\s*([^;]+);`)
	reHTMLToken  = regexp.MustCompile(`(?s)<!--.*?-->|</?[a-zA-Z0-9_-]+\b[^>]*>|[^<]+`)
	reWhitespace = regexp.MustCompile(`\s+`)
)

func parseAttrs(raw string) map[string]string {
	attrs := map[string]string{}
	for _, m := range reAttr.FindAllStringSubmatch(raw, -1) {
		attrs[strings.ToLower(m[1])] = htmlUnescapeBasic(m[2])
	}
	return attrs
}

func htmlUnescapeBasic(s string) string {
	r := strings.NewReplacer(
		"&quot;", `"`,
		"&apos;", "'",
		"&#39;", "'",
		"&lt;", "<",
		"&gt;", ">",
		"&amp;", "&",
		"&#10;", "\n",
	)
	return r.Replace(s)
}

func parseIndexHTML(path string) indexMeta {
	raw, _, err := readBoundedFile(path, maxParseFileBytes)
	if err != nil {
		return indexMeta{}
	}
	src := string(raw)
	var meta indexMeta
	if m := reHTMLTag.FindStringSubmatch(src); len(m) > 1 {
		attrs := parseAttrs(m[1])
		meta.appearance = attrs["data-appearance"]
		meta.viewport = attrs["data-viewport"]
	}
	if m := reTitleTag.FindStringSubmatch(src); len(m) > 1 {
		meta.title = strings.TrimSpace(htmlUnescapeBasic(m[1]))
	}
	for _, m := range reMetaTag.FindAllStringSubmatch(src, -1) {
		attrs := parseAttrs(m[1])
		if attrs["name"] == "smallpen:package-id" && attrs["content"] != "" {
			meta.id = attrs["content"]
		}
	}
	return meta
}

func parseTokensCSS(path string) TokenSet {
	out := TokenSet{}
	raw, _, err := readBoundedFile(path, maxParseFileBytes)
	if err != nil {
		return out
	}
	src := stripCSSComments(string(raw))
	lightMap := map[string]int{}
	darkMap := map[string]int{}
	for _, m := range reCSSBlock.FindAllStringSubmatch(src, -1) {
		selector := strings.TrimSpace(m[1])
		body := m[2]
		if !strings.Contains(selector, ":root") {
			continue
		}
		tokens := extractCSSVars(body)
		if len(tokens) == 0 {
			continue
		}
		switch {
		case strings.Contains(selector, `data-appearance="dark"`):
			mergeTokens(&out.Dark, darkMap, tokens)
		case strings.Contains(selector, `data-viewport="`):
			vp := extractAttrValue(selector, "data-viewport")
			if vp != "" {
				if out.ViewportOverrides == nil {
					out.ViewportOverrides = map[string][]Token{}
				}
				out.ViewportOverrides[vp] = append(out.ViewportOverrides[vp], tokens...)
			}
		default:
			mergeTokens(&out.Light, lightMap, tokens)
		}
	}
	// Overlay dark overrides on top of light tokens so callers get a complete dark palette too.
	if len(out.Light) > 0 && len(out.Dark) > 0 {
		darkByName := make(map[string]Token, len(out.Dark))
		for _, t := range out.Dark {
			darkByName[t.Name] = t
		}
		merged := make([]Token, 0, len(out.Light))
		seen := make(map[string]bool, len(out.Light))
		for _, lt := range out.Light {
			if dt, ok := darkByName[lt.Name]; ok {
				merged = append(merged, dt)
			} else {
				merged = append(merged, lt)
			}
			seen[lt.Name] = true
		}
		for _, dt := range out.Dark {
			if !seen[dt.Name] {
				merged = append(merged, dt)
			}
		}
		out.Dark = merged
	}
	return out
}

func stripCSSComments(src string) string {
	var b strings.Builder
	b.Grow(len(src))
	for i := 0; i < len(src); {
		if i+1 < len(src) && src[i] == '/' && src[i+1] == '*' {
			end := strings.Index(src[i+2:], "*/")
			if end < 0 {
				break
			}
			i += 2 + end + 2
			continue
		}
		b.WriteByte(src[i])
		i++
	}
	return b.String()
}

func extractAttrValue(selector, attr string) string {
	needle := attr + `="`
	idx := strings.Index(selector, needle)
	if idx < 0 {
		return ""
	}
	rest := selector[idx+len(needle):]
	end := strings.IndexByte(rest, '"')
	if end < 0 {
		return ""
	}
	return rest[:end]
}

func extractCSSVars(body string) []Token {
	matches := reCSSVar.FindAllStringSubmatch(body, -1)
	out := make([]Token, 0, len(matches))
	for _, m := range matches {
		name := strings.TrimSpace(m[1])
		val := strings.TrimSpace(m[2])
		cat, isColor := classifyToken(name, val)
		out = append(out, Token{
			Name:     name,
			Value:    val,
			Category: cat,
			IsColor:  isColor,
		})
	}
	return out
}

func mergeTokens(dst *[]Token, idx map[string]int, items []Token) {
	for _, t := range items {
		if pos, ok := idx[t.Name]; ok {
			(*dst)[pos] = t
			continue
		}
		idx[t.Name] = len(*dst)
		*dst = append(*dst, t)
	}
}

func classifyToken(name, val string) (string, bool) {
	isColor := looksLikeColor(val)
	switch {
	case strings.HasPrefix(name, "--color-"):
		return "color", isColor || true
	case strings.HasPrefix(name, "--spacing-"):
		return "spacing", false
	case strings.HasPrefix(name, "--radius-"):
		return "radius", false
	case strings.HasPrefix(name, "--font-"), strings.HasPrefix(name, "--text-"), strings.HasPrefix(name, "--type-"):
		return "typography", false
	case strings.HasPrefix(name, "--size-"), strings.HasPrefix(name, "--border-"):
		return "size", false
	case strings.HasPrefix(name, "--shadow-"):
		return "shadow", false
	case strings.HasPrefix(name, "--opacity-"):
		return "opacity", false
	default:
		if isColor {
			return "color", true
		}
		return "other", false
	}
}

func looksLikeColor(val string) bool {
	v := strings.TrimSpace(strings.ToLower(val))
	if strings.HasPrefix(v, "#") {
		n := len(v) - 1
		return n == 3 || n == 4 || n == 6 || n == 8
	}
	return strings.HasPrefix(v, "rgb(") || strings.HasPrefix(v, "rgba(") || strings.HasPrefix(v, "hsl(") || strings.HasPrefix(v, "hsla(")
}

// ParseHexColor parses #RGB, #RGBA, #RRGGBB, or #RRGGBBAA into 8-bit RGBA values.
func ParseHexColor(val string) (r, g, b, a uint8, ok bool) {
	s := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(val), "#"))
	switch len(s) {
	case 3:
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2], 'f', 'f'})
	case 4:
		s = string([]byte{s[0], s[0], s[1], s[1], s[2], s[2], s[3], s[3]})
	case 6:
		s += "ff"
	case 8:
	default:
		return 0, 0, 0, 0, false
	}
	v, err := strconv.ParseUint(s, 16, 32)
	if err != nil {
		return 0, 0, 0, 0, false
	}
	return uint8(v >> 24), uint8(v >> 16), uint8(v >> 8), uint8(v), true
}

func parseComponentsDir(pkgDir string) ([]ComponentInfo, error) {
	compDir := filepath.Join(pkgDir, "components")
	entries, err := os.ReadDir(compDir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(strings.ToLower(entry.Name()), ".html") {
			continue
		}
		names = append(names, entry.Name())
		if len(names) >= maxComponentFiles {
			break
		}
	}
	sort.Strings(names)
	out := make([]ComponentInfo, 0, len(names))
	for _, name := range names {
		rel := "components/" + name
		raw, _, rerr := readBoundedFile(filepath.Join(compDir, name), maxParseFileBytes)
		if rerr != nil {
			continue
		}
		out = append(out, parseComponentHTML(rel, string(raw)))
	}
	return out, nil
}

func parseComponentHTML(relPath, src string) ComponentInfo {
	base := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
	comp := ComponentInfo{
		Name:    base,
		RelPath: relPath,
	}
	if m := reSpCompTag.FindStringSubmatch(src); len(m) > 1 {
		attrs := parseAttrs(m[1])
		if attrs["name"] != "" {
			comp.Name = attrs["name"]
		}
		if attrs["props"] != "" {
			comp.Props = parsePropsAttr(attrs["props"])
		}
	}
	for _, m := range reSpVarTag.FindAllStringSubmatch(src, -1) {
		attrs := parseAttrs(m[1])
		if when := strings.TrimSpace(attrs["when"]); when != "" {
			comp.Variants = append(comp.Variants, when)
		}
	}
	// Parse only the base template (before the first <sp-variant>) for structure/uses.
	baseSrc := src
	if idx := strings.Index(strings.ToLower(src), "<sp-variant"); idx > 0 {
		baseSrc = src[:idx]
	}
	nodes, uses, _ := parseHTMLStructure(baseSrc)
	comp.Nodes = nodes
	comp.Uses = uses
	return comp
}

func parsePropsAttr(raw string) []PropSpec {
	parts := strings.Split(raw, ";")
	out := make([]PropSpec, 0, len(parts))
	for _, part := range parts {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		name, vals, hasColon := strings.Cut(part, ":")
		spec := PropSpec{Name: strings.TrimSpace(name)}
		if hasColon {
			for _, v := range strings.Split(vals, "|") {
				if trimmed := strings.TrimSpace(v); trimmed != "" {
					spec.Values = append(spec.Values, trimmed)
				}
			}
		}
		if spec.Name != "" {
			out = append(out, spec)
		}
	}
	return out
}

func parsePagesDir(pkgDir string) ([]PageInfo, error) {
	pagesDir := filepath.Join(pkgDir, "pages")
	if _, err := os.Stat(pagesDir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	var rels []string
	err := filepath.WalkDir(pagesDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return nil
		}
		if d.IsDir() {
			if path != pagesDir && skippedDirs[d.Name()] {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(strings.ToLower(d.Name()), ".html") {
			return nil
		}
		rel, rerr := filepath.Rel(pkgDir, path)
		if rerr == nil {
			rels = append(rels, filepath.ToSlash(rel))
		}
		if len(rels) >= maxPageFiles {
			return filepath.SkipAll
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	sort.Strings(rels)
	out := make([]PageInfo, 0, len(rels))
	for _, rel := range rels {
		raw, _, rerr := readBoundedFile(filepath.Join(pkgDir, filepath.FromSlash(rel)), maxParseFileBytes)
		if rerr != nil {
			continue
		}
		out = append(out, parsePageHTML(rel, string(raw)))
	}
	return out, nil
}

func parsePageHTML(relPath, src string) PageInfo {
	base := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
	group := ""
	trimmed := strings.TrimPrefix(relPath, "pages/")
	if dir := filepath.ToSlash(filepath.Dir(trimmed)); dir != "." && dir != "" {
		group = dir
	}
	page := PageInfo{
		Name:    base,
		Group:   group,
		RelPath: relPath,
	}
	if m := reTitleTag.FindStringSubmatch(src); len(m) > 1 {
		page.Title = strings.TrimSpace(htmlUnescapeBasic(m[1]))
	}
	if m := reBodyTag.FindStringSubmatch(src); len(m) > 1 {
		attrs := parseAttrs(m[1])
		page.Canvas = attrs["data-canvas"]
		page.Flow = attrs["data-flow"]
		page.Viewport = attrs["data-viewport"]
	}
	bodySrc := src
	if loc := reBodyTag.FindStringIndex(src); loc != nil {
		bodySrc = src[loc[1]:]
		if end := strings.Index(strings.ToLower(bodySrc), "</body>"); end >= 0 {
			bodySrc = bodySrc[:end]
		}
	}
	nodes, uses, links := parseHTMLStructure(bodySrc)
	page.Nodes = nodes
	page.Uses = uses
	page.Links = links
	return page
}

var voidTags = map[string]bool{
	"area": true, "base": true, "br": true, "col": true, "embed": true,
	"hr": true, "img": true, "input": true, "link": true, "meta": true,
	"param": true, "source": true, "track": true, "wbr": true,
}

func parseHTMLStructure(src string) ([]NodeInfo, []string, []LinkInfo) {
	tokens := reHTMLToken.FindAllString(src, -1)
	var nodes []NodeInfo
	useSeen := map[string]bool{}
	var uses []string
	linkSeen := map[string]bool{}
	var links []LinkInfo
	depth := 0
	var stackIdx []int

	for _, tok := range tokens {
		if strings.HasPrefix(tok, "<!--") {
			continue
		}
		if strings.HasPrefix(tok, "</") {
			if depth > 0 {
				depth--
			}
			if len(stackIdx) > 0 {
				stackIdx = stackIdx[:len(stackIdx)-1]
			}
			continue
		}
		if strings.HasPrefix(tok, "<") {
			inner := strings.TrimSpace(tok[1 : len(tok)-1])
			selfClosing := strings.HasSuffix(inner, "/")
			if selfClosing {
				inner = strings.TrimSpace(strings.TrimSuffix(inner, "/"))
			}
			tag, attrRaw, _ := strings.Cut(inner, " ")
			tag = strings.ToLower(strings.TrimSpace(tag))
			if tag == "" || strings.HasPrefix(tag, "!") {
				continue
			}
			if voidTags[tag] {
				selfClosing = true
			}
			attrs := parseAttrs(attrRaw)
			comp := attrs["component"]
			if tag == "sp-use" && comp != "" && !useSeen[comp] {
				useSeen[comp] = true
				uses = append(uses, comp)
			}
			click := strings.TrimSpace(attrs["data-click"])
			if click != "" {
				target, overlay := parseClickTarget(click)
				key := attrs["data-name"] + "|" + target
				if target != "" && !linkSeen[key] {
					linkSeen[key] = true
					links = append(links, LinkInfo{
						From:    attrs["data-name"],
						Target:  target,
						Overlay: overlay,
					})
				}
			}
			nodeIdx := -1
			if len(nodes) < maxNodesPerItem && (attrs["data-name"] != "" || tag == "sp-use" || click != "") {
				nodeIdx = len(nodes)
				nodes = append(nodes, NodeInfo{
					Tag:       tag,
					Name:      attrs["data-name"],
					Component: comp,
					Props:     attrs["props"],
					Click:     click,
					Depth:     depth,
				})
			}
			if !selfClosing {
				depth++
				stackIdx = append(stackIdx, nodeIdx)
			}
			continue
		}
		text := strings.TrimSpace(reWhitespace.ReplaceAllString(htmlUnescapeBasic(tok), " "))
		if text != "" && len(stackIdx) > 0 {
			if idx := stackIdx[len(stackIdx)-1]; idx >= 0 && nodes[idx].Text == "" {
				if len(text) > 120 {
					text = text[:120] + "…"
				}
				nodes[idx].Text = text
			}
		}
	}
	sort.Strings(uses)
	return nodes, uses, links
}

func parseClickTarget(raw string) (string, bool) {
	first, _, _ := strings.Cut(raw, ";")
	first = strings.TrimSpace(first)
	if strings.HasPrefix(first, "overlay:") {
		return strings.TrimSpace(strings.TrimPrefix(first, "overlay:")), true
	}
	return first, false
}
