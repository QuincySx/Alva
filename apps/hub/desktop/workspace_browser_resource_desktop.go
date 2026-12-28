//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/apps/webreader"
	"github.com/egoist/mygo/ui"
)

type browserPickedElement struct {
	Tag      string
	Selector string
	Text     string
	Href     string
}

type workspaceBrowserState struct {
	session, tab, address, problem string
	target, externalError          string
	addressError                   string
	started                        time.Time
	history                        []webreader.Document
	index                          int
	request                        uint64
	cancel                         context.CancelFunc
	reads                          sync.WaitGroup
	inspecting                     bool
	picked                         *browserPickedElement
}

func (r *workspaceBrowserState) stop() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
		r.request++
		if len(r.history) > 0 {
			// Cancel the request without erasing a new draft in the editor.
			if r.address == r.target {
				r.address = r.history[r.index].Address
			}
			r.target = r.history[r.index].Address
		} else {
			r.problem = "已停止读取"
		}
	}
}

func (r *workspaceBrowserState) reset(session, tab string) {
	r.stop()
	r.request++
	r.session, r.tab, r.address, r.problem = session, tab, "", ""
	r.target, r.externalError, r.addressError = "", "", ""
	r.history, r.index = nil, 0
	r.inspecting, r.picked = false, nil
}

// A page or link can include private tokens in its query or fragment. Keep
// them in the navigation target, out of tooltips and chat references.
func browserReference(address string) string {
	u, err := url.Parse(address)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return ""
	}
	u.User, u.ForceQuery = nil, false
	u.RawQuery, u.Fragment, u.RawFragment = "", "", ""
	return u.String()
}

func (p *NativePage) citeBrowserElement(doc webreader.Document, el browserPickedElement, askNow bool) {
	owner := p
	if p.dockParent != nil {
		owner = p.dockParent
	}
	snippet := strings.TrimSpace(el.Text)
	if len(snippet) > 600 {
		snippet = strings.ToValidUTF8(snippet[:600], "") + "…"
	}
	header := fmt.Sprintf("[网页引用] %s (%s) · %s (%s)", strings.TrimSpace(doc.Title), browserReference(doc.Address), el.Tag, el.Selector)
	if el.Href != "" {
		header += " → " + browserReference(el.Href)
	}
	quote := header
	if snippet != "" {
		quote += "\n> " + strings.ReplaceAll(snippet, "\n", "\n> ")
	}
	if askNow {
		quote += "\n\n请分析这个页面元素："
	}
	if !owner.workspacePluginStageDraft(quote) {
		if strings.TrimSpace(owner.model.Draft) == "" {
			owner.model.Draft = quote
		} else {
			owner.model.Draft = strings.TrimRight(owner.model.Draft, "\n") + "\n\n" + quote
		}
		if owner.drafts != nil {
			owner.drafts[owner.selected] = owner.model.Draft
		}
	}
	p.webReader.inspecting = false
	p.webReader.picked = nil
	if askNow && owner.pane != "" {
		owner.setPane("")
	}
}

func (p *NativePage) browseWorkspaceURL(address string) {
	p.readWorkspaceURL(address, 15*time.Second)
}

// Escaping a Unicode path can expand a previously accepted address beyond
// the reader's input limit. Reuse a shorter spelling only for a known
// destination, and only if it round-trips to exactly the same URL.
func (r *workspaceBrowserState) navigationInput(address string) string {
	if address == "" || address != r.target {
		return address
	}
	if _, ok := webreader.NormalizeURL(address); ok {
		return address
	}
	if u, err := url.Parse(address); err == nil && u.Path != "" {
		input := strings.Replace(address, u.EscapedPath(), u.Path, 1)
		if dest, ok := webreader.NormalizeURL(input); ok && dest == address {
			return input
		}
	}
	return address
}

func (p *NativePage) readWorkspaceURL(address string, timeout time.Duration) {
	r := &p.webReader
	address = r.navigationInput(address)
	// Reject the draft before changing the current page or its in-flight read.
	target, ok := webreader.NormalizeURL(address)
	if !ok {
		r.address, r.addressError = address, "请输入 HTTP 或 HTTPS 网址"
		return
	}
	r.stop()
	r.request++
	r.addressError, r.problem, r.externalError = "", "", ""
	r.inspecting, r.picked = false, nil
	r.address = target
	r.target, r.started = target, time.Now()
	replace := len(r.history) > 0 && r.history[r.index].Address == target
	ctx, cancel := context.WithTimeout(p.ctx, timeout)
	r.cancel = cancel
	id := r.request
	r.reads.Add(1)
	go func() {
		defer r.reads.Done()
		doc, err := webreader.Read(ctx, address)
		reason := ctx.Err()
		cancel()
		if reason == context.Canceled {
			return
		}
		p.dispatch(func() {
			if r.request != id || r.cancel == nil {
				return
			}
			r.cancel = nil
			if reason == context.DeadlineExceeded {
				r.problem = "网页响应超时"
				return
			}
			if err != nil {
				r.problem = err.Error()
				return
			}
			if replace && len(r.history) > 0 {
				r.history[r.index] = doc
			} else {
				if len(r.history) > 0 {
					r.history = r.history[:r.index+1]
				}
				r.history = append(r.history, doc)
				if len(r.history) > 8 {
					r.history = append([]webreader.Document(nil), r.history[len(r.history)-8:]...)
				}
				r.index = len(r.history) - 1
			}
			r.target = doc.Address
			if r.address == target {
				r.address = doc.Address
			}
		})
	}()
}

