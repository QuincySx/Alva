package smallpen

import (
	"bytes"
	"encoding/base64"
	"errors"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"golang.org/x/net/html"
)

const (
	maxPreviewDepth      = 96
	maxPreviewNesting    = 24
	maxPreviewAttrs      = 64
	maxPreviewImages     = 8
	maxPreviewImageBytes = 64 << 10
	maxPreviewImageSide  = 1024
)

var errPreviewLimit = errors.New("设计预览超出处理上限")

// Templates are immutable and cached for one render only. The work budget
// also charges repeated uses of a template, including non-matching variants.
type previewRenderer struct {
	root                          *os.Root
	cache                         map[string]*previewNode
	active                        map[string]bool
	readLeft, nodesLeft, workLeft int
	out                           strings.Builder
	images                        []previewImage
}

type previewNode struct {
	tag      string
	attrs    map[string]string
	children []*previewNode
	text     string
	size     int
}

// expandPreviewMarkup expands the SmallPen dialect only. The resulting HTML
// is still untrusted and must go through the same sanitizer as ordinary pages.
func expandPreviewMarkup(pkgRoot *os.Root, src string, component bool, props map[string]string) (string, error) {
	r := &previewRenderer{
		root:     pkgRoot,
		cache:    map[string]*previewNode{},
		active:   map[string]bool{},
		readLeft: 4 << 20, nodesLeft: 40000, workLeft: 32 << 20,
	}
	doc, err := r.parse(src)
	if err != nil {
		return "", err
	}
	if component {
		def := doc.child("sp-component")
		if def == nil {
			return "", ErrItemNotFound
		}
		err = r.component(def, props, nil, 0)
	} else {
		for _, n := range doc.children {
			if err = r.render(n, nil, "", 0); err != nil {
				break
			}
		}
	}
	if err != nil {
		return "", err
	}
	return r.withImages(), nil
}

// Tokenize rather than use the browser's tree builder: SmallPen allows
// self-closing <sp-use/> and uses the exact parent/child hierarchy as paths.
func (r *previewRenderer) parse(src string) (*previewNode, error) {
	r.readLeft -= len(src)
	if len(src) > maxParseFileBytes || r.readLeft < 0 {
		return nil, errPreviewLimit
	}
	root := &previewNode{}
	stack := []*previewNode{root}
	z := html.NewTokenizer(strings.NewReader(src))
	for {
		kind := z.Next()
		if kind == html.ErrorToken {
			if z.Err() == io.EOF {
				return root, nil
			}
			return nil, z.Err()
		}
		r.nodesLeft--
		if r.nodesLeft < 0 || len(stack) > maxPreviewDepth {
			return nil, errPreviewLimit
		}
		n := &previewNode{size: len(z.Raw())}
		parent := stack[len(stack)-1]
		switch kind {
		case html.EndTagToken:
			tag, _ := z.TagName()
			for i := len(stack) - 1; i > 0; i-- {
				if stack[i].tag == string(tag) {
					stack = stack[:i]
					break
				}
			}
			continue
		case html.StartTagToken, html.SelfClosingTagToken:
			tag, more := z.TagName()
			if len(tag) > 128 {
				return nil, errPreviewLimit
			}
			n.tag = string(tag)
			n.attrs = make(map[string]string)
			for attrs := 0; more; attrs++ {
				var key, val []byte
				key, val, more = z.TagAttr()
				if attrs >= maxPreviewAttrs || len(key) > 128 || len(val) > 64<<10 {
					return nil, errPreviewLimit
				}
				n.attrs[string(key)] = string(val)
			}
			if kind == html.StartTagToken && !voidTags[n.tag] {
				stack = append(stack, n)
			}
		case html.TextToken, html.DoctypeToken:
			n.text = string(z.Raw())
		default:
			continue
		}
		parent.children = append(parent.children, n)
	}
}

func (n *previewNode) child(tag string) *previewNode {
	for _, child := range n.children {
		if child.tag == tag {
			return child
		}
	}
	return nil
}

