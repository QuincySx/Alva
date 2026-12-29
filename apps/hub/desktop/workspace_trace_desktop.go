//go:build desktop

package hubdesktop

import (
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/chart"
	"github.com/egoist/mygo/ui/editor"
	"github.com/egoist/mygo/ui/markdown"
)

type traceCodeEditor struct {
	state *editor.State
	text  string
	lang  string
}

// workspaceTraceFrame is a parent trace kept while a child session is shown;
// returning restores it as it was, without another read.
type workspaceTraceFrame struct {
	target   product.TraceTarget
	window   *product.TraceWindow
	selected string
}

type workspaceTraceState struct {
	resourceID   string
	timelineOpen bool
	active       bool
	target       product.TraceTarget
	generation   uint64
	window       *product.TraceWindow
	steps        []product.TraceStep
	layout       product.TraceLayout
	waterfall    product.TraceLayout
	scale        product.TraceScale
	selected     string
	list         ui.ListState
	loading      bool
	epoch        uint64
	problem      string
	frames       []workspaceTraceFrame
	live         bool
	// followPending asks for one more live Newer once the read in flight
	// ends, so the refresh after a run stops is never skipped.
	followPending bool
	// pageFailed stops scroll-driven paging after an error until the user
	// acts or the next poll tick.
	pageFailed bool
	// version counts step-list replacements; built is the version the list
	// was last laid out with, so scroll paging never reads stale rows.
	version, built uint64

	// selectEpoch names the current selection; detailEpoch the current detail
	// read; detailShape the step state that read was made for.
	detail      product.TraceDetail
	detailBusy  bool
	selectEpoch uint64
	detailEpoch uint64
	detailShape string
	tab         string

	// The raw view holds one bounded segment of a record: rawText starts at
	// byte rawStart, rawNext continues it, rawStarts are the earlier segment
	// starts 「上一段」 returns to and rawTotal the record's size.
	rawSeq    uint64
	rawURI    string
	rawText   string
	rawStart  int64
	rawNext   int64
	rawTotal  int64
	rawStarts []int64
	rawMore   bool
	rawBusy   bool
	// rawLimit overrides the raw segment bound (tests); 0 = traceRawSegment.
	rawLimit int

	query          string
	queryFocus     bool
	searchQuery    string
	search         product.TraceSearchPage
	searchHits     []product.TraceHit
	searchBusy     bool
	searchEpoch    uint64

	// Detail in-view find, code formatting, wrapping, and payload decode state.
	detailFindOpen     bool
	detailFindFocus    bool
	detailFindQuery    string
	detailFindCase     bool
	detailFindIndex    int
	detailFindTotal    int
	detailFindJump     bool
	detailFormatted    bool
	detailFormattedSet bool
	detailWrap         bool
	detailWrapSet      bool
	detailDecodeOpen   bool
	detailDecodeIndex  int
	detailDecodeItems  []decodedPayload
	detailDecodeEditor *editor.State
	detailDecodeText   string
	detailEditors      map[string]*traceCodeEditor
	detailActiveText   string

	markdown *markdown.Options
	// childJump is a tool record a pending jump selects and then enters the
	// child session of (an agent call's card).
	childJump uint64
	// windowLimit overrides the TraceWindow byte limit (tests); 0 = default.
	windowLimit int
}

func (p *NativePage) resetTrace() {
	old := p.trace
	// Epochs only move forward, so no read started before the reset matches.
	p.trace = workspaceTraceState{active: old.active, resourceID: old.resourceID, markdown: old.markdown, windowLimit: old.windowLimit, rawLimit: old.rawLimit,
		epoch: old.epoch + 1, selectEpoch: old.selectEpoch + 1, detailEpoch: old.detailEpoch + 1, searchEpoch: old.searchEpoch + 1}
}

// The trace follows its resource tab independently of the central chat.
// Switching tabs keeps the bounded window. Closing the tab discards it.
func (p *NativePage) bindWorkspaceTracePanel() workspacePanel {
	return workspacePanel{
		entries: []workspacePanelEntry{{kind: "trace", title: "轨迹", icon: icon.Activity}},
		views: []workspacePanelView{{
			kind: "trace", match: sameWorkspacePanelKind, describe: func(tab *hub.WorkspaceTab) workspacePanelTab {
				return workspacePanelTab{label: tab.Title, kitIcon: icon.Activity}
			},
			load: func(tab *hub.WorkspaceTab) { p.trace.active = true; p.trace.resourceID = tab.ID },
			tick: func(*hub.WorkspaceTab) { p.pollTrace() },
			build: func(c *ui.Context, tab *hub.WorkspaceTab) {
				if p.trace.window == nil && !p.trace.loading && p.trace.problem == "" {
					target := product.TraceTarget{SessionID: p.selected, BranchID: tab.BranchID, Turn: tab.TraceTurn}
					for _, link := range tab.ChildPath {
						if link == 0 {
							break
						}
						target.Path = append(target.Path, product.ChildHop{LinkSequence: link})
					}
					p.openTrace(target, tab.Cursor, product.TraceHint{})
				}
				p.buildWorkspaceTrace(c)
			},
		}},
		stop: func() { p.trace.active = false },
		forget: func(id string) {
			if id == p.trace.resourceID {
				p.trace.active = false
				p.resetTrace()
			}
		},
		observe: p.observeTraceLocation,
	}
}

// Save a location, never a query, payload or native session identifier.
// Do not replace the last good location while a read is unresolved.
func (p *NativePage) observeTraceLocation() {
	t := &p.trace
	if !t.active || t.window == nil || t.target.SessionID != p.selected || t.loading {
		return
	}
	tab := p.workspaceActiveResource()
	if tab == nil || tab.ID != t.resourceID || tab.Kind != "trace" {
		return
	}
	var path [8]uint64
	for i, hop := range t.target.Path {
		path[i] = hop.LinkSequence
	}
	step, _ := p.traceSelectedStep()
	if tab.ChildPath != path || tab.BranchID != t.target.BranchID || tab.Cursor != step.First || tab.TraceTurn != t.target.Turn {
		tab.ChildPath, tab.BranchID, tab.Cursor, tab.TraceTurn = path, t.target.BranchID, step.First, t.target.Turn
		p.changedWorkspaceResources()
	}
}

// Record links and the launcher converge on the same tab, even if it was
// moved to a different group. Start the bounded read while a cold dock loads.
func (p *NativePage) revealTrace(target product.TraceTarget, focus uint64, hint product.TraceHint, child bool) {
	if target.SessionID == "" || target.SessionID != p.selected || target.BranchID == "" {
		return
	}
	if p.api().WorkspaceViews() == nil || p.resourcePanels.unavailable("trace") {
		p.problem = "轨迹面板未启用。"
		return
	}
	tab := hub.WorkspaceTab{Kind: "trace", Title: "轨迹", BranchID: target.BranchID}
	reader := p
	if s := p.workspaceResourceSession(); s != nil && s.loaded {
		opened := p.openWorkspaceResourceTab(tab, true)
		if opened == nil {
			reader = nil
			if m := p.resourceWindows; m != nil {
				for popup := range m.pages {
					if current := popup.workspaceActiveResource(); current != nil && current.Kind == "trace" && popup.selected == p.selected && m.resourceOrigins[popup] == p {
						reader = popup
						break
					}
				}
			}
			if reader == nil {
				return
			}
		} else {
			for side, group := range s.groups {
				if group.view.Active == opened.ID {
					reader = p.dockReader(side)
					break
				}
			}
		}
	} else {
		p.openToolResource(tab)
	}
	if reader == nil {
		return
	}
	if reader != p {
		reader.trace.tab = p.trace.tab
	}
	reader.trace.frames = nil
	if child {
		reader.trace.childJump = focus
	}
	reader.openTrace(target, focus, hint)
}

func (p *NativePage) showConversation() {
	if p.pane != "" {
		p.setPane("")
	}
	p.leaveSubagent()
}

