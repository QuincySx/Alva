// INPUT: The search dialog's submitted query, product SearchService message pages, index progress and the shared navigation owner with its transcript anchor.
// OUTPUT: Message result section (title, archived mark, time, highlighted snippet), load-more paging, empty state and the open-at-message jump.
// POS: [L7 Hub UI] Renders committed message hits only; every read is one bounded page, and opening reuses the transcript Around window.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	// workspaceSearchMessagePage is one message page; workspaceSearchMessageMax
	// caps what the dialog keeps after repeated "load more".
	workspaceSearchMessagePage = 20
	workspaceSearchMessageMax  = 200
)

// workspaceSearchMessages are the message results of one submitted query. The
// epoch survives reset so a late page of an older query is always dropped.
type workspaceSearchMessages struct {
	query    string
	read     bool
	hits     []hub.MessageHit
	next     hub.MessageSearchCursor
	hasMore  bool
	capped   bool
	problem  string
	loading  bool
	retry    bool
	cancel   context.CancelFunc
	epoch    uint64
	examined int
}

func (m *workspaceSearchMessages) reset(query string, read bool) {
	if m.cancel != nil {
		m.cancel()
	}
	*m = workspaceSearchMessages{query: query, read: read, epoch: m.epoch + 1}
}

// accept adopts one page. A failed page keeps what is already shown and
// remembers whether retrying means the first page or the next one.
func (m *workspaceSearchMessages) accept(page hub.MessageSearchPage, err error, appendHits bool) {
	if err != nil {
		m.problem, m.retry = err.Error(), appendHits
		return
	}
	m.problem = ""
	if appendHits {
		m.hits = append(m.hits, page.Hits...)
	} else {
		m.hits = page.Hits
	}
	m.next, m.hasMore, m.examined = page.Next, page.HasMore, m.examined+page.Examined
	if len(m.hits) >= workspaceSearchMessageMax {
		m.hits, m.hasMore, m.capped = m.hits[:workspaceSearchMessageMax], false, true
	}
}

// nothingFound says the query is answered and no message matched it.
func (m workspaceSearchMessages) nothingFound() bool {
	return !m.read || len(m.hits) == 0 && !m.hasMore && m.problem == "" && !m.loading
}

func (p *NativePage) cancelWorkspaceSearchMessages() {
	m := &p.search.messages
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	m.loading = false
	m.epoch++
}

// loadWorkspaceSearchMessages reads the next message page of the shown query
// (or its first page again after a failure) and appends it.
func (p *NativePage) loadWorkspaceSearchMessages(first bool) {
	v := &p.search
	m := &v.messages
	search := p.Service.Search
	if search == nil || !p.workspaceSearchValid() || m.query != v.submitted || m.loading || !first && !m.hasMore {
		return
	}
	cursor := m.next
	if first {
		cursor = hub.MessageSearchCursor{}
	}
	p.cancelWorkspaceSearchMessages()
	ctx, cancel := context.WithCancel(p.ctx)
	m.cancel, m.loading, m.problem = cancel, true, ""
	epoch, query := m.epoch, m.query
	go func() {
		defer cancel()
		page, err := search.FindMessages(ctx, query, cursor, workspaceSearchMessagePage)
		if ctx.Err() != nil {
			return // replaced, closed or torn down
		}
		p.dispatch(func() {
			if m.epoch != epoch || m.query != query {
				return
			}
			m.loading, m.cancel, m.read = false, nil, true
			m.accept(page, err, !first)
		})
	}()
}

// openWorkspaceSearchMessage opens the hit's session with its transcript
// window around the message: the same anchor a fork link uses, so the jump is
// one bounded Around read, never a full session load.
func (p *NativePage) openWorkspaceSearchMessage(hit hub.MessageHit) {
	v := &p.search
	if p.busy || hit.SessionID == "" || hit.Sequence == 0 || !p.workspaceSearchValid() || v.messages.query != v.submitted {
		return
	}
	found := false
	for _, shown := range v.messages.hits {
		found = found || shown.SessionID == hit.SessionID && shown.Sequence == hit.Sequence
	}
	if !found {
		return
	}
	p.closeWorkspaceSearch()
	p.pendingAround = hit.Sequence
	p.navigateWorkspaceConversation(hit.SessionID)
}

func workspaceSearchSection(c *ui.Context, title, accessible string) {
	t := c.Theme()
	ui.Text(c, title).Label(accessible).FillWidth().Padding(8, 8, 2, 8).
		FontSize(workspaceFontCaption).FontWeight(600).LineHeight(1.5).TextColor(t.TextMuted)
}

func workspaceSearchArchivedBadge(c *ui.Context, key string) {
	ui.Row(c.Key(key)).Label("Archived session").Shrink(0).Children(func() {
		kit.Badge(c, "已归档", kit.BadgeProps{Key: "badge"})
	})
}

