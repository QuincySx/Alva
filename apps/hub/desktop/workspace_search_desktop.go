//go:build desktop

package hubdesktop

import (
	"context"
	"log/slog"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// workspaceSearchPageSize stays inside the shared store's bounded session page
// budget. Paging is real: the dialog never claims a full search from page one.
const workspaceSearchPageSize = 32

// The dialog owns its typed text, committed query, pages, epoch and cancel, so
// the sidebar filter, its paging and its in-flight reads stay independent.
// Future settings/command search would add its own source here; no empty
// category or placeholder result is invented for it.
type workspaceSearchState struct {
	open             bool
	query, submitted string
	active           int
	hasPage, loading bool
	wantFocus        bool
	problem          string
	sessions         []hub.Session
	page             hub.SessionPage
	cursor           hub.SessionCursor
	back             []hub.SessionCursor
	loadedQuery      string
	request          workspacePageRequest[hub.SessionCursor]
	cancel           context.CancelFunc
	epoch            uint64
	input            ui.Handle
	// archived marks title results whose conversation tab was closed.
	archived map[string]bool
	// messages are the committed-message results of the submitted query.
	messages workspaceSearchMessages
	// debounce is the typing pause timer; debounceSeq retires a fired timer
	// whose text was replaced, submitted or closed meanwhile.
	debounce    *time.Timer
	debounceSeq uint64
	// Render-side phase dedup belongs to the UI thread, like every other field
	// here. The read-side facts travel by value to their own goroutine instead.
	renderEpoch                 uint64
	renderLoading, renderLogged bool
}

// workspaceSearchValid is the only gate for an actionable result set: the typed
// text must still match the query the visible page was read for, the read must
// have succeeded, and nothing newer may be in flight.
func (p *NativePage) workspaceSearchValid() bool {
	v := &p.search
	return v.open && !v.loading && v.problem == "" && v.hasPage && v.query == v.submitted
}

// Opening raises the dialog, focuses its input on the build that creates it and
// reads the real recent sessions when nothing has been read yet.
func (p *NativePage) openWorkspaceSearch() {
	v := &p.search
	v.open, v.wantFocus, v.active = true, true, -1
	v.renderLogged = false
	if v.query == "" && (!v.hasPage || v.loadedQuery != "") {
		p.submitWorkspaceSearch()
	}
}

// workspaceSearchTrace is one search read's numeric diagnostic record: epochs,
// byte lengths, durations, counts and bools only. Query text, session IDs,
// paths and error strings never reach a logger, and the goroutine holds the
// record by value so it never reads dialog fields after handing work to the UI.
type workspaceSearchTrace struct {
	logger      *slog.Logger
	epoch       uint64
	typedBytes  int
	targetBytes int
	started     time.Time
	pageSize    int
}

func (p *NativePage) newWorkspaceSearchTrace(epoch uint64, typed, target string) workspaceSearchTrace {
	return workspaceSearchTrace{
		logger:      workspaceSearchTraceLogger(p.diagnosticLog),
		epoch:       epoch,
		typedBytes:  len(typed),
		targetBytes: len(target),
		started:     time.Now(),
		pageSize:    workspaceSearchPageSize,
	}
}

// log emits one line per phase. A nil logger, which is the ordinary desktop
// case unless the app already owns a diagnostic logger, makes every phase inert.
func (t workspaceSearchTrace) log(phase string, attrs ...any) {
	if t.logger == nil {
		return
	}
	t.logger.Info("native_workspace_search_"+phase,
		append([]any{"epoch", t.epoch, "typed_bytes", t.typedBytes, "target_bytes", t.targetBytes,
			"page_size", t.pageSize, "elapsed_ms", time.Since(t.started).Milliseconds()}, attrs...)...)
}

// traceWorkspaceSearchRender reports the dialog's own epoch/loading transition
// once per change, so a held read, an epoch drop and a real apply are tellable
// apart without any per-frame Build spam.
func (p *NativePage) traceWorkspaceSearchRender() {
	v := &p.search
	logger := workspaceSearchTraceLogger(p.diagnosticLog)
	if logger == nil || (v.renderLogged && v.renderEpoch == v.epoch && v.renderLoading == v.loading) {
		return
	}
	v.renderLogged, v.renderEpoch, v.renderLoading = true, v.epoch, v.loading
	logger.Info("native_workspace_search_render", "epoch", v.epoch, "typed_bytes", len(v.query),
		"target_bytes", len(v.submitted), "loading", v.loading, "has_page", v.hasPage,
		"problem", v.problem != "", "result_count", len(v.sessions), "focus_pending", v.wantFocus)
}

func (p *NativePage) submitWorkspaceSearch() {
	p.loadWorkspaceSearchTarget(workspacePageTarget(hub.SessionCursor{}, nil, p.search.query))
}

// workspaceSearchDebounce is the typing pause after which the dialog commits
// the typed text by itself. A keystroke only restarts this timer; the one
// bounded read happens when typing stops, or at once on Enter.
const workspaceSearchDebounce = 300 * time.Millisecond

func (p *NativePage) scheduleWorkspaceSearch() {
	v := &p.search
	p.stopWorkspaceSearchDebounce()
	seq, typed := v.debounceSeq, v.query
	v.debounce = time.AfterFunc(workspaceSearchDebounce, func() {
		p.dispatch(func() {
			if v.debounceSeq != seq || !v.open || v.query != typed {
				return
			}
			v.debounce = nil
			if v.query == v.submitted && v.hasPage && !v.loading && v.problem == "" {
				return // typed back to the text already shown
			}
			p.submitWorkspaceSearch()
		})
	})
}

func (p *NativePage) stopWorkspaceSearchDebounce() {
	v := &p.search
	v.debounceSeq++
	if v.debounce != nil {
		v.debounce.Stop()
		v.debounce = nil
	}
}

func (p *NativePage) closeWorkspaceSearch() {
	v := &p.search
	v.open, v.wantFocus, v.loading = false, false, false
	v.renderLogged = false
	p.stopWorkspaceSearchDebounce()
	p.cancelWorkspaceSearchRead()
}

func (p *NativePage) cancelWorkspaceSearchRead() {
	v := &p.search
	if v.cancel != nil {
		v.cancel()
		v.cancel = nil
	}
	v.epoch++
	p.cancelWorkspaceSearchMessages()
}

// A re-entry cancels and epochs out the previous read, so fast re-typing, a
// close, or a reopen cannot let an older page overwrite a newer one.
func (p *NativePage) loadWorkspaceSearchTarget(target workspacePageRequest[hub.SessionCursor]) {
	v := &p.search
	p.stopWorkspaceSearchDebounce()
	p.cancelWorkspaceSearchRead()
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel = cancel
	v.epoch++
	epoch, query, cursor := v.epoch, target.query, target.cursor
	v.request = workspacePageTarget(cursor, target.back, query)
	v.loading, v.problem = true, ""
	// A fresh query (not a title page step) also reads its first message page.
	search := p.api().Search()
	withMessages := search != nil && query != "" && cursor == (hub.SessionCursor{}) && len(target.back) == 0
	// request fires after the cancel and epoch settle so the initial read, a
	// pager step and an explicit retry all report the same epoch they carry.
	trace := p.newWorkspaceSearchTrace(epoch, p.search.query, query)
	trace.log("request", "open", v.open, "back_len", len(target.back), "had_page", v.hasPage)
	go func() {
		defer cancel()
		trace.log("store-start", "cancelled_at_start", ctx.Err() != nil)
		storeStarted := time.Now()
		page, err := p.api().Conversations().Page(ctx, query, cursor, workspaceSearchPageSize)
		trace.log("store-done", "store_ms", time.Since(storeStarted).Milliseconds(),
			"err", err != nil, "result_count", len(page.Sessions))
		var archived map[string]bool
		if err == nil && search != nil && len(page.Sessions) > 0 {
			ids := make([]string, len(page.Sessions))
			for i, session := range page.Sessions {
				ids[i] = session.ID
			}
			archived, err = search.Archived(ctx, ids)
		}
		var messages hub.MessageSearchPage
		var messageErr error
		if err == nil && withMessages {
			messages, messageErr = search.FindMessages(ctx, query, hub.MessageSearchCursor{}, workspaceSearchMessagePage)
		}
		if ctx.Err() != nil {
			trace.log("ctx-skip", "cancelled", true)
			return // cancelled by a newer query, a close, or window teardown
		}
		trace.log("dispatch-enqueued")
		p.dispatch(func() {
			if p.search.epoch != epoch {
				trace.log("epoch-drop", "current_epoch", p.search.epoch)
				return
			}
			v.loading, v.cancel = false, nil
			if err != nil {
				v.problem = err.Error()
				return
			}
			// Requested cursor, query and page history are adopted together,
			// only after a successful read.
			v.sessions, v.page, v.cursor = page.Sessions, page, cursor
			v.back, v.submitted, v.loadedQuery, v.hasPage = target.back, query, query, true
			v.archived = archived
			if withMessages || query == "" {
				v.messages.reset(query, withMessages)
				v.messages.accept(messages, messageErr, false)
			}
			trace.log("applied", "loading", false, "result_count", len(page.Sessions))
		})
	}()
}

func (p *NativePage) retryWorkspaceSearch() {
	v := &p.search
	if v.loading || v.problem == "" || v.request.query != v.query {
		return
	}
	p.loadWorkspaceSearchTarget(v.request)
}

func (p *NativePage) nextWorkspaceSearch() {
	v := &p.search
	if !p.workspaceSearchValid() || !v.page.HasMore {
		return
	}
	back := append(append([]hub.SessionCursor(nil), v.back...), v.cursor)
	p.loadWorkspaceSearchTarget(workspacePageTarget(v.page.Next, back, v.submitted))
}

func (p *NativePage) previousWorkspaceSearch() {
	v := &p.search
	if !p.workspaceSearchValid() || len(v.back) == 0 {
		return
	}
	last := len(v.back) - 1
	p.loadWorkspaceSearchTarget(workspacePageTarget(v.back[last], v.back[:last], v.submitted))
}

// openWorkspaceSearchResult only accepts an ID from the currently valid page
// and navigates through the existing selection owner, which keeps the drafts
// and flushes the source scope itself. The dialog closes once that navigation
// actually took; a busy page or rejected selection leaves it open.
func (p *NativePage) openWorkspaceSearchResult(id string) {
	if p.busy || id == "" || !p.workspaceSearchValid() {
		return
	}
	var found bool
	for _, session := range p.search.sessions {
		if session.ID == id {
			found = true
			break
		}
	}
	if !found {
		return
	}
	p.closeWorkspaceSearch()
	p.navigateWorkspaceConversation(id)
}

func (p *NativePage) buildWorkspaceSearch(c *ui.Context) {
	v := &p.search
	if !v.open {
		if v.loading || v.cancel != nil {
			p.closeWorkspaceSearch() // a closed dialog never keeps a read alive
		}
		return
	}
	props := kit.DialogProps{
		Label: "Saved session search dialog", BodyLabel: "Saved session search results",
		Width: 560, MaxHeight: 600, OnDismiss: p.closeWorkspaceSearch,
	}
	props.Header = func() {
		t := c.Theme()
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			ui.Icon(c, workspaceIcon("search")).Size(workspaceIconSize, workspaceIconSize).TextColor(t.TextMuted).Shrink(0)
			search := kit.StyleFieldText(c, ui.TextInputBase(c.Key("session-search"), &v.query)).Label("Find saved session or message").
				Height(36).Padding(0, 4).FontSize(16).
				Placeholder("搜索任务标题、目录或消息").Grow(1).MinWidth(0).Bind(&v.input)
			if search.FocusVisible() {
				ink := t.Accent
				search.DrawOver(func(p *ui.Painter, r ui.Rect) {
					p.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 2, W: r.W, H: 2}, ink, 1)
				})
			}
			search.OnChange(func() {
				v.active = -1
				p.scheduleWorkspaceSearch()
			})
			search.OnSubmit(func() {
				if p.workspaceSearchValid() && v.active >= 0 && v.active < len(v.sessions) {
					p.openWorkspaceSearchResult(v.sessions[v.active].ID)
					return
				}
				v.active = -1
				p.submitWorkspaceSearch()
			})
			search.OnShortcut(0, ui.KeyDown, func() {
				if len(v.sessions) > 0 {
					if v.active < 0 {
						v.active = 0
					} else {
						v.active = (v.active + 1) % len(v.sessions)
					}
				}
			}).OnShortcut(0, ui.KeyUp, func() {
				if len(v.sessions) > 0 {
					if v.active <= 0 {
						v.active = len(v.sessions) - 1
					} else {
						v.active--
					}
				}
			})
			if v.wantFocus {
				v.input.Focus(c)
				v.wantFocus = false
			}
			workspaceControlButton(c, "session-search-submit", "搜索", "ghost").
				Label("Submit saved session search").OnClick(p.submitWorkspaceSearch)
			kit.IconButton(c, icon.Close, "Close session search", kit.IconButtonProps{Key: "workspace-search-close", Tooltip: "关闭搜索", OnClick: p.closeWorkspaceSearch})
		})
	}
	kit.Dialog(c.Key("workspace-search-dialog"), &v.open, props, func() {
		p.traceWorkspaceSearchRender()
		t := c.Theme()
		valid := p.workspaceSearchValid()
		ui.Column(c.Key("session-search-rows")).FillWidth().Shrink(0).Gap(theme.Space1).Children(func() {
			switch {
			case v.loading:
				workspaceSearchStatus(c, "正在搜索已存任务…", "Saved session search loading")
			case v.problem != "":
				ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					ui.Text(c, v.problem).Label("Saved session search error").Grow(1).MinWidth(0).
						FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger)
					workspaceRetry(c, "session-search-retry", "重试", v.request.query != v.query, p.retryWorkspaceSearch).
						Label("Retry saved session search")
				})
			case !valid:
				// Typed but uncommitted text has no result set yet; the visible
				// list stays empty instead of reusing the previous query's page.
				// The typing pause (or Enter) commits it.
				workspaceSearchStatus(c, "停止输入后开始搜索", "Saved session search not submitted")
			case v.submitted == "" && len(v.sessions) == 0:
				workspaceSearchStatus(c, "还没有已存任务", "Saved session search empty")
			case v.submitted != "" && len(v.sessions) == 0 && v.messages.nothingFound():
				p.buildWorkspaceSearchNothing(c)
			default:
				if v.submitted != "" && len(v.sessions) > 0 {
					workspaceSearchSection(c, "会话", "Session title results")
				}
				if v.active >= len(v.sessions) {
					v.active = -1
				}
				for i, session := range v.sessions {
					p.buildWorkspaceSearchResultAt(c, session, v.active >= 0 && i == v.active)
				}
				if v.page.HasMore || len(v.back) > 0 {
					ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
						workspaceControlButton(c, "session-search-previous", "上一页", "secondary", len(v.back) == 0).
							Label("Previous saved session page").OnClick(p.previousWorkspaceSearch)
						ui.Spacer(c)
						workspaceControlButton(c, "session-search-next", "下一页", "secondary", !v.page.HasMore).
							Label("Next saved session page").OnClick(p.nextWorkspaceSearch)
					})
				}
				p.buildWorkspaceSearchMessages(c)
			}
		})
	})
}