// traceCurrent reports whether an asynchronous result still belongs to the
// trace that requested it.
func (p *NativePage) traceCurrent(session string, generation, epoch uint64) bool {
	return p.selected == session && p.generation == generation && p.trace.epoch == epoch
}

// settleTraceRead ends the page read started at epoch and reports whether its
// result may be applied. A read superseded by a newer one leaves loading to
// that read. Otherwise loading ends here even when the result is dropped; a
// result captured before an explicit edit moved the generation (Send, Stop,
// upload) reloads the trace around its current position, as the conversation
// reloads its tail.
func (p *NativePage) settleTraceRead(session string, generation, epoch uint64) bool {
	if p.trace.epoch != epoch || p.selected != session {
		return false
	}
	p.trace.loading = false
	if p.generation != generation {
		p.reloadTrace()
		return false
	}
	return true
}

// reloadTrace reopens the shown target, around the selected step if any.
func (p *NativePage) reloadTrace() {
	focus := uint64(0)
	if step, ok := p.traceSelectedStep(); ok {
		focus = step.First
	}
	p.openTrace(p.trace.target, focus, product.TraceHint{})
}

func (p *NativePage) clearTraceSearch() {
	p.trace.search, p.trace.searchHits, p.trace.searchQuery, p.trace.searchBusy = product.TraceSearchPage{}, nil, "", false
	p.trace.searchEpoch++
}

// openTrace shows target, selecting the step folding in record focus when it
// is set. A focus already inside the shown window is selected without a read.
func (p *NativePage) openTrace(target product.TraceTarget, focus uint64, hint product.TraceHint) {
	if p.api().Traces() == nil {
		p.trace.problem = "执行轨迹读取服务不可用。"
		return
	}
	childJump := p.trace.childJump
	p.trace.childJump = 0
	if focus == 0 || childJump != focus {
		childJump = 0
	}
	same := p.trace.window != nil && p.trace.generation == p.generation && sameTraceTarget(p.trace.target, target)
	if hint.Message != "" {
		p.trace.tab = "overview"
		p.trace.query = ""
		p.clearTraceSearch()
		p.trace.problem = ""
	}
	if same && focus != 0 && !p.trace.loading {
		if step, ok := p.trace.window.StepForJump(focus, hint); ok {
			p.selectTraceStep(step.ID)
			p.revealTraceStep(step.ID)
			if childJump != 0 {
				p.enterTraceChildOf(step)
			}
			return
		}
	}
	p.trace.epoch++
	p.trace.target, p.trace.generation = target, p.generation
	p.trace.loading, p.trace.problem, p.trace.pageFailed = true, "", false
	if !same {
		p.trace.window, p.trace.steps, p.trace.layout, p.trace.waterfall = nil, nil, product.TraceLayout{}, product.TraceLayout{}
		p.clearTraceSearch()
	}
	p.clearTraceSelection()
	session, generation, epoch := p.selected, p.generation, p.trace.epoch
	go func() {
		var chunk product.TraceChunk
		var err error
		if focus == 0 {
			chunk, err = p.api().Traces().Tail(p.ctx, target)
		} else {
			chunk, err = p.api().Traces().Around(p.ctx, target, focus, hint)
		}
		p.dispatch(func() {
			if !p.settleTraceRead(session, generation, epoch) {
				return
			}
			defer p.resumeTraceFollow()
			if err != nil {
				p.trace.problem = err.Error()
				return
			}
			window := product.NewTraceWindow(p.trace.windowLimit)
			window.Reset(chunk)
			window.Trim(focus == 0)
			p.trace.window = window
			p.refreshTraceSteps()
			if focus != 0 {
				if step, ok := window.StepForJump(focus, hint); ok {
					p.selectTraceStep(step.ID)
					p.revealTraceStep(step.ID)
					if childJump != 0 {
						p.enterTraceChildOf(step)
					}
				} else if hint.Message != "" && !window.Unsupported() {
					p.trace.problem = "未找到这条消息对应的执行记录。"
				}
				return
			}
			p.trace.list.ScrollToEnd()
		})
	}()
}

func sameTraceTarget(a, b product.TraceTarget) bool {
	if a.SessionID != b.SessionID || a.BranchID != b.BranchID || len(a.Path) != len(b.Path) {
		return false
	}
	for i := range a.Path {
		if a.Path[i] != b.Path[i] {
			return false
		}
	}
	return true
}

func (p *NativePage) refreshTraceSteps() {
	p.trace.version++
	if p.trace.window == nil {
		p.trace.steps, p.trace.layout, p.trace.waterfall = nil, product.TraceLayout{}, product.TraceLayout{}
		return
	}
	p.trace.steps = p.trace.window.Steps()
	// Only sort the detached presentation slice. Pairing, record cursors and
	// request comparisons still use the inspector's original sequence.
	slices.SortStableFunc(p.trace.steps, compareTraceStarts)
	p.trace.waterfall = product.LayoutTrace(p.trace.steps, product.TraceScaleDuration)
	p.setTraceScale(p.traceScale())
	if p.trace.selected == "" {
		return
	}
	step, ok := p.trace.window.Step(p.trace.selected)
	if !ok {
		p.clearTraceSelection()
		return
	}
	// An open call that paired, or gained records, re-reads its detail.
	if traceStepShape(step) != p.trace.detailShape {
		p.loadTraceDetail(step)
	}
}

func traceStepShape(step product.TraceStep) string {
	return fmt.Sprint(step.Open, step.Status, step.Last, len(step.Records), step.PreviousRequestID)
}

func (p *NativePage) traceScale() product.TraceScale {
	if p.trace.scale == "" {
		return product.TraceScaleDuration
	}
	return p.trace.scale
}

func (p *NativePage) setTraceScale(scale product.TraceScale) {
	p.trace.scale = scale
	if scale == product.TraceScaleDuration {
		p.trace.layout = p.trace.waterfall
		return
	}
	p.trace.layout = product.LayoutTrace(p.trace.steps, scale)
}

// traceOlder prepends the previous page; the keyed list keeps the rows in view.
func (p *NativePage) traceOlder() {
	w := p.trace.window
	if w == nil || p.trace.loading || !w.MoreBefore() || p.api().Traces() == nil {
		return
	}
	p.trace.loading = true
	session, generation, epoch, target, cursor := p.selected, p.generation, p.trace.epoch, p.trace.target, w.Cursor()
	go func() {
		chunk, err := p.api().Traces().Older(p.ctx, target, cursor)
		p.dispatch(func() {
			if !p.settleTraceRead(session, generation, epoch) || p.trace.window != w {
				return
			}
			defer p.resumeTraceFollow()
			if err != nil {
				p.trace.problem, p.trace.pageFailed = err.Error(), true
				return
			}
			w.ApplyOlder(chunk)
			w.Trim(false)
			p.refreshTraceSteps()
		})
	}()
}

// traceNewer appends the next page: live following of a window that holds the
// newest records, or paging forward (more) through a window that does not.
func (p *NativePage) traceNewer(more bool) {
	w := p.trace.window
	if w == nil || p.trace.loading || w.MoreAfter() != more || w.Unsupported() || p.api().Traces() == nil {
		return
	}
	if !more {
		p.trace.followPending = false
	}
	p.trace.loading = true
	session, generation, epoch, target, cursor := p.selected, p.generation, p.trace.epoch, p.trace.target, w.Cursor()
	atEnd := p.trace.list.AtEnd()
	go func() {
		chunk, err := p.api().Traces().Newer(p.ctx, target, cursor)
		p.dispatch(func() {
			if !p.settleTraceRead(session, generation, epoch) || p.trace.window != w {
				return
			}
			defer p.resumeTraceFollow()
			if err != nil {
				p.trace.problem, p.trace.pageFailed = err.Error(), true
				return
			}
			w.ApplyNewer(chunk)
			w.Trim(true)
			p.refreshTraceSteps()
			if atEnd {
				p.trace.list.ScrollToEnd()
			}
		})
	}()
}