func (r *previewRenderer) load(name string) (*previewNode, error) {
	if name == "" {
		return nil, nil
	}
	if len(name) > 250 || strings.TrimSpace(name) != name || strings.ContainsAny(name, "/\\:\x00") || strings.HasPrefix(name, ".") {
		return nil, ErrInvalidPath
	}
	if n, ok := r.cache[name]; ok {
		return n, nil
	}
	if len(r.cache) >= maxComponentFiles {
		return nil, errPreviewLimit
	}
	r.cache[name] = nil
	info, err := r.root.Lstat("components")
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil || !info.IsDir() {
		return nil, ErrInvalidPath
	}
	data, err := readBoundedFromRoot(r.root, "components/"+name+".html", int64(min(maxParseFileBytes, r.readLeft)))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if errors.Is(err, ErrInvalidPath) {
		return nil, ErrInvalidPath
	}
	if err != nil {
		return nil, errors.New("无法读取设计组件")
	}
	doc, err := r.parse(string(data))
	if err != nil {
		return nil, err
	}
	def := doc.child("sp-component")
	if def != nil {
		def.size = len(data)
	}
	r.cache[name] = def
	return def, nil
}

func addPreviewProps(props map[string]string, raw string) {
	for part := range strings.SplitSeq(raw, ";") {
		if k, v, ok := strings.Cut(part, ":"); ok {
			props[strings.TrimSpace(k)] = strings.TrimSpace(v)
		}
	}
}

func (r *previewRenderer) component(def *previewNode, props map[string]string, overrides []*previewNode, depth int) error {
	r.workLeft -= def.size
	if r.workLeft < 0 || depth > maxPreviewDepth || len(r.active) >= maxPreviewNesting {
		return errPreviewLimit
	}
	name := def.attrs["name"]
	if r.active[name] {
		return errors.New("设计组件存在循环引用")
	}
	r.active[name] = true
	defer delete(r.active, name)

	values := map[string]string{}
	for _, spec := range parsePropsAttr(def.attrs["props"]) {
		if len(spec.Values) == 0 {
			continue
		}
		v := props[spec.Name]
		if !slices.Contains(spec.Values, v) {
			v = spec.Values[0]
		}
		values[spec.Name] = v
	}
	var base *previewNode
	var variants []*previewNode
	for _, n := range def.children {
		if n.tag == "sp-variant" {
			when := map[string]string{}
			addPreviewProps(when, n.attrs["when"])
			match := len(when) > 0
			for k, v := range when {
				if values[k] != v {
					match = false
					break
				}
			}
			if match {
				variants = append(variants, n)
			}
		} else if n.tag != "" && base == nil {
			base = n
		}
	}
	if base == nil {
		return ErrItemNotFound
	}
	// Apply broad rules first, preserving declaration order for ties.
	slices.SortStableFunc(variants, func(a, b *previewNode) int {
		return strings.Count(a.attrs["when"], ":") - strings.Count(b.attrs["when"], ":")
	})
	return r.render(base, append(variants, overrides...), name, depth+1)
}

func (r *previewRenderer) write(s string) error {
	if len(s) > MaxPreviewHTMLBytes-r.out.Len() {
		return errPreviewLimit
	}
	r.out.WriteString(s)
	return nil
}