func workspaceSearchStatus(c *ui.Context, label, accessible string) {
	t := c.Theme()
	ui.Text(c, label).Label(accessible).FillWidth().Padding(4, 8).
		FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
}

// workspaceSearchRow is the one activatable result row of the dialog, shared
// by title and message results so both keep the same hover, selection and
// disabled behavior.
func (p *NativePage) workspaceSearchRow(c *ui.Context, key, label, tooltip string, selected bool, open func(), content func(iconColor ui.Color)) {
	t := c.Theme()
	row := ui.ButtonBase(c.Key(key)).Label(label).
		Tooltip(tooltip).FillWidth().MinWidth(0).MinHeight(workspaceNavigationRowHeight).
		Padding(4, 8).Gap(8).AlignItems(ui.Center).Radius(8).Selected(selected).Disabled(p.busy)
	if selected {
		row.Background(workspacePalette(c).selection)
	} else if row.Hovered() {
		row.Background(workspacePalette(c).hover)
	}
	iconColor := t.TextMuted
	if selected {
		iconColor = t.Text
	}
	row.OnClick(open).Children(func() { content(iconColor) })
}

func (p *NativePage) buildWorkspaceSearchResult(c *ui.Context, session hub.Session) {
	p.buildWorkspaceSearchResultAt(c, session, false)
}

func (p *NativePage) buildWorkspaceSearchResultAt(c *ui.Context, session hub.Session, active bool) {
	t := c.Theme()
	p.workspaceSearchRow(c, "session-result-"+session.ID, "Open saved session "+session.ID, p.sessionLabel(session), p.selected == session.ID || active,
		func() { p.openWorkspaceSearchResult(session.ID) }, func(iconColor ui.Color) {
			ui.Icon(c, workspaceIcon("message-square")).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0)
			directory := session.Workspace
			if directory == "" {
				directory = "未指定项目"
			}
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, session.Title).Label("Session title " + session.ID).Grow(1).MinWidth(0).SingleLine().
						FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Text)
					if p.search.archived[session.ID] {
						workspaceSearchArchivedBadge(c, "session-archived-"+session.ID)
					}
				})
				ui.Text(c, directory).Label("Session workspace " + session.ID).FillWidth().SingleLine().TruncateMiddle().
					FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
			})
		})
}