// pollTrace refreshes a visible trace while its session runs, and once more
// after it stops so the final records appear.
func (p *NativePage) pollTrace() {
	p.trace.pageFailed = false // a new tick allows one more scroll-driven page
	if !p.trace.active || p.trace.window == nil || p.selected == "" || p.trace.target.SessionID != p.selected {
		return
	}
	running := p.detail.Session.ID == p.selected && p.detail.Session.Status == hub.Running
	if running || p.trace.live {
		p.trace.live = running
		p.trace.followPending = true
		p.resumeTraceFollow()
	}
}

// resumeTraceFollow issues the pending live read once no read is in flight.
func (p *NativePage) resumeTraceFollow() {
	w := p.trace.window
	if !p.trace.followPending || p.trace.loading || w == nil {
		return
	}
	if w.MoreAfter() || w.Unsupported() {
		p.trace.followPending = false // not following the newest records
		return
	}
	p.traceNewer(false)
}

// loadEarlierTrace is the explicit action; it also ends an error back-off.
func (p *NativePage) loadEarlierTrace() {
	p.trace.pageFailed = false
	p.traceOlder()
}

// followTraceScroll loads earlier steps when the list reaches its top and
// later ones when a window that ends before the newest record reaches its end.
func (p *NativePage) followTraceScroll() {
	w := p.trace.window
	if w == nil || p.trace.loading || p.trace.pageFailed || len(p.trace.steps) == 0 || p.trace.built != p.trace.version {
		return
	}
	first, last := p.trace.list.Visible()
	if last < first {
		return
	}
	if first < 3 && w.MoreBefore() {
		p.traceOlder()
		return
	}
	if w.MoreAfter() && last >= len(p.trace.steps)-3 {
		p.traceNewer(true)
	}
}

func (p *NativePage) clearTraceSelection() {
	p.trace.selected = ""
	p.trace.detail, p.trace.detailBusy, p.trace.detailShape = product.TraceDetail{}, false, ""
	p.trace.selectEpoch++
	p.trace.detailEpoch++
	p.trace.rawSeq, p.trace.rawURI, p.trace.rawText, p.trace.rawNext, p.trace.rawMore, p.trace.rawBusy = 0, "", "", 0, false, false
	p.trace.rawStart, p.trace.rawTotal, p.trace.rawStarts = 0, 0, nil
}

func (p *NativePage) revealTraceStep(id string) {
	for i, step := range p.trace.steps {
		if step.ID == id {
			p.trace.list.ScrollTo(i, ui.Center)
			return
		}
	}
}

// selectTraceStep selects a step and reads its bodies for the detail panel.
func (p *NativePage) selectTraceStep(id string) {
	w := p.trace.window
	if w == nil {
		return
	}
	step, ok := w.Step(id)
	if !ok {
		return
	}
	p.clearTraceSelection()
	p.trace.selected = id
	if p.trace.tab == "" || p.trace.tab == "raw" || p.trace.tab == "request" && step.Kind != product.TraceStepModel {
		p.trace.tab = "overview"
	}
	p.loadTraceDetail(step)
}

// loadTraceDetail (re)reads the selected step's detail for its current shape.
func (p *NativePage) loadTraceDetail(step product.TraceStep) {
	p.trace.detailEpoch++
	p.trace.detailBusy, p.trace.detailShape = true, traceStepShape(step)
	session, generation, epoch, detailEpoch, target, id := p.selected, p.generation, p.trace.epoch, p.trace.detailEpoch, p.trace.target, step.ID
	go func() {
		detail, err := p.api().Traces().Detail(p.ctx, target, step)
		p.dispatch(func() {
			if p.trace.detailEpoch != detailEpoch || p.trace.selected != id {
				return // a later read or selection owns detailBusy
			}
			p.trace.detailBusy = false
			if p.selected != session || p.trace.epoch != epoch {
				return
			}
			if p.generation != generation {
				if current, ok := p.traceSelectedStep(); ok {
					p.loadTraceDetail(current)
				}
				return
			}
			if err != nil {
				p.trace.problem = err.Error()
				return
			}
			p.trace.detail = detail
		})
	}()
}

func (p *NativePage) traceSelectedStep() (product.TraceStep, bool) {
	if p.trace.window == nil || p.trace.selected == "" {
		return product.TraceStep{}, false
	}
	return p.trace.window.Step(p.trace.selected)
}

// traceRawSegment bounds the raw text one record view holds: 「加载更多」
// appends 2 KiB pages up to it, then 「下一段」 replaces the shown text with
// the following pages and 「上一段」 returns, so a large record (a long tool
// output) is never accumulated whole on the UI thread.
const (
	traceRawSegment   = 32 << 10
	traceRawBackLimit = 1024 // earlier segment starts kept for 「上一段」
)

// traceRawMove is what a raw read does with the shown segment.
type traceRawMove int

const (
	traceRawOpen     traceRawMove = iota // the record's first page
	traceRawMore                         // append the next page to the segment
	traceRawNext                         // the next segment replaces this one
	traceRawPrevious                     // the previous segment replaces this one
)

func (p *NativePage) traceRawLimit() int {
	if p.trace.rawLimit > 0 {
		return p.trace.rawLimit
	}
	return traceRawSegment
}

// readTraceRaw reads one of the selected step's records, identified by its
// sequence, in 2 KiB pages within one bounded segment.
func (p *NativePage) readTraceRaw(sequence uint64, move traceRawMove) {
	step, ok := p.traceSelectedStep()
	if !ok || p.trace.rawBusy {
		return
	}
	var record product.TraceRecord
	for _, candidate := range step.Records {
		if candidate.Sequence == sequence {
			record = candidate
		}
	}
	if record.Sequence == 0 || record.URI == "" {
		return
	}
	same := p.trace.rawSeq == sequence
	offset, starts, appendPage := int64(0), []int64(nil), false
	switch {
	case same && move == traceRawMore && len(p.trace.rawText) < p.traceRawLimit():
		offset, starts, appendPage = p.trace.rawNext, p.trace.rawStarts, true
	case same && move == traceRawNext && p.trace.rawMore:
		offset, starts = p.trace.rawNext, append(append([]int64(nil), p.trace.rawStarts...), p.trace.rawStart)
		if len(starts) > traceRawBackLimit {
			starts = starts[len(starts)-traceRawBackLimit:]
		}
	case same && move == traceRawPrevious && len(p.trace.rawStarts) > 0:
		last := len(p.trace.rawStarts) - 1
		offset, starts = p.trace.rawStarts[last], append([]int64(nil), p.trace.rawStarts[:last]...)
	case same && move != traceRawOpen:
		return
	default:
		p.trace.rawText, p.trace.rawStart, p.trace.rawNext, p.trace.rawTotal, p.trace.rawStarts, p.trace.rawMore = "", 0, 0, 0, nil, false
	}
	p.trace.rawSeq, p.trace.rawURI, p.trace.rawBusy = sequence, record.URI, true
	session, generation, epoch, selectEpoch, target := p.selected, p.generation, p.trace.epoch, p.trace.selectEpoch, p.trace.target
	go func() {
		page, err := p.api().Traces().Raw(p.ctx, target, record.URI, offset)
		p.dispatch(func() {
			if p.trace.selectEpoch != selectEpoch || p.trace.rawSeq != sequence {
				return // a later selection or record owns rawBusy
			}
			p.trace.rawBusy = false
			if !p.traceCurrent(session, generation, epoch) {
				return // stale page; the user can read it again
			}
			if err != nil {
				p.trace.problem = err.Error()
				return
			}
			if appendPage {
				p.trace.rawText += page.Text
			} else {
				p.trace.rawText, p.trace.rawStart, p.trace.rawStarts = page.Text, offset, starts
			}
			p.trace.rawNext, p.trace.rawMore, p.trace.rawTotal = page.NextOffset, page.Truncated && page.NextOffset > offset, page.TotalBytes
		})
	}()
}