func (p *NativePage) buildWorkspaceSearchNothing(c *ui.Context) {
	query := p.search.submitted
	if utf8.RuneCountInString(query) > 24 {
		query = string([]rune(query)[:24]) + "…"
	}
	ui.Column(c.Key("search-nothing")).Label("Saved session search empty").FillWidth().Children(func() {
		kit.EmptyState(c, kit.EmptyStateProps{Title: "没有找到", Description: "任务标题、目录和消息里都没有「" + query + "」", Key: "empty"})
	})
}

func (p *NativePage) buildWorkspaceSearchMessages(c *ui.Context) {
	v := &p.search
	m := &v.messages
	if !m.read || v.submitted == "" || m.query != v.submitted {
		return
	}
	t := c.Theme()
	if len(m.hits) > 0 {
		workspaceSearchSection(c, "消息", "Message results")
	}
	// An unfinished backfill is said before the hits: older messages may be missing.
	if progress, problem := p.Service.Search.Progress(); problem != "" {
		workspaceSearchStatus(c, "消息索引已暂停，下次打开会继续；较早的消息可能暂时搜不到", "Message index paused")
	} else if progress.Total > 0 && !progress.Done {
		percent := progress.Scanned * 100 / progress.Total
		workspaceSearchStatus(c, fmt.Sprintf("正在为已有消息建立索引（%d%%），较早的消息可能暂时搜不到", percent), "Message index progress")
	}
	for _, hit := range m.hits {
		p.buildWorkspaceSearchMessage(c, hit)
	}
	switch {
	case m.problem != "":
		ui.Row(c).FillWidth().Gap(8).Padding(4, 8).AlignItems(ui.Center).Children(func() {
			ui.Text(c, m.problem).Label("Message search error").Grow(1).MinWidth(0).
				FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger)
			first := !m.retry
			kit.Button(c, "重试", kit.ButtonProps{Kind: kit.Danger, Key: "message-search-retry", OnClick: func() { p.loadWorkspaceSearchMessages(first) }}).
				Label("Retry message search")
		})
	case m.loading:
		workspaceSearchStatus(c, "正在搜索更早的消息…", "Message search loading")
	case m.capped:
		workspaceSearchStatus(c, "结果较多，只显示最近 200 条，换个更具体的词试试", "Message search capped")
	case m.hasMore:
		label := "加载更多消息"
		if len(m.hits) == 0 {
			label = "最近的消息里没有找到，继续搜索更早的消息"
		}
		ui.Row(c).FillWidth().Padding(4, 8).Children(func() {
			kit.Button(c, label, kit.ButtonProps{Kind: kit.Ghost, Key: "message-search-more", OnClick: func() { p.loadWorkspaceSearchMessages(false) }}).
				Label("Load more message results")
		})
	}
}

func (p *NativePage) buildWorkspaceSearchMessage(c *ui.Context, hit hub.MessageHit) {
	t := c.Theme()
	pl := theme.Of(c)
	key := fmt.Sprintf("%s-%d", hit.SessionID, hit.Sequence)
	who, glyph := "我", "circle-user-round"
	if hit.Role == hub.MessageRoleAssistant {
		who, glyph = "回复", "bot"
	}
	title := hit.Title
	if title == "" {
		title = "未命名任务"
	}
	p.workspaceSearchRow(c, "message-result-"+key, "Open message result "+key, title, false,
		func() { p.openWorkspaceSearchMessage(hit) }, func(iconColor ui.Color) {
			ui.Icon(c, workspaceIcon(glyph)).Size(workspaceIconSize, workspaceIconSize).TextColor(iconColor).Shrink(0).AlignSelf(ui.Start).Margin(2, 0, 0, 0)
			ui.Column(c).Grow(1).MinWidth(0).Gap(2).Padding(2, 0).Children(func() {
				ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
					ui.Text(c, title).Label("Message session title " + key).Grow(1).MinWidth(0).SingleLine().
						FontSize(workspaceFontBody).FontWeight(500).LineHeight(1.5).TextColor(t.Text)
					if hit.Archived {
						workspaceSearchArchivedBadge(c, "message-archived-"+key)
					}
					ui.Text(c, who+" · "+time.UnixMilli(hit.Time).Local().Format("2006-01-02 15:04")).Label("Message time " + key).Shrink(0).SingleLine().
						FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
				})
				spans := make([]ui.Span, 0, 2*len(hit.Matches)+1)
				at := 0
				for _, match := range hit.Matches {
					if match.Start < at || match.End > len(hit.Snippet) || match.Start >= match.End {
						continue // never trust an offset that does not fit the snippet
					}
					if match.Start > at {
						spans = append(spans, ui.Span{Text: hit.Snippet[at:match.Start]})
					}
					spans = append(spans, ui.Span{Text: hit.Snippet[match.Start:match.End], Weight: 600, Color: theme.UI(pl.Accent), Background: theme.UI(pl.AccentSoft), Radius: 3})
					at = match.End
				}
				if at < len(hit.Snippet) {
					spans = append(spans, ui.Span{Text: hit.Snippet[at:]})
				}
				ui.RichText(c, spans...).Label("Message snippet " + key).FillWidth().MinWidth(0).MaxLines(2).
					FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.TextMuted)
			})
		})
}
