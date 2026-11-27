// INPUT: User-entered HTTP(S) addresses and explicitly followed page links.
// OUTPUT: Native right-pane web reader with bounded text, links and local back/forward history.
// POS: [L7 Hub UI] Manual reading uses no Agent tools, shared browser cookies or transcript WebView.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/apps/webreader"
	"github.com/egoist/mygo/ui"
)

type workspaceBrowserState struct {
	session, tab, address, problem string
	history                        []webreader.Document
	index                          int
	request                        uint64
	cancel                         context.CancelFunc
	reads                          sync.WaitGroup
}

func (r *workspaceBrowserState) stop() {
	if r.cancel != nil {
		r.cancel()
		r.cancel = nil
		r.request++
		if len(r.history) > 0 {
			r.address = r.history[r.index].Address
		}
	}
}

func (r *workspaceBrowserState) reset(session, tab string) {
	r.stop()
	r.session, r.tab, r.address, r.problem = session, tab, "", ""
	r.history, r.index = nil, 0
}

func (p *NativePage) browseWorkspaceURL(address string) {
	r := &p.webReader
	r.stop()
	target, ok := webreader.NormalizeURL(address)
	if !ok {
		r.address = address
		r.problem = "请输入 HTTP 或 HTTPS 网址"
		return
	}
	r.problem = ""
	r.address = target
	replace := len(r.history) > 0 && r.history[r.index].Address == target
	ctx, cancel := context.WithCancel(p.ctx)
	r.cancel = cancel
	r.request++
	id := r.request
	r.reads.Add(1)
	go func() {
		doc, err := webreader.Read(ctx, address)
		cancelled := ctx.Err() != nil
		cancel()
		r.reads.Done()
		if cancelled {
			return
		}
		p.dispatch(func() {
			if r.request != id || r.cancel == nil {
				return
			}
			r.cancel = nil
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
			r.address = doc.Address
		})
	}()
}
func (p *NativePage) buildWorkspaceBrowser(c *ui.Context, tab *hub.WorkspaceTab) {
	r := &p.webReader
	ui.Column(c.Key(tab.ID)).Label("Workspace web reader").Grow(1).MinHeight(0).FillWidth().Gap(theme.Space2).Padding(theme.Space2).Children(func() {
		ui.Row(c.Key("address-bar")).FillWidth().Gap(theme.Space1).Children(func() {
			for _, n := range []struct {
				key, icon, label string
				offset           int
			}{{"back", "chevron-left", "后退", -1}, {"forward", "chevron-right", "前进", 1}} {
				target := r.index + n.offset
				workspaceIconAction(c, n.key, n.label, n.icon).Tooltip(n.label).Disabled(target < 0 || target >= len(r.history)).OnClick(func() { r.stop(); r.index = target; r.address = r.history[target].Address; r.problem = "" })
			}
			workspaceControlInput(c, "address", &r.address).Label("Website address").Placeholder("输入网址").Grow(1).MinWidth(0).OnSubmit(func() { p.browseWorkspaceURL(r.address) })
			workspaceIconAction(c, "go", "打开网址", "chevron-right").Tooltip("打开网址").Disabled(strings.TrimSpace(r.address) == "").OnClick(func() { p.browseWorkspaceURL(r.address) })
			if r.cancel != nil {
				workspaceIconAction(c, "cancel", "取消网页读取", "x").OnClick(r.stop)
			}
		})
		status := r.problem
		if r.cancel != nil {
			status = "正在读取网页…"
		}
		if status != "" {
			ui.Text(c, status).Role(ui.RoleStatus).TextColor(c.Theme().TextMuted).Wrap()
		}
		if len(r.history) == 0 {
			return
		}
		doc := r.history[r.index]
		ui.Scroll(c.Key("page:" + doc.Address)).Grow(1).FillWidth().MinHeight(0).Children(func() {
			ui.Column(c).FillWidth().Gap(theme.Space3).Padding(theme.Space2).Children(func() {
				if doc.Title != "" {
					ui.Text(c, doc.Title).Role(ui.RoleHeading).FontSize(16).FontWeight(600).Wrap()
				}
				if doc.Text != "" {
					ui.Text(c, doc.Text).FillWidth().Wrap()
				} else {
					ui.Text(c, "页面没有可读取的正文。").Wrap()
				}
				for i, link := range doc.Links {
					label := link.Title
					workspaceControlButton(c, fmt.Sprintf("link-%d", i), label, "ghost").Tooltip(link.Address).OnClick(func() { p.browseWorkspaceURL(link.Address) })
				}
			})
		})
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