// enterTraceChild keeps the parent trace and opens the child session's.
func (p *NativePage) enterTraceChild(step product.TraceStep) {
	child, err := p.trace.target.Child(step)
	if err != nil {
		p.trace.problem = err.Error()
		return
	}
	p.trace.frames = append(p.trace.frames, workspaceTraceFrame{target: p.trace.target, window: p.trace.window, selected: p.trace.selected})
	p.trace.window = nil
	p.openTrace(child, 0, product.TraceHint{})
}

// enterTraceChildOf enters the child session an agent call's selected tool
// step started; its link record names the step's intent as parent.
func (p *NativePage) enterTraceChildOf(step product.TraceStep) {
	if p.trace.window == nil {
		return
	}
	child, ok := p.trace.window.ChildStepOf(step.First)
	if !ok {
		p.trace.problem = "没有找到这次调用的子会话记录。"
		return
	}
	p.enterTraceChild(child)
}

func (p *NativePage) returnTraceParent() {
	if len(p.trace.frames) == 0 {
		// A restored child tab carries the verified link path, not its parents' windows.
		if target := p.trace.target; len(target.Path) > 0 {
			last := len(target.Path) - 1
			link := target.Path[last].LinkSequence
			target.Path = target.Path[:last]
			if last == 0 {
				target.Turn = 0
			}
			p.openTrace(target, link, product.TraceHint{})
		}
		return
	}
	frame := p.trace.frames[len(p.trace.frames)-1]
	p.trace.frames = p.trace.frames[:len(p.trace.frames)-1]
	p.trace.epoch++
	p.trace.loading, p.trace.problem, p.trace.pageFailed = false, "", false
	p.trace.target, p.trace.window = frame.target, frame.window
	p.clearTraceSearch()
	p.refreshTraceSteps()
	p.clearTraceSelection()
	if frame.selected != "" {
		p.selectTraceStep(frame.selected)
		p.revealTraceStep(frame.selected)
	}
}

// searchTrace pages a literal search; continuing appends the next page.
func (p *NativePage) searchTrace(more bool) {
	query := strings.TrimSpace(p.trace.query)
	if p.trace.searchBusy || p.api().Traces() == nil || query == "" && !more {
		return
	}
	after, high := uint64(0), uint64(0)
	if more {
		query, after, high = p.trace.searchQuery, p.trace.search.Next, p.trace.search.HighWater
	} else {
		p.trace.searchHits = nil
	}
	p.trace.searchBusy, p.trace.searchQuery = true, query
	p.trace.searchEpoch++
	session, token, target := p.selected, p.trace.searchEpoch, p.trace.target
	go func() {
		page, err := p.api().Traces().Search(p.ctx, target, query, after, high)
		p.dispatch(func() {
			if p.trace.searchEpoch != token {
				return // results were cleared or replaced; that path ended searchBusy
			}
			p.trace.searchBusy = false
			// Hits are committed facts of the target; a reload of the same
			// target keeps them.
			if p.selected != session || !sameTraceTarget(p.trace.target, target) {
				return
			}
			if err != nil {
				p.trace.problem = err.Error()
				return
			}
			p.trace.search = page
			p.trace.searchHits = append(p.trace.searchHits, page.Hits...)
		})
	}()
}

func (p *NativePage) jumpTraceHit(hit product.TraceHit) {
	p.openTrace(p.trace.target, hit.Sequence, product.TraceHint{})
}

// --- presentation ---

func traceKindLabel(kind product.TraceStepKind) string {
	switch kind {
	case product.TraceStepInput:
		return "用户"
	case product.TraceStepExecutor:
		return "执行器"
	case product.TraceStepEvent:
		return "事件"
	case product.TraceStepModel:
		return "模型"
	case product.TraceStepTool:
		return "工具"
	case product.TraceStepChild:
		return "子 Agent"
	}
	return string(kind)
}

func traceStatusLabel(status string) string {
	switch status {
	case "running":
		return "进行中"
	case "succeeded":
		return "成功"
	case "failed":
		return "失败"
	case "interrupted":
		return "已中断"
	case "waiting":
		return "等待中"
	case "cancelled":
		return "已取消"
	case "":
		return "—"
	}
	return status
}

func traceDuration(d time.Duration) string {
	switch {
	case d <= 0:
		return ""
	case d < time.Microsecond:
		return strconv.FormatInt(d.Nanoseconds(), 10) + " ns"
	case d < time.Millisecond:
		return strconv.FormatInt(d.Microseconds(), 10) + " µs"
	case d < time.Second:
		return strconv.FormatInt(d.Milliseconds(), 10) + " ms"
	case d < time.Minute:
		return strconv.FormatFloat(d.Round(10*time.Millisecond).Seconds(), 'f', -1, 64) + " s"
	}
	return d.Round(time.Second).String()
}

// traceElapsedLabel names a timeline tick by its offset from the window start.
func traceElapsedLabel(d time.Duration) string {
	if d <= 0 {
		return "0"
	}
	return "+" + traceDuration(d)
}

func traceClock(at time.Time) string {
	if at.IsZero() {
		return "—"
	}
	return at.Local().Format("2006-01-02 15:04:05.000")
}

func traceStepTitle(step product.TraceStep) string {
	turn := "第 ? 轮"
	if step.Turn != 0 {
		turn = "第 " + strconv.FormatUint(step.Turn, 10) + " 轮"
	}
	if step.Ordinal == 0 {
		return turn
	}
	if !step.OrdinalExact {
		return turn + " · 窗口内第 " + strconv.Itoa(step.Ordinal) + " 步"
	}
	return turn + " · 第 " + strconv.Itoa(step.Ordinal) + " 步"
}

func traceLaneColor(c *ui.Context, step product.TraceStep) ui.Color {
	t := c.Theme()
	if step.Status == "failed" || step.Status == "cancelled" {
		return t.Danger
	}
	switch step.Kind {
	case product.TraceStepInput, product.TraceStepTool:
		return t.Accent
	case product.TraceStepModel, product.TraceStepExecutor:
		return t.Success
	case product.TraceStepChild:
		return t.Warning
	}
	return t.TextMuted
}

func (p *NativePage) traceDetailFormatted() bool {
	if !p.trace.detailFormattedSet {
		return true
	}
	return p.trace.detailFormatted
}

func (p *NativePage) traceDetailWrap() bool {
	if !p.trace.detailWrapSet {
		return true
	}
	return p.trace.detailWrap
}

func (p *NativePage) openTraceFind() {
	if p.trace.selected != "" {
		if p.trace.tab == "" || p.trace.tab == "overview" {
			p.trace.tab = "preview"
		}
		if ed := p.traceActiveCodeEditor(); ed != nil {
			if sel := strings.TrimSpace(ed.SelectedText()); sel != "" && len(sel) <= 120 && !strings.ContainsAny(sel, "\r\n") {
				p.trace.detailFindQuery = sel
				p.trace.detailFindIndex = 0
			}
		}
		p.trace.detailFindOpen, p.trace.detailFindFocus, p.trace.detailFindJump = true, true, true
		return
	}
	p.trace.queryFocus = true
}

func (p *NativePage) closeTraceDetailFind() {
	p.trace.detailFindOpen, p.trace.detailFindFocus, p.trace.detailFindQuery = false, false, ""
	p.trace.detailFindIndex, p.trace.detailFindTotal, p.trace.detailFindJump = 0, 0, false
}

func (p *NativePage) traceActiveCodeEditor() *editor.State {
	for _, entry := range p.trace.detailEditors {
		if entry != nil && entry.state != nil && entry.state.Focused() {
			return entry.state
		}
	}
	return nil
}

