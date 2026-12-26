//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// htmlPreviewPage is one live preview. Its methods are safe from any goroutine
// except view, which the UI thread calls while building.
type htmlPreviewPage interface {
	view() ui.NativeWebView
	// measure is the page's own content height in CSS pixels, read from
	// the page; callers clamp it, as a page can report anything.
	measure(ctx context.Context) (float64, string, error)
	patch(context.Context, string) bool
	// snapshot is a PNG of what the page shows.
	snapshot() ([]byte, error)
	close()
}

// htmlPreviewOpener creates the preview page for one document. It blocks and
// is never called on the UI thread.
type htmlPreviewOpener func(document string) (htmlPreviewPage, error)

const (
	htmlPreviewScheme = "alva-html"
	htmlPreviewOrigin = htmlPreviewScheme + "://preview"
)

// htmlPreviewHeightScript measures the content, not the viewport: the web view
// is as tall as Alva last made it, so scrollHeight would never shrink. It
// answers 0 (ignored) until the preview document itself has parsed, so the
// blank page a web view starts with never sizes the row.
const htmlPreviewHeightScript = `(() => { const d = document.documentElement; ` +
	`if (!d || location.protocol !== "` + htmlPreviewScheme + `:" || document.readyState === "loading") return 0; ` +
	`const b = document.body; let h = d.getBoundingClientRect().height; ` +
	`if (b) { const s = getComputedStyle(b); h = Math.max(h, b.getBoundingClientRect().height + parseFloat(s.marginTop || 0) + parseFloat(s.marginBottom || 0)); } ` +
	`const a=b?.getAttribute("data-alva-draft");return a && a.length<=64 ? Math.ceil(h)+"|"+a : Math.ceil(h); })()`

// htmlPreviewPreload runs before the page's own scripts, in every frame. The
// CSP and content rules cover loads; this removes the two things they cannot:
// WebRTC, which reaches the network outside CSP, and file pickers (a page
// cannot read a file the user did not drop on it).
const htmlPreviewPreload = `(() => {
  const lock = (o, k, v) => { try { Object.defineProperty(o, k, { value: v, writable: false, configurable: false }); } catch (_) {} };
  for (const k of ["RTCPeerConnection", "webkitRTCPeerConnection", "RTCDataChannel", "RTCRtpSender", "RTCRtpReceiver", "RTCIceCandidate", "RTCSessionDescription"]) lock(window, k, undefined);
  if (window.HTMLInputElement) lock(HTMLInputElement.prototype, "showPicker", function () { throw new DOMException("File pickers are disabled in the preview", "NotAllowedError"); });
  addEventListener("click", (e) => { const t = e.target; if (t && t.tagName === "INPUT" && String(t.type).toLowerCase() === "file") e.preventDefault(); }, true);
})();`

// htmlPreviewDocuments maps each live preview page to the one document its
// scheme request may receive. Any other request — another path, another page,
// a page Alva did not open — is refused and counted.
var htmlPreviewDocuments = struct {
	sync.Mutex
	byPage  map[*mygo.Page]htmlPreviewDocument
	served  atomic.Int64
	refused atomic.Int64
}{byPage: make(map[*mygo.Page]htmlPreviewDocument)}

type htmlPreviewDocument struct {
	path, html string
	static     bool
}

var (
	htmlPreviewSchemeOnce sync.Once
	htmlPreviewSchemeErr  error
	htmlPreviewRulesOnce  sync.Once
	htmlPreviewRules      *mygo.ContentRules
	htmlPreviewRulesErr   error
)

func htmlPreviewCSPForDocument(doc htmlPreviewDocument) string {
	policy := product.HTMLPreviewCSP
	if doc.static || doc.html == visualShell || doc.html == visualDarkShell {
		policy = strings.Replace(policy, "script-src 'unsafe-inline'", "script-src 'none'", 1)
	}
	return policy + "; " + product.HTMLPreviewSandbox
}

func serveHTMLPreview(w http.ResponseWriter, r *http.Request) {
	page := mygo.CallerPage(r.Context())
	htmlPreviewDocuments.Lock()
	doc, ok := htmlPreviewDocuments.byPage[page]
	htmlPreviewDocuments.Unlock()
	if page == nil || !ok || r.Method != http.MethodGet || !strings.EqualFold(r.URL.Host, "preview") || r.URL.Path != doc.path {
		htmlPreviewDocuments.refused.Add(1)
		http.NotFound(w, r)
		return
	}
	htmlPreviewDocuments.served.Add(1)
	h := w.Header()
	h.Set("Content-Type", "text/html; charset=utf-8")
	h.Set("Content-Security-Policy", htmlPreviewCSPForDocument(doc))
	h.Set("Cache-Control", "no-store")
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	io.WriteString(w, doc.html)
}

