//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	visualUpdateEvery = 150 * time.Millisecond
	visualHeightLimit = 512
	// The partial document is a separate, script-free page. The final
	// document always loads in a fresh ephemeral session.
	shellPrefix = `<!doctype html><html><head><meta charset="utf-8">`
	shellSuffix = `<style>body{pointer-events:none}</style></head><body inert></body></html>`
)

// Only inline visuals inherit the workbench defaults. Unlayered styles in
// the generated document take precedence, even with a universal selector.
func visualControls(p theme.Palette) string {
	hex := func(v theme.Color) string { return fmt.Sprintf("#%02x%02x%02x", v.R, v.G, v.B) }
	return fmt.Sprintf(`<style>@layer alva {
 :where(button,select,input[type=submit],input[type=button],input[type=reset]) {
 box-sizing:border-box; min-height:%dpx; padding:0 %dpx; border:1px solid %s; border-radius:%dpx;
 background-color:%s; color:%s; font:400 %dpx system-ui,sans-serif; cursor:pointer;
 }
 :where(button,select,input[type=submit],input[type=button],input[type=reset]):enabled:hover {background-color:%s}
 :where(button,select,input,textarea):focus-visible {outline:2px solid %s;outline-offset:2px}
 :where(button,select,input[type=submit],input[type=button],input[type=reset]):disabled {cursor:default;background-color:%s;color:%s}
 :where(input,select) {accent-color:%s}
}</style>`, theme.ControlHeight, theme.Space2, hex(p.Border), theme.RadiusCtrl, hex(p.Surface), hex(p.Text), theme.FontSizeBody, hex(p.Hover), hex(p.Accent), hex(p.Subtle), hex(p.Secondary), hex(p.Accent))
}

var (
	visualLight     = visualControls(theme.Light)
	visualDark      = visualControls(theme.Dark)
	visualShell     = shellPrefix + visualLight + shellSuffix
	visualDarkShell = shellPrefix + visualDark + shellSuffix
)

type visualHeight struct {
	height float32
	used   uint64
}

func (t *transcriptHTML) rememberHeight(key htmlBlockKey, h float32) {
	if t.heights == nil {
		t.heights = make(map[htmlBlockKey]visualHeight)
	}
	t.clock++
	t.heights[key] = visualHeight{h, t.clock}
	if len(t.heights) > visualHeightLimit {
		oldest := key
		for k, v := range t.heights {
			if v.used < t.heights[oldest].used {
				oldest = k
			}
		}
		delete(t.heights, oldest)
	}
}

type visualStream struct {
	latest chan string
	last   string // UI thread only
}

func (s *visualStream) push(source string) {
	if s.last == source {
		return
	}
	s.last = source
	select {
	case <-s.latest:
	default:
	}
	s.latest <- source // one writer, one slot
}

func (t *transcriptHTML) renderStream(c *ui.Context, key htmlBlockKey, source, label string) bool {
	if t.open == nil || key.child != "" || t.streamingReply == nil || !t.streamingReply(key) || len(source) > product.HTMLMaxBytes || !utf8.ValidString(source) || strings.ContainsRune(source, 0) || !strings.HasPrefix(strings.TrimSpace(source), "<") {
		return false
	}
	if t.stream == nil || t.liveKey != key {
		// Never steal an explicitly opened page within this reply.
		if t.state != htmlIdle && t.liveKey.session == key.session && t.liveKey.branch == key.branch && t.liveKey.row == key.row {
			return false
		}
		s := &visualStream{latest: make(chan string, 1)}
		shell := visualShell
		if c.Theme().Dark {
			shell = visualDarkShell
		}
		t.startPreview(key, htmlPreviewRequest{document: shell, stream: s})
	}
	t.stream.push(source)
	if t.state == htmlLive && t.page != nil {
		ui.WebView(c.Key("html-stream"), t.page.view()).Label("HTML stream " + label).AlignSelf(ui.Stretch).FillWidth().Height(t.height)
	} else if t.state == htmlStarting {
		ui.Box(c).Label("HTML starting " + label).AlignSelf(ui.Stretch).FillWidth().Height(t.height)
	} else {
		return false
	}
	return true
}

// Streaming HTML never becomes script source. Model text is passed as a
// string to a detached template. CSP independently blocks page scripts.
// Reuse the unchanged prefix of the body on each flush, replacing the
// unfinished tail only. No page-provided handlers or navigation survive.
func (p *mygoHTMLPreview) patch(ctx context.Context, source string) bool {
	data, err := json.Marshal(source)
	if err != nil {
		return false
	}
	result, err := p.page.EvalContext(ctx, `(html=>{
 if(location.protocol!=="alva-html:"||!document.body||document.readyState==="loading")return false;
 const body=document.body, template=document.createElement("template");
 template.innerHTML=html;
 const fragment=template.content;
 for(const n of fragment.querySelectorAll("script,iframe,object,embed,base,meta,link,template,animate,animateTransform,set,foreignObject")) n.remove();
 for(const n of fragment.querySelectorAll("*")){
  for(const a of Array.from(n.attributes)){
   if(/^on|^(?:href|xlink:href|action|formaction|autofocus|autoplay|contenteditable|data-alva-draft)$/i.test(a.name)) n.removeAttribute(a.name);
  }
 }
 let old=body.firstChild;
 while(old&&fragment.firstChild&&old.isEqualNode(fragment.firstChild)){
  old=old.nextSibling;
  fragment.firstChild.remove();
 }
 while(old){const next=old.nextSibling;old.remove();old=next}
 body.append(fragment);
 return true;
})(`+string(data)+`)`)
	return err == nil && result == true
}