func (p *NativePage) triggerTraceDecode() {
	var src string
	if ed := p.traceActiveCodeEditor(); ed != nil {
		src = strings.TrimSpace(ed.SelectedText())
	}
	if src == "" {
		for _, entry := range p.trace.detailEditors {
			if entry != nil && entry.state != nil {
				if sel := strings.TrimSpace(entry.state.SelectedText()); sel != "" {
					src = sel
					break
				}
			}
		}
	}
	if src == "" {
		src = strings.TrimSpace(p.trace.detailActiveText)
	}
	p.trace.detailDecodeItems = decodeTextPayload(src)
	p.trace.detailDecodeIndex = 0
	p.trace.detailDecodeOpen = true
}

func (p *NativePage) buildWorkspaceTrace(c *ui.Context) {
	p.followTraceScroll()
	t := c.Theme()
	panel := ui.Column(c.Key("workspace-trace")).Label("Execution trace").Grow(1).MinHeight(0).FillWidth().Padding(10, 12).Gap(8).
		OnShortcut(ui.Cmd, ui.KeyF, p.openTraceFind).
		OnShortcut(ui.Ctrl, ui.KeyF, p.openTraceFind).
		OnShortcut(ui.Cmd|ui.Shift, ui.KeyD, p.triggerTraceDecode).
		OnShortcut(ui.Ctrl|ui.Shift, ui.KeyD, p.triggerTraceDecode)
	compact := panel.Bounds().W < 740
	panel.Children(func() {
		p.buildTraceToolbar(c)
		if p.trace.problem != "" {
			ui.Text(c, p.trace.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.Danger)
		}
		w := p.trace.window
		switch {
		case w != nil && w.Unsupported():
			ui.Text(c, "当前引擎未提供执行轨迹").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.TextMuted)
			return
		case w == nil && p.trace.problem != "":
			return
		case w == nil:
			ui.Text(c, "正在读取执行记录…").FontSize(workspaceFontBody).TextColor(t.TextMuted)
			return
		case len(p.trace.steps) == 0 && !w.MoreBefore():
			ui.Text(c, "这个会话还没有执行记录。").FontSize(workspaceFontBody).TextColor(t.TextMuted)
			return
		}
		p.buildTraceSearchResults(c)
		if p.trace.timelineOpen {
			p.buildTraceScale(c)
			p.buildTraceTimeline(c, panel.Bounds().W)
		}
		var split ui.Element
		if compact {
			split = ui.Column(c.Key("trace-stack"))
		} else {
			split = ui.Row(c.Key("trace-columns"))
		}
		split.Grow(1).MinHeight(0).FillWidth().Gap(8).AlignItems(ui.Stretch).Children(func() {
			ui.Column(c).Label("Trace steps").Basis(0).Grow(3).MinWidth(0).MinHeight(0).Gap(2).Children(func() {
				p.buildTraceSteps(c)
			})
			if p.trace.selected != "" {
				kit.Divider(c, !compact)
				ui.Column(c).Label("Trace step detail").Basis(0).Grow(3).MinWidth(0).MinHeight(0).Gap(6).Children(func() { p.buildTraceDetail(c) })
			}
		})
	})
}

func (p *NativePage) buildTraceToolbar(c *ui.Context) {
	t := c.Theme()
	if len(p.trace.target.Path) > 0 {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			kit.IconButton(c, icon.ChevronLeft, "Return to parent trace", kit.IconButtonProps{Key: "trace-parent", Tooltip: "返回父会话", OnClick: p.returnTraceParent})
			label := fmt.Sprintf("子 Agent 会话 · 第 %d 层", len(p.trace.target.Path))
			if p.subagentViewing() && len(p.trace.frames) == 0 {
				label = "子智能体执行记录"
			}
			ui.Text(c, label).FontSize(workspaceFontBody).TextColor(t.TextMuted).SingleLine().MinWidth(0)
		})
	} else {
		p.buildTraceBranchMenu(c)
	}
	ui.Row(c).Label("Trace toolbar").FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
		input := workspaceControlInput(c, "trace-query", &p.trace.query).Label("Trace literal search").Placeholder("搜索执行过程").Grow(1).MinWidth(0).OnChange(func() {
			if strings.TrimSpace(p.trace.query) == "" {
				p.clearTraceSearch()
			}
		}).OnSubmit(func() { p.searchTrace(false) })
		if p.trace.queryFocus {
			input.Focus()
			p.trace.queryFocus = false
		}
		p.workspaceControlAction(c, "trace-search", "", "search", "ghost", p.trace.searchBusy, func() { p.searchTrace(false) }, strings.TrimSpace(p.trace.query) == "").Label("Search trace").Tooltip("搜索")
		kit.IconButton(c, icon.Activity, "时间轴", kit.IconButtonProps{Key: "trace-show-timeline", Tooltip: "时间轴概览", OnClick: func() { p.trace.timelineOpen = !p.trace.timelineOpen }}).Expanded(p.trace.timelineOpen).AccessSelected(p.trace.timelineOpen)
	})
}

func (p *NativePage) buildTraceScale(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Label("Trace scale").Gap(2).Padding(2).Radius(8).Background(workspacePalette(c).subtle).Children(func() {
		for _, choice := range []struct {
			scale product.TraceScale
			text  string
		}{{product.TraceScaleDuration, "时长"}, {product.TraceScaleTurn, "轮次"}, {product.TraceScaleCall, "调用"}, {product.TraceScaleStep, "子调用"}} {
			selected := p.traceScale() == choice.scale
			button := ui.ButtonBase(c.Key("trace-scale-"+string(choice.scale))).Label("Trace scale "+choice.text).Selected(selected).Height(24).Padding(0, 8).Radius(6).TextColor(t.TextMuted).FocusRing(false)
			if selected {
				button.Background(t.Surface).TextColor(t.Text)
			}
			scale := choice.scale
			button.OnClick(func() { p.setTraceScale(scale) }).Children(func() { ui.Text(c, choice.text).FontSize(workspaceFontBody).LineHeight(1.5).SingleLine() })
		}
	})
}

func (p *NativePage) buildTraceBranchMenu(c *ui.Context) {
	label := "主会话"
	var choices []hub.Branch
	for _, branch := range p.detail.Branches {
		if branch.SessionID == p.selected && branch.NativeSessionID != "" {
			choices = append(choices, branch)
		}
		if branch.ID == p.trace.target.BranchID {
			label = "分支 · " + branch.Target.EngineID
		}
	}
	if len(choices) < 2 {
		return
	}
	workspaceControlIconButton(c, "trace-branch", label, "git-branch", "").Label("Trace branch").Menu(func(m *ui.Menu) {
		for _, branch := range choices {
			if m.Item(branch.Target.EngineID + " · " + branch.ID).Chosen() {
				p.trace.frames = nil
				p.openTrace(product.TraceTarget{SessionID: p.selected, BranchID: branch.ID}, 0, product.TraceHint{})
			}
		}
	})
}

func (p *NativePage) buildTraceSearchResults(c *ui.Context) {
	if p.trace.searchQuery == "" {
		return
	}
	t := c.Theme()
	ui.Column(c).Label("Trace search results").FillWidth().Gap(4).Children(func() {
		status := fmt.Sprintf("“%s” 的匹配：%d 条", p.trace.searchQuery, len(p.trace.searchHits))
		if p.trace.searchBusy {
			status += "，正在搜索…"
		}
		ui.Row(c).FillWidth().Gap(4).AlignItems(ui.Center).Children(func() {
			ui.Text(c, status).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().MinWidth(0).Grow(1)
			kit.IconButton(c, icon.Close, "Close trace search results", kit.IconButtonProps{Key: "trace-search-close", Tooltip: "关闭搜索结果", OnClick: p.clearTraceSearch})
		})
		ui.Scroll(c).FillWidth().MaxHeight(84).Children(func() {
			for _, hit := range p.trace.searchHits {
				hit := hit
				ui.ButtonBase(c.Key("trace-hit-"+strconv.FormatUint(hit.Sequence, 10))).Label("Trace hit "+strconv.FormatUint(hit.Sequence, 10)).
					FillWidth().Height(26).Padding(0, 8).Radius(6).AlignItems(ui.Center).Justify(ui.Start).TextColor(t.Text).
					OnClick(func() { p.jumpTraceHit(hit) }).Children(func() {
					ui.Text(c, fmt.Sprintf("#%d · %s · %s", hit.Sequence, hit.Type, hit.Summary)).FontSize(workspaceFontCaption).SingleLine().MinWidth(0)
				})
			}
		})
		if p.trace.search.HasMore {
			p.workspaceControlAction(c, "trace-search-more", "更多匹配", "", "ghost", p.trace.searchBusy, func() { p.searchTrace(true) }).Label("Continue trace search")
		}
	})
}