// prepareHTMLPreview registers the scheme and compiles the content rules once.
// Both must be ready before the first preview page exists; a failure keeps
// every preview closed rather than opening one with a layer missing.
func prepareHTMLPreview() (*mygo.ContentRules, error) {
	htmlPreviewSchemeOnce.Do(func() {
		htmlPreviewSchemeErr = mygo.Protocol.HandleFunc(htmlPreviewScheme, serveHTMLPreview)
	})
	if htmlPreviewSchemeErr != nil {
		return nil, fmt.Errorf("HTML 预览协议注册失败：%w", htmlPreviewSchemeErr)
	}
	htmlPreviewRulesOnce.Do(func() {
		htmlPreviewRules, htmlPreviewRulesErr = mygo.CompileContentRules("alva-html-preview-offline-v1", product.HTMLPreviewContentRules)
	})
	if htmlPreviewRulesErr != nil {
		return nil, fmt.Errorf("HTML 预览断网规则编译失败：%w", htmlPreviewRulesErr)
	}
	return htmlPreviewRules, nil
}

// newMyGoHTMLPreviewOpener opens previews as web views of window.
func newMyGoHTMLPreviewOpener(window *mygo.Window) htmlPreviewOpener {
	return newMyGoHTMLPreviewOpenerMode(window, false)
}

// newMyGoStaticHTMLPreviewOpener opens offline plugin HTML previews with
// script-src 'none' CSP so static previews cannot execute JS.
func newMyGoStaticHTMLPreviewOpener(window *mygo.Window) htmlPreviewOpener {
	return newMyGoHTMLPreviewOpenerMode(window, true)
}

func newMyGoHTMLPreviewOpenerMode(window *mygo.Window, static bool) htmlPreviewOpener {
	return func(document string) (htmlPreviewPage, error) {
		if window == nil {
			return nil, errors.New("没有窗口")
		}
		rules, err := prepareHTMLPreview()
		if err != nil {
			return nil, err
		}
		var token [16]byte
		if _, err := rand.Read(token[:]); err != nil {
			return nil, err
		}
		view, err := window.NewWebView(mygo.WebViewOptions{
			BackgroundColor:   "#ffffff",
			ScrollToContainer: true,
			Page: mygo.PageOptions{
				Untrusted:        true,
				Session:          mygo.NewEphemeralSession(),
				ContentRules:     []*mygo.ContentRules{rules},
				PreloadScript:    htmlPreviewPreload,
				PreloadAllFrames: true,
				DevTools:         mygo.DevToolsDisabled,
			},
		})
		if err != nil {
			return nil, err
		}
		page := view.Page()
		path := "/" + hex.EncodeToString(token[:]) + "/"
		htmlPreviewDocuments.Lock()
		htmlPreviewDocuments.byPage[page] = htmlPreviewDocument{path: path, html: document, static: static}
		htmlPreviewDocuments.Unlock()
		preview := &mygoHTMLPreview{web: view, page: page}
		// Untrusted pages already get no permission, window, download or
		// cross-origin navigation; Alva says so explicitly and also cancels
		// same-origin navigation away from the one document.
		page.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if before, _, fragment := strings.Cut(e.URL, "#"); fragment && before == htmlPreviewOrigin+path {
				return
			}
			preview.navigations.Add(1)
			e.PreventDefault()
		})
		page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
		page.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
		page.OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
		if err := page.LoadURL(htmlPreviewOrigin + path); err != nil {
			preview.close()
			return nil, err
		}
		return preview, nil
	}
}

type mygoHTMLPreview struct {
	web         *mygo.WebView
	page        *mygo.Page
	navigations atomic.Int64
	once        sync.Once
}

func (p *mygoHTMLPreview) view() ui.NativeWebView { return p.web }

func (p *mygoHTMLPreview) measure(ctx context.Context) (float64, string, error) {
	value, err := p.page.EvalContext(ctx, htmlPreviewHeightScript)
	if err != nil {
		return 0, "", err
	}
	if height, ok := value.(float64); ok {
		return height, "", nil
	}
	if pair, ok := value.(string); ok {
		raw, label, _ := strings.Cut(pair, "|")
		h, err := strconv.ParseFloat(raw, 64)
		if err == nil && h >= 0 && h < 1e7 {
			if !hub.ValidActionLabel(label) {
				label = ""
			}
			return h, label, nil
		}
	}
	return 0, "", fmt.Errorf("页面尺寸无效：%T", value)
}

func (p *mygoHTMLPreview) snapshot() ([]byte, error) { return p.web.CapturePage() }

func (p *mygoHTMLPreview) close() {
	p.once.Do(func() {
		htmlPreviewDocuments.Lock()
		delete(htmlPreviewDocuments.byPage, p.page)
		htmlPreviewDocuments.Unlock()
		p.web.Destroy()
	})
}