func (r *previewRenderer) render(n *previewNode, overrides []*previewNode, component string, depth int) error {
	if depth > maxPreviewDepth {
		return errPreviewLimit
	}
	if n.tag == "" {
		return r.write(n.text)
	}
	layers := append([]*previewNode{n}, overrides...)
	for i, layer := range layers {
		r.workLeft -= layer.size + 32*len(layer.children)
		if i > 0 {
			for _, c := range layer.children {
				r.workLeft -= c.size
			}
		}
	}
	if r.workLeft < 0 {
		return errPreviewLimit
	}
	tag := n.tag
	if tag == "sp-use" {
		name := n.attrs["component"]
		def, err := r.load(name)
		if err != nil {
			return err
		}
		if def != nil {
			props := map[string]string{}
			for _, layer := range layers {
				addPreviewProps(props, layer.attrs["props"])
			}
			return r.component(def, props, layers, depth+1)
		}
		// A partially authored package can reference a missing component.
		// Keep its explicit contents visible without inventing a template.
		tag, component = "div", name
	}
	attrs := map[string]string{}
	var classes []string
	patches := map[string][]*previewNode{}
	var replacement string
	for i, layer := range layers {
		for k, v := range layer.attrs {
			switch k {
			case "class":
				for token := range strings.FieldsSeq(v) {
					if len(classes) >= 1024 {
						return errPreviewLimit
					}
					classes = append(classes, token)
				}
			case "when", "component", "props":
			default:
				attrs[k] = v
				if len(attrs) > maxPreviewAttrs {
					return errPreviewLimit
				}
			}
		}
		if i == 0 {
			continue
		}
		for _, c := range layer.children {
			if id := c.attrs["data-name"]; id != "" {
				patches[id] = append(patches[id], c)
			} else if strings.TrimSpace(c.text) != "" {
				replacement = c.text
			}
		}
	}
	if len(classes) > 0 {
		attrs["class"] = mergePreviewClasses(classes)
	}
	if component != "" {
		attrs["data-sp-component"] = component
	}
	if tag == "img" {
		return r.image(attrs)
	}
	if err := r.write(previewStartTag(tag, attrs)); err != nil || voidTags[tag] {
		return err
	}
	if replacement != "" {
		if err := r.write(previewText(attrs["data-name"], replacement)); err != nil {
			return err
		}
	} else {
		for _, c := range n.children {
			if c.tag == "" {
				if err := r.write(previewText(attrs["data-name"], c.text)); err != nil {
					return err
				}
				continue
			}
			if err := r.render(c, patches[c.attrs["data-name"]], "", depth+1); err != nil {
				return err
			}
		}
	}
	return r.write("</" + tag + ">")
}

func previewStartTag(tag string, attrs map[string]string) string {
	start := html.Token{Type: html.StartTagToken, Data: tag}
	for k, v := range attrs {
		start.Attr = append(start.Attr, html.Attribute{Key: k, Val: v})
	}
	slices.SortFunc(start.Attr, func(a, b html.Attribute) int { return strings.Compare(a.Key, b.Key) })
	return start.String()
}

type previewImage struct {
	start, end int
	src        string
	attrs      map[string]string
}

// Write the offline fallback first. Images only get spare bytes after all
// component text and layout have been rendered, regardless of source order.
func (r *previewRenderer) image(attrs map[string]string) error {
	src := attrs["src"]
	delete(attrs, "src")
	delete(attrs, "srcset")
	delete(attrs, "sizes")
	start := r.out.Len()
	placeholder := map[string]string{"class": attrs["class"], "data-name": attrs["data-name"], "role": "img"}
	if err := r.write(previewStartTag("span", placeholder) + html.EscapeString(attrs["alt"]) + "</span>"); err != nil {
		return err
	}
	if len(r.images) < maxPreviewImages {
		r.images = append(r.images, previewImage{start, r.out.Len(), src, attrs})
	}
	return nil
}

func (r *previewRenderer) withImages() string {
	body := r.out.String()
	// Reserve space for the enclosing document, tokens and utility CSS.
	left := min(128<<10, MaxPreviewHTMLBytes-(64<<10)-len(body))
	if len(r.images) == 0 || left <= 0 {
		return body
	}
	var out strings.Builder
	pos := 0
	for _, slot := range r.images {
		uri := r.previewImageURI(slot.src)
		if uri == "" {
			continue
		}
		slot.attrs["src"] = uri
		tag := previewStartTag("img", slot.attrs)
		if len(tag) > left {
			continue
		}
		left -= len(tag)
		out.WriteString(body[pos:slot.start])
		out.WriteString(tag)
		pos = slot.end
	}
	if pos == 0 {
		return body
	}
	out.WriteString(body[pos:])
	return out.String()
}