func (p *NativePage) buildTraceTimeline(c *ui.Context, panelWidth float32) {
	t := c.Theme()
	steps, layout := p.trace.steps, p.trace.layout
	lanes := []chart.Tick{{At: 5.0 / 6, Label: "输入"}, {At: 0.5, Label: "模型"}, {At: 1.0 / 6, Label: "工具"}}
	if p.trace.window.External() {
		lanes[1].Label = "执行"
	}
	// Reserve space for lane labels and the final centered tick. Use elapsed
	// intervals from zero so that long clock labels never crowd a docked panel.
	divisions := 2
	for divisions < 8 && panelWidth-80 >= float32(divisions*2)*76 {
		divisions *= 2
	}
	var bottom []chart.Tick
	if p.traceScale() == product.TraceScaleDuration {
		if span := layout.To.Sub(layout.From); span > 0 {
			for i := 0; i <= divisions; i++ {
				fraction := float32(i) / float32(divisions)
				elapsed := span / time.Duration(divisions) * time.Duration(i)
				if i == divisions {
					elapsed = span
				}
				bottom = append(bottom, chart.Tick{At: fraction, Label: traceElapsedLabel(elapsed)})
			}
		}
	} else {
		every := max(1, (len(layout.Groups)+divisions-1)/divisions)
		for i, group := range layout.Groups {
			if i%every == 0 {
				bottom = append(bottom, chart.Tick{At: (group.X0 + group.X1) / 2, Label: group.Label})
			}
		}
	}
	label := func(side chart.Side, tick chart.Tick) {
		ui.Text(c, tick.Label).FontSize(workspaceFontCaption).TextColor(t.TextMuted).NoWrap()
	}
	selected := p.trace.selected
	chart.Plot(c, chart.Axes{Left: lanes, Bottom: bottom, Label: label}, func(area ui.Element) {
		area.Label("Trace timeline").Background(workspacePalette(c).subtle).Radius(8)
		bars := layout.Bars
		colors := make([]ui.Color, len(bars))
		marked := -1
		for i, bar := range bars {
			colors[i] = traceLaneColor(c, steps[bar.Step])
			if steps[bar.Step].ID == selected {
				marked = i
			}
		}
		tracks := packTraceTracks(bars)
		hit := ui.ButtonBase(c.Key("trace-timeline-hit")).Label("Select trace step on timeline").Absolute().Left(0).Top(0).Right(0).Bottom(0).
			Background(ui.Transparent).FocusRing(false)
		x, y, over := hit.PointerPosition()
		hover := -1
		if over {
			hover = tracks.hit(bars, hit.Bounds(), x, y, marked)
		}
		if hover >= 0 {
			step := steps[bars[hover].Step]
			_, hint := traceWaterfallInfo(step, layout.From)
			hit.Tooltip(hint).OnClick(func() {
				p.trace.tab = "overview"
				p.selectTraceStep(step.ID)
				p.revealTraceStep(step.ID)
			})
		}
		border, accent := t.Border, t.Text
		area.Draw(func(painter *ui.Painter, r ui.Rect) {
			for lane := 1; lane < 3; lane++ {
				y := r.Y + float32(lane)*r.H/3
				painter.Line(r.X, y, r.X+r.W, y, 1, border)
			}
			for i, bar := range bars {
				box := tracks.rect(r, i, bar)
				if steps[bar.Step].Open {
					painter.Stroke(box, colors[i], 2, 1.5)
				} else {
					painter.Fill(box, colors[i], 2)
				}
			}
			for _, i := range []int{marked, hover} {
				if i >= 0 {
					box := tracks.rect(r, i, bars[i])
					painter.Stroke(ui.Rect{X: box.X - 1, Y: box.Y - 1, W: box.W + 2, H: box.H + 2}, accent, 3, 1.5)
				}
			}
		})
	}).Height(112).Gap(6).FillWidth().PaddingEnd(24)
}

func traceStepPresentation(step product.TraceStep) (string, icon.Name) {
	switch step.Kind {
	case product.TraceStepInput:
		return "用户消息", icon.User
	case product.TraceStepTool:
		return "调用 " + step.Name, icon.Terminal
	case product.TraceStepChild:
		return "子智能体任务", icon.Users
	case product.TraceStepExecutor:
		return step.Name, icon.Agent
	case product.TraceStepEvent:
		return step.Name, icon.Activity
	case product.TraceStepModel:
		if _, ok := step.Record("message"); ok && step.Summary != "模型调用" && step.Summary != "" {
			return "模型回复", icon.Agent
		}
		return "模型调用", icon.Agent
	default:
		return traceKindLabel(step.Kind), icon.Activity
	}
}

func (p *NativePage) buildTraceDetail(c *ui.Context) {
	step, ok := p.traceSelectedStep()
	if !ok {
		return
	}
	ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
		title, _ := traceStepPresentation(step)
		kit.Text(c, title, kit.TextProps{Strong: true, SingleLine: true}).Grow(1).MinWidth(0).Tooltip(title)
		kit.Text(c, traceStepTitle(step), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).MinWidth(0)
		kit.IconButton(c, icon.Close, "Close trace detail", kit.IconButtonProps{Key: "trace-detail-close", Tooltip: "关闭详情", OnClick: p.clearTraceSelection})
	})
	ui.Row(c).Label("Trace detail tabs").FillWidth().Wrap().Gap(4).Children(func() {
		for _, tab := range []struct{ key, text string }{{"overview", "概述"}, {"request", "请求"}, {"preview", "预览"}, {"raw", "原始内容"}} {
			if tab.key == "request" && step.Kind != product.TraceStepModel {
				continue
			}
			selected := p.trace.tab == tab.key
			key := tab.key
			button := workspaceControlButton(c, "trace-tab-"+key, tab.text, "ghost").Label("Trace detail "+tab.text).Padding(0, 8).Height(28).Selected(selected)
			if selected {
				button.Background(workspacePalette(c).selection).TextColor(c.Theme().Text)
			}
			button.OnClick(func() {
				p.trace.tab = key
				if key == "raw" && p.trace.rawURI == "" && len(step.Records) > 0 {
					p.readTraceRaw(step.Records[0].Sequence, traceRawOpen)
				}
			})
		}
	})
	if p.trace.tab == "preview" || p.trace.tab == "raw" {
		p.buildTraceCodeUtilityBar(c)
	}
	if p.trace.detailFindOpen {
		buildCodeFindBar(c, codeFindBarProps{
			Key:           "trace-detail-find",
			InputLabel:    "Find in trace detail",
			Placeholder:   "在当前诊断详情中查找",
			CloseLabel:    "Close trace detail find",
			Query:         &p.trace.detailFindQuery,
			Focus:         &p.trace.detailFindFocus,
			CaseSensitive: &p.trace.detailFindCase,
			Index:         p.trace.detailFindIndex,
			Total:         p.trace.detailFindTotal,
			OnChange: func() {
				p.trace.detailFindIndex = 0
				p.trace.detailFindJump = true
			},
			OnStep: func(delta int) {
				if p.trace.detailFindTotal <= 0 {
					return
				}
				p.trace.detailFindIndex = (p.trace.detailFindIndex + delta + p.trace.detailFindTotal) % p.trace.detailFindTotal
				p.trace.detailFindJump = true
			},
			OnClose: p.closeTraceDetailFind,
		})
	}
	p.trace.detailActiveText = ""
	content := ui.Scroll(c).Label("Trace detail content").Grow(1).MinHeight(0).FillWidth().Gap(8)
	content.Children(func() {
		switch p.trace.tab {
		case "request":
			p.buildTraceRequest(c, step)
		case "preview":
			p.buildTracePreview(c, step)
		case "raw":
			p.buildTraceRaw(c, step)
		default:
			p.buildTraceOverview(c, step, content.Bounds().W < 350)
		}
	})
	if p.trace.detailDecodeOpen {
		p.buildCodeDecodeDrawer(c, "trace-decode-drawer", p.trace.detailDecodeItems, &p.trace.detailDecodeIndex, &p.trace.detailDecodeEditor, &p.trace.detailDecodeText, func() {
			p.trace.detailDecodeOpen = false
		})
	}
	if p.trace.tab == "raw" && p.trace.rawText != "" {
		p.buildTraceRawPaging(c)
	}
}