func (r *workspaceBrowserState) restore(index int) {
	r.stop()
	r.request++
	r.index = index
	r.address = r.history[index].Address
	r.target, r.problem, r.externalError, r.addressError = r.address, "", "", ""
	r.inspecting, r.picked = false, nil
}

// Do not confuse a server-rendered placeholder with an active HTTP request.
// Match only a short standalone message. A paragraph or link is still useful.
func browserLoadingLabel(text string) bool {
	if len(text) > 128 {
		return false
	}
	text = strings.ToLower(strings.TrimRight(strings.TrimSpace(text), ".。…·!！ "))
	switch strings.Join(strings.Fields(text), " ") {
	case "loading", "loading page", "loading, please wait", "loading... please wait", "loading… please wait", "loading please wait",
		"正在加载", "加载中", "正在加载中", "页面加载中", "网页加载中", "正在加载，请稍候", "加载中，请稍候", "正在加载，请稍等", "页面加载中，请稍候":
		return true
	}
	return false
}

func browserPageStatus(doc webreader.Document) string {
	if len(doc.Links) != 0 {
		return ""
	}
	if strings.TrimSpace(doc.Text) == "" {
		return "页面没有可读取的正文"
	}
	if browserLoadingLabel(doc.Text) {
		return "无法在此预览完整网页"
	}
	return ""
}

func (r *workspaceBrowserState) openExternal(c *ui.Context, address string) {
	target, ok := webreader.NormalizeURL(r.navigationInput(address))
	if !ok {
		r.externalError = "网址无效，未打开系统浏览器"
		return
	}
	r.externalError = ""
	id := r.request
	c.OpenURLThen(target, func(err error) {
		if err != nil && r.request == id {
			r.externalError = "无法打开系统浏览器"
		}
	})
}

func (p *NativePage) buildWorkspaceBrowser(c *ui.Context, tab *hub.WorkspaceTab) {
	r := &p.webReader
	t := c.Theme()
	ui.Column(c.Key(tab.ID)).Label("Workspace web reader").Grow(1).MinHeight(0).FillWidth().Gap(theme.Space2).Padding(theme.Space2).
		OnShortcut(0, ui.KeyEscape, func() {
			if r.addressError != "" {
				r.address, r.addressError = r.target, ""
			} else if r.cancel != nil {
				r.stop()
			} else if r.inspecting || r.picked != nil {
				r.inspecting = false
				r.picked = nil
			} else if r.target != "" && r.address != r.target {
				r.address = r.target
			}
		}).Children(func() {
		var doc webreader.Document
		address, problem := r.target, r.problem
		if r.cancel == nil && problem == "" && len(r.history) > 0 {
			doc = r.history[r.index]
			address = doc.Address
			problem = browserPageStatus(doc)
		}
		readable := doc.Address != "" && problem == ""
		if address != "" || len(r.history) > 0 {
			p.browserToolbar(c, address, readable)
		}
		if r.externalError != "" {
			ui.Text(c, r.externalError).Role(ui.RoleStatus).TextColor(t.Danger).Wrap()
		}
		if !readable {
			p.browserStatus(c, doc, address, problem)
			return
		}
		p.browserArticle(c, doc)
	})
}

func (p *NativePage) bindWorkspaceBrowserPanel() workspacePanel {
	reset := func() { p.webReader.reset("", "") }
	return workspacePanel{
		entries: []workspacePanelEntry{{kind: "browser", title: "浏览器", icon: icon.Globe}},
		views: []workspacePanelView{{kind: "browser", icon: "globe", build: p.buildWorkspaceBrowser, match: sameWorkspacePanelKind,
			load: func(tab *hub.WorkspaceTab) {
				if p.webReader.session != p.selected || p.webReader.tab != tab.ID {
					p.webReader.reset(p.selected, tab.ID)
				}
			},
		}},
		stop: p.webReader.stop,
		reset: func(sessionChanged bool) {
			if sessionChanged {
				reset()
			}
		},
		forget: func(id string) {
			if p.webReader.tab == id {
				reset()
			}
		},
	}
}