// Resolve only the package's preview directory, never an arbitrary URL or
// filesystem path. The leading prefixes are authoring conventions for
// components, pages and grouped pages and are never passed to os.Root.
func (r *previewRenderer) previewImageURI(src string) string {
	src = strings.TrimPrefix(src, "./")
	src = strings.TrimPrefix(strings.TrimPrefix(src, "../"), "../")
	name, ok := strings.CutPrefix(src, "assets/previews/")
	if !ok || len(name) > 255 || strings.HasPrefix(name, ".") || strings.ContainsAny(name, "/\\:\x00?#") {
		return ""
	}
	mime, config, decode := "image/png", png.DecodeConfig, png.Decode
	switch strings.ToLower(path.Ext(name)) {
	case ".png":
	case ".jpg", ".jpeg":
		mime, config, decode = "image/jpeg", jpeg.DecodeConfig, jpeg.Decode
	default:
		return ""
	}
	for _, dir := range []string{"assets", "assets/previews"} {
		if info, err := r.root.Lstat(dir); err != nil || !info.IsDir() {
			return ""
		}
	}
	data, err := readBoundedFromRoot(r.root, "assets/previews/"+name, maxPreviewImageBytes)
	if err != nil {
		return ""
	}
	cfg, err := config(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 || cfg.Width > maxPreviewImageSide || cfg.Height > maxPreviewImageSide {
		return ""
	}
	if _, err = decode(bytes.NewReader(data)); err != nil {
		return ""
	}
	return "data:" + mime + ";base64," + base64.StdEncoding.EncodeToString(data)
}

// Alva's Icon component uses the same ordered private-use glyphs as Kit.
// Use only the built-in artwork; previews never load package font files.
var previewIcons = icon.Names()

func previewText(name, text string) string {
	if name != "Glyph" {
		return text
	}
	s := strings.TrimSpace(text)
	ch, n := utf8.DecodeRuneInString(s)
	i := int(ch - 0xe000)
	if i < 0 || i >= len(previewIcons) || n != len(s) {
		return text
	}
	data, ok := icon.Data(previewIcons[i])
	if !ok {
		return text
	}
	svg := string(data)
	svg = strings.Replace(svg, `width="24"`, `width="1em"`, 1)
	return strings.Replace(svg, `height="24"`, `height="1em"`, 1)
}

// SmallPen class attributes are patches, not replacements. Keep orthogonal
// utilities (e.g. text alignment, size and color) while resolving conflicts
// before stylesheet order can override the instance's selection.
func mergePreviewClasses(tokens []string) string {
	seen := map[string]bool{}
	out := make([]string, 0, len(tokens))
	for i := len(tokens) - 1; i >= 0; i-- {
		c := tokens[i]
		key, _, _ := strings.Cut(c, "-")
		switch c {
		case "shown", "hidden":
			key = "visibility"
		case "flex", "grid", "inline-flex":
			key = "display"
		case "flex-row", "flex-col":
			key = "direction"
		case "absolute", "relative":
			key = "position"
		case "text-center", "text-right", "text-left":
			key = "align"
		case "text-caption", "text-body", "text-subtitle", "text-heading", "text-display", "text-icon", "text-icon-small":
			key = "type"
		case "border", "border-focus":
			key = "stroke"
		case "border-inside", "border-l", "border-r", "border-t", "border-b":
			key = c
		default:
			switch key {
			case "w", "h", "p", "px", "py", "pt", "pl", "pb", "pr", "type", "text", "bg", "border", "gap", "opacity", "rounded", "items", "justify", "shadow", "leading":
			default:
				key = c
			}
		}
		if seen[key] {
			continue
		}
		seen[key] = true
		switch key {
		case "p":
			seen["px"], seen["py"] = true, true
			fallthrough
		case "px", "py":
			if seen["px"] {
				seen["pl"], seen["pr"] = true, true
			}
			if seen["py"] {
				seen["pt"], seen["pb"] = true, true
			}
		}
		if c != "shown" {
			out = append(out, c)
		}
	}
	slices.Reverse(out)
	return strings.Join(out, " ")
}