func (p *NativePage) buildTraceCodeUtilityBar(c *ui.Context) {
	t := c.Theme()
	formatted := p.traceDetailFormatted()
	wrap := p.traceDetailWrap()
	ui.Row(c.Key("trace-code-actions")).Label("Trace code actions").FillWidth().Gap(4).AlignItems(ui.Center).Wrap().Children(func() {
		pill := func(key, label, tip string, active bool, onClick func()) {
			btn := ui.ButtonBase(c.Key(key)).Label(label).Tooltip(tip).Height(22).Padding(0, 7).Radius(6).Selected(active).OnClick(onClick)
			if active {
				btn.Background(workspacePalette(c).selection)
			} else if btn.Hovered() {
				btn.Background(t.SurfaceHover)
			}
			btn.Children(func() {
				fg := t.TextMuted
				if active {
					fg = t.Accent
				}
				ui.Text(c, label).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
			})
		}
		pill("trace-act-find", "查找", "在当前详情中查找  ⌘F", p.trace.detailFindOpen, func() {
			if p.trace.detailFindOpen {
				p.closeTraceDetailFind()
			} else {
				p.openTraceFind()
			}
		})
		pill("trace-act-format", "格式化", "格式化 JSON / XML / SQL / 代码", formatted, func() {
			p.trace.detailFormattedSet = true
			p.trace.detailFormatted = !formatted
		})
		pill("trace-act-decode", "解码", "解码 JWT / Base64 / URL / Unicode / 转义 JSON  ⌘⇧D", p.trace.detailDecodeOpen, func() {
			if p.trace.detailDecodeOpen {
				p.trace.detailDecodeOpen = false
			} else {
				p.triggerTraceDecode()
			}
		})
		pill("trace-act-wrap", "换行", "切换自动换行", wrap, func() {
			p.trace.detailWrapSet = true
			p.trace.detailWrap = !wrap
		})
		ui.Spacer(c)
		pill("trace-act-copy", "复制", "复制当前内容", false, func() {
			if p.trace.detailActiveText != "" {
				c.WriteClipboard(p.trace.detailActiveText)
				c.Toast("已复制内容")
			}
		})
	})
}

// buildTraceCodeBlock renders a syntax-highlighted, foldable, searchable,
// formattable read-only code block inside Trace Preview or Raw views.
func (p *NativePage) buildTraceCodeBlock(c *ui.Context, blockKey, rawText string, matchOffset *int) {
	display := rawText
	lang := detectCodeLanguageFromContent(rawText)
	if p.traceDetailFormatted() {
		if formatted, fmtLang, changed := formatCodeText("", rawText); changed {
			display = formatted
			if fmtLang != "" {
				lang = fmtLang
			}
		}
	}
	if p.trace.detailActiveText == "" {
		p.trace.detailActiveText = display
	} else {
		p.trace.detailActiveText += "\n\n" + display
	}
	if p.trace.detailEditors == nil {
		p.trace.detailEditors = map[string]*traceCodeEditor{}
	}
	entry := p.trace.detailEditors[blockKey]
	if entry == nil || entry.text != display || entry.lang != lang {
		buf := editor.NewBuffer(display)
		if lang != "" {
			if l := editor.LanguageNamed(lang); l != nil {
				buf.SetLanguage(l)
			}
		} else if l := workspaceSourceLanguage("", display); l != nil {
			buf.SetLanguage(l)
		}
		label := "Trace code " + blockKey
		if brief := strings.TrimSpace(excerpt(display, 240)); brief != "" {
			label += " " + brief
		}
		entry = &traceCodeEditor{
			state: &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				FitContent:      true,
				SoftWrap:        p.traceDetailWrap(),
				LineNumbers:     editor.LineNumbersOn,
				NoFolding:       false,
				NoActiveLine:    true,
				NoScrollPastEnd: true,
				Label:           label,
			},
			text: display,
			lang: lang,
		}
		p.trace.detailEditors[blockKey] = entry
	}
	entry.state.SoftWrap = p.traceDetailWrap()
	entry.state.OnInput = func(ev ui.InputEvent) bool {
		if ev.Kind != ui.InputKeyDown {
			return false
		}
		if (ev.Mods == ui.Cmd || ev.Mods == ui.Ctrl) && ev.Key == ui.KeyF {
			p.openTraceFind()
			return true
		}
		if (ev.Mods == ui.Cmd|ui.Shift || ev.Mods == ui.Ctrl|ui.Shift) && ev.Key == ui.KeyD {
			p.triggerTraceDecode()
			return true
		}
		return false
	}
	style := *p.codeStyle(c)
	style.Background = workspacePalette(c).subtle
	entry.state.Theme = &style
	entry.state.Font = ui.Font{Family: workspaceCodeFont, Size: c.Theme().FontSize}
	entry.state.LineHeight = theme.LineReading
	entry.state.ContextMenu = func(m *ui.Menu) {
		if m.Item("在详情中查找… (⌘F)").Chosen() {
			p.openTraceFind()
		}
		if m.Item("解码选中 / 内容 (⌘⇧D)").Chosen() {
			p.triggerTraceDecode()
		}
		if m.Item("复制这段内容").Chosen() {
			c.WriteClipboard(display)
			c.Toast("已复制内容")
		}
	}

	var bgs []editor.TextBackground
	if p.trace.detailFindOpen && p.trace.detailFindQuery != "" {
		_, found := findCodeMatches(display, p.trace.detailFindQuery, p.trace.detailFindCase, 256)
		base := *matchOffset
		*matchOffset += len(found)
		localActive := -1
		if p.trace.detailFindIndex >= base && p.trace.detailFindIndex < base+len(found) {
			localActive = p.trace.detailFindIndex - base
		}
		bgs = buildCodeMatchHighlights(c, found, localActive)
		if p.trace.detailFindJump && localActive >= 0 {
			if line := found[localActive].Line; line > 0 {
				entry.state.ScrollTo(line - 1)
			}
			p.trace.detailFindJump = false
		}
	}
	entry.state.TextBackgrounds = bgs
	ui.Box(c.Key("trace-code-box-"+blockKey)).FillWidth().Radius(8).Background(workspacePalette(c).subtle).Padding(4, 6).Children(func() {
		editor.View(c.Key("trace-code-ed-"+blockKey), entry.state).FillWidth()
	})
}

func traceField(c *ui.Context, name, value string) ui.Element {
	return ui.Row(c).Label("Trace field " + name).FillWidth().Gap(12).AlignItems(ui.Start).Children(func() {
		ui.Text(c, name).Width(72).Shrink(0).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
		ui.Text(c, value).Grow(1).MinWidth(0).FontSize(workspaceFontBody).LineHeight(1.5).Wrap().Selectable()
	})
}

func traceTimingField(c *ui.Context, name, short, full string, approximate bool) {
	if approximate {
		short = "约 " + short
		full += "（根据记录提交时间估算）"
	}
	row := traceField(c, name, short)
	if full != short {
		row.Tooltip(full)
	}
}

