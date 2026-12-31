//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"sync/atomic"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

// miniappWebPage is one live L2 managed main-stage miniapp WebView.
// All methods except view() may be invoked off the UI thread.
type miniappWebPage interface {
	view() ui.NativeWebView
	setTheme(ctx context.Context, theme string) error
	close()
}

// miniappOpener creates a live L2 miniapp WebView bound to host and session.
// It blocks and is never called on the UI thread.
type miniappOpener func(host *product.MiniappHost, session *product.MiniappSession) (miniappWebPage, error)

// miniappProtocolPages routes alva-app:// scheme requests strictly by
// mygo.CallerPage to the owning window's MiniappHost, never sharing state or
// origin with L1 alva-html://preview.
var miniappProtocolPages = struct {
	mu      sync.RWMutex
	byPage  map[*mygo.Page]*product.MiniappHost
	served  atomic.Int64
	refused atomic.Int64
}{byPage: make(map[*mygo.Page]*product.MiniappHost)}

var (
	miniappSchemeOnce sync.Once
	miniappSchemeErr  error

	miniappRulesMu    sync.Mutex
	miniappRulesCache = make(map[string]*mygo.ContentRules)
)

func serveMiniappProtocol(w http.ResponseWriter, r *http.Request) {
	page := mygo.CallerPage(r.Context())
	miniappProtocolPages.mu.RLock()
	host := miniappProtocolPages.byPage[page]
	miniappProtocolPages.mu.RUnlock()
	if page == nil || host == nil {
		miniappProtocolPages.refused.Add(1)
		http.NotFound(w, r)
		return
	}
	miniappProtocolPages.served.Add(1)
	host.ServeCallerHTTP(page, w, r)
}

func registerMiniappProtocolPage(page *mygo.Page, host *product.MiniappHost, session *product.MiniappSession) {
	if page == nil || host == nil || session == nil {
		return
	}
	host.BindCaller(page, session)
	miniappProtocolPages.mu.Lock()
	miniappProtocolPages.byPage[page] = host
	miniappProtocolPages.mu.Unlock()
}

func unregisterMiniappProtocolPage(page *mygo.Page, host *product.MiniappHost) {
	if page == nil {
		return
	}
	miniappProtocolPages.mu.Lock()
	delete(miniappProtocolPages.byPage, page)
	miniappProtocolPages.mu.Unlock()
	if host != nil {
		host.UnbindCaller(page)
	}
}

// prepareMiniappProtocol registers the L2 alva-app:// scheme once and compiles
// (and caches) the per-plugin offline WebKit content-blocker rules.
func prepareMiniappProtocol(pluginID string) (*mygo.ContentRules, error) {
	miniappSchemeOnce.Do(func() {
		miniappSchemeErr = mygo.Protocol.HandleFunc(product.MiniappScheme, serveMiniappProtocol)
	})
	if miniappSchemeErr != nil {
		return nil, fmt.Errorf("小程序协议注册失败：%w", miniappSchemeErr)
	}
	rulesJSON, err := product.MiniappContentRules(pluginID)
	if err != nil {
		return nil, fmt.Errorf("小程序安全规则无效：%w", err)
	}
	key := strings.ToLower(pluginID)
	miniappRulesMu.Lock()
	defer miniappRulesMu.Unlock()
	if cached, ok := miniappRulesCache[key]; ok {
		return cached, nil
	}
	compiled, err := mygo.CompileContentRules("alva-miniapp-offline-v1-"+key, rulesJSON)
	if err != nil {
		return nil, fmt.Errorf("小程序断网规则编译失败：%w", err)
	}
	miniappRulesCache[key] = compiled
	return compiled, nil
}

// miniappNavigationAllowed reports whether a top-level navigation to rawURL is
// permitted for pluginID: only same-origin alva-app://<pluginID>/app/... (with
// optional query or #fragment) is allowed.
func miniappNavigationAllowed(pluginID, rawURL string) bool {
	if pluginID == "" || rawURL == "" {
		return false
	}
	u, err := url.Parse(rawURL)
	if err != nil {
		return false
	}
	if !strings.EqualFold(u.Scheme, product.MiniappScheme) {
		return false
	}
	if !strings.EqualFold(u.Host, pluginID) {
		return false
	}
	if !strings.HasPrefix(u.Path, "/app/") {
		return false
	}
	return true
}

func miniappNormalizedTheme(theme string) string {
	if strings.EqualFold(strings.TrimSpace(theme), "dark") {
		return "dark"
	}
	return "light"
}

func miniappSetThemeScript(theme string) string {
	encoded, _ := json.Marshal(miniappNormalizedTheme(theme))
	return `(() => { if (document.documentElement) document.documentElement.dataset.theme = ` + string(encoded) + `; })()`
}

// newMyGoMiniappOpener opens L2 managed main-stage miniapps inside window.
func newMyGoMiniappOpener(window *mygo.Window) miniappOpener {
	return func(host *product.MiniappHost, session *product.MiniappSession) (miniappWebPage, error) {
		if window == nil {
			return nil, errors.New("当前窗口不支持运行小程序")
		}
		if host == nil || session == nil {
			return nil, errors.New("小程序会话未就绪")
		}
		rules, err := prepareMiniappProtocol(session.PluginID())
		if err != nil {
			return nil, err
		}
		bg := "#ffffff"
		if session.Theme() == "dark" {
			bg = "#121212"
		}
		view, err := window.NewWebView(mygo.WebViewOptions{
			BackgroundColor: bg,
			Page: mygo.PageOptions{
				Untrusted:        true,
				Session:          mygo.NewEphemeralSession(),
				ContentRules:     []*mygo.ContentRules{rules},
				PreloadScript:    session.PreloadScript(),
				PreloadAllFrames: true,
				DevTools:         mygo.DevToolsDisabled,
			},
		})
		if err != nil {
			return nil, err
		}
		page := view.Page()
		registerMiniappProtocolPage(page, host, session)
		mp := &mygoMiniappPage{
			web:      view,
			page:     page,
			host:     host,
			pluginID: session.PluginID(),
		}
		page.OnWillNavigate(func(e *mygo.NavigateEvent) {
			if miniappNavigationAllowed(mp.pluginID, e.URL) {
				return
			}
			mp.blockedNavigations.Add(1)
			e.PreventDefault()
		})
		page.SetWindowOpenHandler(func(mygo.WindowOpenRequest) *mygo.WindowOptions { return nil })
		page.SetPermissionHandler(func(mygo.PermissionRequest) bool { return false })
		page.OnWillDownload(func(e *mygo.DownloadEvent) { e.PreventDefault() })
		if err := page.LoadURL(session.EntryURL()); err != nil {
			mp.close()
			return nil, err
		}
		return mp, nil
	}
}

type mygoMiniappPage struct {
	web                *mygo.WebView
	page               *mygo.Page
	host               *product.MiniappHost
	pluginID           string
	blockedNavigations atomic.Int64
	once               sync.Once
}

func (p *mygoMiniappPage) view() ui.NativeWebView { return p.web }

func (p *mygoMiniappPage) setTheme(ctx context.Context, theme string) error {
	if p.page == nil {
		return nil
	}
	_, err := p.page.EvalContext(ctx, miniappSetThemeScript(theme))
	return err
}

func (p *mygoMiniappPage) close() {
	p.once.Do(func() {
		unregisterMiniappProtocolPage(p.page, p.host)
		if p.web != nil {
			p.web.Destroy()
		}
	})
}