func (p *NativePage) buildTraceOverview(c *ui.Context, step product.TraceStep, compact bool) {
	detail := p.trace.detail
	busy := p.trace.detailBusy || detail.StepID != step.ID
	if !busy && detail.Error != "" {
		kit.Text(c, detail.Error, kit.TextProps{Tone: kit.ToneDanger, Reading: true}).Selectable()
	}
	if !busy && step.Kind == product.TraceStepTool && detail.Result != "" {
		kit.Text(c, "工具返回", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		kit.Text(c, excerpt(detail.Result, 420), kit.TextProps{Reading: true}).Selectable()
	}
	if !busy && detail.Message != "" {
		kit.Text(c, excerpt(detail.Message, 420), kit.TextProps{Reading: true}).Selectable()
	}
	if step.Status != "" {
		traceField(c, "状态", traceStatusLabel(step.Status))
	}
	clock := func(label string, at time.Time) {
		if at.IsZero() {
			traceField(c, label, "—")
			return
		}
		short := traceClock(at)
		if compact {
			short = at.Local().Format("15:04:05.000")
		}
		traceTimingField(c, label, short, traceClock(at), step.Approximate)
	}
	clock("开始", step.Start)
	if step.Open {
		traceField(c, "结束", "尚未结束")
	} else {
		clock("结束", step.End)
	}
	if d := traceDuration(step.Duration()); d != "" {
		traceTimingField(c, "耗时", d, d, step.Approximate)
	}
	if step.Kind == product.TraceStepModel || step.Kind == product.TraceStepExecutor {
		usage := "—"
		if busy {
			usage = "读取中…"
		} else if detail.Usage != nil {
			usage = fmt.Sprintf("输入 %d · 输出 %d", detail.Usage.InputTokens, detail.Usage.OutputTokens)
			if detail.Usage.CachedInputTokens != nil {
				usage += fmt.Sprintf(" · 缓存命中 %d", *detail.Usage.CachedInputTokens)
			}
		}
		traceField(c, "token 用量", usage)
	}
	if step.Kind == product.TraceStepTool {
		arguments := detail.Arguments
		if busy {
			arguments = "读取中…"
		}
		traceField(c, "参数摘要", excerpt(arguments, 240))
	}
	if step.Kind == product.TraceStepChild {
		child := detail.ChildID
		if busy {
			child = "读取中…"
		}
		traceField(c, "子会话", child)
		workspaceControlIconButton(c, "trace-enter-child", "进入子会话", "users-round", "", len(p.trace.target.Path) >= 8).Label("Enter child trace").OnClick(func() { p.enterTraceChild(step) })
	}
}

func (p *NativePage) buildTracePreview(c *ui.Context, step product.TraceStep) {
	t := c.Theme()
	detail := p.trace.detail
	if p.trace.detailBusy || detail.StepID != step.ID {
		ui.Text(c, "正在读取正文…").FontSize(workspaceFontBody).TextColor(t.TextMuted)
		return
	}
	options := p.trace.markdown
	if options == nil {
		options = &markdown.Options{}
	}
	matchCount := 0
	section := func(key, title, body string, rendered bool) {
		if body == "" {
			return
		}
		ui.Text(c, title).FontSize(workspaceFontCaption).FontWeight(600).TextColor(t.TextMuted)
		if rendered && !p.trace.detailFindOpen {
			if p.trace.detailActiveText == "" {
				p.trace.detailActiveText = body
			} else {
				p.trace.detailActiveText += "\n\n" + body
			}
			markdown.View(c, body, options)
			return
		}
		// Render structured/code payloads (JSON/XML/SQL/Go/etc.) or active search
		// in syntax-highlighted foldable editor; keep short plain prose selectable.
		if detectCodeLanguageFromContent(body) != "" || p.trace.detailFindOpen || key == "arguments" {
			p.buildTraceCodeBlock(c, step.ID+"-"+key, body, &matchCount)
			return
		}
		if p.trace.detailActiveText == "" {
			p.trace.detailActiveText = body
		} else {
			p.trace.detailActiveText += "\n\n" + body
		}
		ui.Text(c, body).FontSize(workspaceFontBody).LineHeight(1.5).Wrap().Selectable()
	}
	switch step.Kind {
	case product.TraceStepTool:
		section("arguments", "参数", detail.Arguments, false)
		section("result", "结果", detail.Result, false)
	default:
		section("arguments", "参数", detail.Arguments, false)
		section("message", "正文", detail.Message, true)
	}
	section("error", "错误", detail.Error, false)
	p.trace.detailFindTotal = matchCount
	if matchCount > 0 && (p.trace.detailFindIndex < 0 || p.trace.detailFindIndex >= matchCount) {
		p.trace.detailFindIndex = 0
	}
	if detail.Truncated {
		ui.Text(c, "预览已截断").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
	}
	if detail.Message == "" && detail.Arguments == "" && detail.Result == "" && detail.Error == "" {
		ui.Text(c, "这一步没有可读正文。").FontSize(workspaceFontBody).TextColor(t.TextMuted)
	}
}

func (p *NativePage) buildTraceRaw(c *ui.Context, step product.TraceStep) {
	ui.Row(c).Label("Trace raw records").Gap(4).Wrap().Children(func() {
		// Several records can share a role (llm_* audit records), so each
		// button names and reads its record by sequence.
		for _, record := range step.Records {
			sequence := record.Sequence
			kind := "ghost"
			if p.trace.rawSeq == sequence {
				kind = ""
			}
			name := record.Role
			if record.Role == "related" && record.Type != "" {
				name = record.Type
			}
			workspaceControlButton(c, "trace-raw-"+strconv.FormatUint(sequence, 10), fmt.Sprintf("#%d %s", sequence, name), kind).
				Label(fmt.Sprintf("Trace raw #%d", sequence)).OnClick(func() { p.readTraceRaw(sequence, traceRawOpen) })
		}
	})
	text := p.trace.rawText
	if text == "" && p.trace.rawBusy {
		ui.Text(c, "读取中…").FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
		return
	}
	display := inspectorDisplayText(text, p.trace.rawStart == 0 && !p.trace.rawMore)
	matchCount := 0
	p.buildTraceCodeBlock(c, fmt.Sprintf("raw-%d-%d", p.trace.rawSeq, p.trace.rawStart), display, &matchCount)
	p.trace.detailFindTotal = matchCount
	if matchCount > 0 && (p.trace.detailFindIndex < 0 || p.trace.detailFindIndex >= matchCount) {
		p.trace.detailFindIndex = 0
	}
}

func (p *NativePage) buildTraceRawPaging(c *ui.Context) {
	t := c.Theme()
	ui.Row(c).Label("Trace raw paging").FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
		sequence, busy := p.trace.rawSeq, p.trace.rawBusy
		if len(p.trace.rawStarts) > 0 {
			p.workspaceControlAction(c, "trace-raw-previous", "上一段", "", "ghost", busy, func() { p.readTraceRaw(sequence, traceRawPrevious) }).Label("Previous raw segment")
		}
		if p.trace.rawMore {
			if len(p.trace.rawText) < p.traceRawLimit() {
				p.workspaceControlAction(c, "trace-raw-more", "加载更多", "", "", busy, func() { p.readTraceRaw(sequence, traceRawMore) }).Label("Load more raw record")
			} else {
				p.workspaceControlAction(c, "trace-raw-next", "下一段", "", "", busy, func() { p.readTraceRaw(sequence, traceRawNext) }).Label("Next raw segment")
			}
		}
		if p.trace.rawTotal > 0 {
			end := p.trace.rawNext
			if end <= p.trace.rawStart {
				end = p.trace.rawStart + int64(len(p.trace.rawText))
			}
			ui.Text(c, fmt.Sprintf("第 %d–%d 字节，共 %d 字节", p.trace.rawStart+1, end, p.trace.rawTotal)).
				FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
		}
	})
}
