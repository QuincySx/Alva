package product

import (
	"context"
	"errors"
	"path"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// TranscriptFile is a display-only snapshot. It carries no read grant,
// source path or content, even after the original attachment has expired.
type TranscriptFile struct {
	Name  string
	Kind  hub.MediaKind
	Bytes int64
}

// BlockKind is the presentation type of one content block. Interfaces render
// by kind, never by tool or engine name.
type BlockKind string

const (
	BlockKindUser      BlockKind = "user"
	BlockKindReply     BlockKind = "reply"
	BlockKindReasoning BlockKind = "reasoning"
	BlockKindContent   BlockKind = "content"
	BlockKindTool      BlockKind = "tool"
	// BlockKindInteraction is an approval or question; see InteractionView.
	BlockKindInteraction BlockKind = "interaction"
	BlockKindActivity    BlockKind = "activity"
	BlockKindStatus      BlockKind = "status"
	BlockKindTimeline    BlockKind = "timeline"
)

// BlockStatus uses the engine outcome spellings plus running.
type BlockStatus string

const (
	BlockStatusRunning     BlockStatus = "running"
	BlockStatusCompleted   BlockStatus = "completed"
	BlockStatusFailed      BlockStatus = "failed"
	BlockStatusCancelled   BlockStatus = "cancelled"
	BlockStatusInterrupted BlockStatus = "interrupted"
	BlockStatusWaiting     BlockStatus = "waiting"
)

// BlockNameSavepointSkipped names the status block of a Turn that ran without
// a savepoint; its Text is the reason (TurnChangesSkippedNotice).
const BlockNameSavepointSkipped = "savepoint_skipped"

// Block is one item of the Message Stream projected from committed history.
//
// ID is stable across pages: attemptID+"/"+event ID, turnID+"/input",
// attemptID+"/activity/"+activity ID, attemptID+"/permission/" or
// "/question/"+request ID, attemptID+"/usage", or a sequence-qualified
// status/timeline ID. Name is the tool, content-block kind, activity or
// timeline kind; status blocks name their source: "error", "retry",
// "settlement", "usage", "context", "notice" or BlockNameSavepointSkipped; a
// Stop's own cancellation error has no block. Truncated marks
// Text as a bounded prefix that Ref, when set, reaches in full. Ref is the final
// event's native reference (for a tool, its latest event's). NativeSessionID
// attributes authorship: a tool keeps its call's native owner, other blocks
// carry their attempt's unambiguous committed origin. HandoffID names the saved
// handoff snapshot a timeline block refers to.
type Block struct {
	// DeniedByUser is a local presentation fact. The engine failure and
	// its original result remain unchanged for diagnostics.
	DeniedByUser    bool
	ID              string
	Kind            BlockKind
	SessionID       string
	TurnID          string
	AttemptID       string
	Turn            uint64 // HistoryEntry.TurnSequence; 0 when unknown
	Phase           engine.MessagePhase
	AttemptStatus   BlockStatus
	Status          BlockStatus
	Name            string
	Text            string
	Truncated       bool
	Ref             *engine.Reference
	NativeSessionID string
	HandoffID       string
	TargetBranchID  string // Destination of a product branch switch or handoff.
	// History is the latest committed product history sequence folded into
	// the block, the position a trace jump binds its Turn evidence to.
	History uint64
	// Tool is a tool block's presentation, derived once from its events
	// (nil for other kinds). The value is shared and never mutated.
	Tool *ToolView
	// Interaction is an approval or question block's presentation (nil for
	// other kinds). The value is shared and never mutated.
	Interaction *InteractionView
	// Usage is the token usage its attempt reported, on the attempt's usage
	// status block (nil for other blocks).
	Usage *engine.Usage
	// Context is the compaction outcome on a "context" status block (nil for
	// other blocks). The value is shared and never mutated.
	Context *engine.ContextCompaction
	// Failure classifies an "error" or "fallback_notice" block (auth, rate
	// limit, startup...); empty for other blocks.
	Failure engine.FailureKind
	// Rich marks a user block whose Turn carried files or Skills: it cannot be
	// edited, regenerated or queued.
	Rich  bool
	Files []TranscriptFile
	// Span is a tool call as committed: the commit times of its start and end
	// events (zero for an edge outside the window, a call still running, or
	// one whose end only said it yielded into a durable wait).
	Span TimeSpan
	// AttemptSpan is the block's attempt as committed: from the entry that
	// began it (the Turn's input, an automatic fallback or a wait
	// continuation) to its Completed event; zero edges are outside the window
	// or have not happened.
	AttemptSpan TimeSpan
}

// TimeSpan is a committed interval in Unix milliseconds, the product
// history's commit times. A zero edge is unknown: outside the window, not yet
// committed, or missing from an old record.
type TimeSpan struct{ Start, End int64 }

// Duration is End−Start when both edges are known and in order.
func (s TimeSpan) Duration() (time.Duration, bool) {
	if s.Start <= 0 || s.End <= 0 || s.End < s.Start {
		return 0, false
	}
	return time.Duration(s.End-s.Start) * time.Millisecond, true
}

// TranscriptStore is the only history capability the Message Stream needs.
type TranscriptStore interface {
	History(ctx context.Context, id string, after uint64, limit int) ([]hub.HistoryEntry, error)
	HistoryBefore(ctx context.Context, id string, before uint64, limit int) ([]hub.HistoryEntry, error)
}

// TranscriptService pages committed history for a TranscriptWindow. It owns no
// window state and widens no other HubService responsibility.
type TranscriptService struct{ Store TranscriptStore }

// TranscriptChunk carries one contiguous run of committed history. Its entries
// stay private: callers can only hand it to a TranscriptWindow.
type TranscriptChunk struct {
	entries     []hub.HistoryEntry
	First, Last uint64
	// More reports that history may continue past this chunk in the direction
	// it was read: earlier for Tail/Older, later for Newer.
	More bool
	// MoreAfter is set only by Around: history continues after the chunk too.
	MoreAfter bool
}

const (
	transcriptPage          = 128
	transcriptBackwardPages = 16
	transcriptForwardPages  = 8
	transcriptVisibleBlocks = 32
)

// Tail reads the newest history until it holds enough user/reply/tool blocks.
func (s *TranscriptService) Tail(ctx context.Context, sessionID string) (TranscriptChunk, error) {
	return s.backward(ctx, sessionID, 0)
}

// Older reads history strictly before the given committed sequence.
func (s *TranscriptService) Older(ctx context.Context, sessionID string, before uint64) (TranscriptChunk, error) {
	if before == 0 {
		// Zero means "no bound" to the store; an empty window has nothing older.
		return TranscriptChunk{}, nil
	}
	return s.backward(ctx, sessionID, before)
}

// Newer reads history strictly after the given committed sequence.
func (s *TranscriptService) Newer(ctx context.Context, sessionID string, after uint64) (TranscriptChunk, error) {
	if s == nil || s.Store == nil {
		return TranscriptChunk{}, errors.New("transcript history is unavailable")
	}
	var chunk TranscriptChunk
	for page := 0; page < transcriptForwardPages; page++ {
		entries, err := s.Store.History(ctx, sessionID, after, transcriptPage)
		if err != nil {
			return TranscriptChunk{}, err
		}
		chunk.entries = append(chunk.entries, entries...)
		chunk.More = len(entries) == transcriptPage
		if !chunk.More {
			break
		}
		after = entries[len(entries)-1].Sequence
	}
	chunk.bounds()
	return chunk, nil
}

// Around reads the history on both sides of a committed sequence, the chunk a
// link into a conversation opens (a fork's "view the conversation before the
// fork"). The window then shows More earlier and, when MoreAfter, later
// history, exactly as after paging.
func (s *TranscriptService) Around(ctx context.Context, sessionID string, sequence uint64) (TranscriptChunk, error) {
	if sequence == 0 {
		return s.Tail(ctx, sessionID)
	}
	chunk, err := s.backward(ctx, sessionID, sequence+1)
	if err != nil {
		return TranscriptChunk{}, err
	}
	entries, err := s.Store.History(ctx, sessionID, sequence, transcriptPage)
	if err != nil {
		return TranscriptChunk{}, err
	}
	chunk.entries = append(chunk.entries, entries...)
	chunk.MoreAfter = len(entries) == transcriptPage
	chunk.bounds()
	return chunk, nil
}

func (s *TranscriptService) backward(ctx context.Context, sessionID string, before uint64) (TranscriptChunk, error) {
	if s == nil || s.Store == nil {
		return TranscriptChunk{}, errors.New("transcript history is unavailable")
	}
	var pages [][]hub.HistoryEntry
	visible := map[string]bool{}
	more := false
	for page := 0; page < transcriptBackwardPages; page++ {
		entries, err := s.Store.HistoryBefore(ctx, sessionID, before, transcriptPage)
		if err != nil {
			return TranscriptChunk{}, err
		}
		pages = append(pages, entries)
		for _, entry := range entries {
			if id := visibleBlockID(entry); id != "" {
				visible[id] = true
			}
		}
		more = len(entries) == transcriptPage
		if !more || len(visible) >= transcriptVisibleBlocks {
			break
		}
		before = entries[0].Sequence
	}
	var chunk TranscriptChunk
	for i := len(pages) - 1; i >= 0; i-- {
		chunk.entries = append(chunk.entries, pages[i]...)
	}
	chunk.More = more
	chunk.bounds()
	return chunk, nil
}

func (c *TranscriptChunk) bounds() {
	if len(c.entries) != 0 {
		c.First, c.Last = c.entries[0].Sequence, c.entries[len(c.entries)-1].Sequence
	}
}

// visibleBlockID identifies user, reply and tool blocks, the ones a reader
// counts as messages when deciding whether a page shows enough conversation.
func visibleBlockID(entry hub.HistoryEntry) string {
	if entry.Input != "" {
		return entry.TurnID + "/input"
	}
	if entry.Timeline != nil {
		return ""
	}
	switch entry.Event.Kind {
	case engine.MessageDelta, engine.Message, engine.ToolStart, engine.ToolEnd:
		return entry.AttemptID + "/" + entry.Event.ID
	case engine.InputDelivered:
		return entry.AttemptID + "/interject/" + entry.Event.ID
	}
	return ""
}

// blockState is a Block plus the projection facts the window needs: whether
// its text is final and the committed sequence span folded into it.
type blockState struct {
	Block
	deniedToolID string
	final        bool
	first, last  uint64
	// requested says an interaction block folded its request event;
	// resolution keeps a lone resolved event's facts until a page edge merge
	// brings the request it settles.
	requested  bool
	resolution *engine.InteractionResolution
}

// blockOrigin is an attempt's native identity from committed events only.
type blockOrigin struct {
	sessionID, nativeID string
	ambiguous           bool
}

// projection folds history entries, in order, into blocks. It is the moved
// desktop Transcript.project logic, made incremental and keyed by block ID.
type projection struct {
	blocks      []blockState
	index       map[string]int
	origins     map[string]blockOrigin
	outcomes    map[string]BlockStatus
	first, last uint64
	// yielded maps a tool block that yielded into a durable wait to that
	// wait; settled lists each Turn's continue/abandon facts. A Turn can wait,
	// continue and wait again, so each call is settled on its own.
	yielded map[string]yield
	settled map[string][]settlement
	// context is the newest measured context usage folded so far; a later
	// attempt that completed without one makes it stale (decided, nil).
	context contextFact
	// fellBack maps a Turn to the committed sequence of its automatic
	// fallback: failed attempts of that Turn before it were rescued, so their
	// error is a grey notice rather than a failure.
	fellBack map[string]uint64
	// spans holds each attempt's committed start and Completed times.
	spans map[string]TimeSpan
}

// contextFact is the latest context measurement and where it came from.
type contextFact struct {
	usage    *engine.ContextUsage
	sequence uint64
	attempt  string
	decided  bool
}

// yield is one call's durable wait: its Turn and the committed sequence of
// the waiting completion that named it.
type yield struct {
	turn     string
	sequence uint64
}

// settlement is a product timeline fact that continued or abandoned a Turn's
// pending wait, at its committed sequence.
type settlement struct {
	sequence uint64
	status   BlockStatus
}

func newProjection() *projection {
	return &projection{index: map[string]int{}, origins: map[string]blockOrigin{}, outcomes: map[string]BlockStatus{}, yielded: map[string]yield{}, settled: map[string][]settlement{}, spans: map[string]TimeSpan{}}
}

// beginAttempt records the commit time of the entry that began an attempt:
// the first attempt's Turn input, or the fallback or wait continuation that
// started a later one. The earliest one wins.
func (p *projection) beginAttempt(entry hub.HistoryEntry) {
	if entry.AttemptID == "" || entry.Time <= 0 {
		return
	}
	span := p.spans[entry.AttemptID]
	if span.Start == 0 || entry.Time < span.Start {
		span.Start = entry.Time
	}
	p.spans[entry.AttemptID] = span
}

// endAttempt records the commit time of an attempt's Completed event.
func (p *projection) endAttempt(entry hub.HistoryEntry) {
	if entry.AttemptID == "" || entry.Time <= 0 {
		return
	}
	span := p.spans[entry.AttemptID]
	span.End = entry.Time
	p.spans[entry.AttemptID] = span
}

// settleYielded gives a tool block that yielded into a durable wait its wait
// status: waiting until the first continue/abandon of its Turn committed after
// its own wait, which completes or cancels it. An earlier settlement belongs
// to an earlier wait and a later one to a later wait.
func (p *projection) settleYielded(b *blockState) {
	wait, yielded := p.yielded[b.ID]
	if !yielded || b.Kind != BlockKindTool {
		return
	}
	b.Status = BlockStatusWaiting
	first := uint64(0)
	for _, s := range p.settled[wait.turn] {
		if s.sequence > wait.sequence && (first == 0 || s.sequence < first) {
			first, b.Status = s.sequence, s.status
		}
	}
}

// addSettlement records a Turn's continue/abandon fact once.
func (p *projection) addSettlement(turn string, fact settlement) {
	for _, known := range p.settled[turn] {
		if known.sequence == fact.sequence {
			return
		}
	}
	p.settled[turn] = append(p.settled[turn], fact)
}

// waitSettlement is the status a Turn's yielded calls take when a product
// timeline event continues or abandons its wait.
func waitSettlement(kind string) (BlockStatus, bool) {
	switch kind {
	case hub.TimelineWaitResumed:
		return BlockStatusCompleted, true
	case hub.TimelineWaitAbandoned:
		return BlockStatusCancelled, true
	}
	return "", false
}

// expireInteraction settles a request its attempt ended without answering.
func expireInteraction(b *blockState, outcome BlockStatus) {
	if b.Kind != BlockKindInteraction || b.Interaction == nil || b.Interaction.State != InteractionWaiting {
		return
	}
	view := *b.Interaction
	view.State = InteractionExpired
	if outcome == BlockStatusCancelled || outcome == BlockStatusInterrupted {
		view.State = InteractionCancelled
	}
	b.Interaction, b.Status = &view, BlockStatusCompleted
}

// observeOrigin records the attempt's native identity and reports a change.
func (p *projection) observeOrigin(attempt, session, native string) bool {
	origin, exists := p.origins[attempt]
	switch {
	case !exists:
		p.origins[attempt] = blockOrigin{sessionID: session, nativeID: native}
		return true
	case !origin.ambiguous && (origin.sessionID != session || origin.nativeID != native):
		origin.ambiguous = true
		p.origins[attempt] = origin
		return true
	}
	return false
}

// attribute gives a non-tool block its attempt's unambiguous native origin.
func (p *projection) attribute(b *blockState) {
	if b.Kind == BlockKindTool {
		return
	}
	b.NativeSessionID = ""
	if origin, exists := p.origins[b.AttemptID]; exists && b.AttemptID != "" && !origin.ambiguous && origin.sessionID == b.SessionID {
		b.NativeSessionID = origin.nativeID
	}
}

func (p *projection) attributeAttempt(attempt string) {
	for i := range p.blocks {
		if p.blocks[i].AttemptID == attempt {
			p.attribute(&p.blocks[i])
		}
	}
}

// upsert returns the block with id, creating it at the end when missing.
func (p *projection) upsert(id string, entry hub.HistoryEntry, kind BlockKind, status BlockStatus) *blockState {
	if i, exists := p.index[id]; exists {
		b := &p.blocks[i]
		b.last = max(b.last, entry.Sequence)
		if b.Turn == 0 {
			b.Turn = entry.TurnSequence
		}
		return b
	}
	p.index[id] = len(p.blocks)
	p.blocks = append(p.blocks, blockState{Block: Block{ID: id, Kind: kind, SessionID: entry.SessionID, TurnID: entry.TurnID, AttemptID: entry.AttemptID, Turn: entry.TurnSequence, Status: status}, first: entry.Sequence, last: entry.Sequence})
	b := &p.blocks[len(p.blocks)-1]
	p.attribute(b)
	return b
}

func cloneReference(reference *engine.Reference) *engine.Reference {
	if reference == nil {
		return nil
	}
	value := *reference
	return &value
}

// rememberTool keeps a call's native owner independent of its result
// reference. Synthetic ends may omit both identity fields; they inherit the
// same call's owner within one product session, never a start reference.
func rememberTool(b *blockState, entry hub.HistoryEntry) {
	previousSession, previousNative, previousName := b.SessionID, b.NativeSessionID, b.Name
	b.SessionID = entry.SessionID
	native, name := entry.Event.SessionID, entry.Event.Name
	if name == "" {
		name = previousName
	}
	b.Ref = cloneReference(entry.Event.Reference)
	if b.Ref != nil && native == "" {
		native = b.Ref.SessionID
	}
	if native == "" && entry.AttemptID != "" && previousSession == b.SessionID {
		native = previousNative
	}
	b.NativeSessionID, b.Name = native, name
}

// apply folds one entry. It returns the attempt whose origin changed, if any.
func (p *projection) apply(entry hub.HistoryEntry) string {
	if p.first == 0 || entry.Sequence < p.first {
		p.first = entry.Sequence
	}
	p.last = max(p.last, entry.Sequence)
	changed := ""
	if entry.AttemptID != "" && entry.Event.SessionID != "" && p.observeOrigin(entry.AttemptID, entry.SessionID, entry.Event.SessionID) {
		changed = entry.AttemptID
	}
	if entry.Origin == hub.TurnOriginBotReview && entry.Input == "" {
		p.beginAttempt(entry)
		b := p.upsert(entry.TurnID+"/bot-review", entry, BlockKindStatus, BlockStatusCompleted)
		b.Name, b.Text, b.final = "bot_review", "成员请求指导", true
		return changed
	}
	if entry.Origin == hub.TurnOriginContinue && entry.Input == "" {
		// The fixed continue instruction is not a user message: the stream
		// shows a status block at the point the reply resumed.
		p.beginAttempt(entry)
		b := p.upsert(entry.TurnID+"/continue", entry, BlockKindStatus, BlockStatusCompleted)
		b.Name, b.Text, b.final = "continue", "继续生成", true
		return changed
	}
	if entry.Input != "" {
		p.beginAttempt(entry)
		b := p.upsert(entry.TurnID+"/input", entry, BlockKindUser, BlockStatusCompleted)
		if !b.final {
			b.Text, b.final = entry.Input, true
			b.Rich = len(entry.InputFiles) > 0 || len(entry.InputSkills) > 0
			for _, file := range entry.InputFiles {
				name := sanitizeSingleLineField(path.Base(strings.ReplaceAll(file.Name, "\\", "/")))
				if name == "" || name == "." || name == ".." || name == "/" {
					name = "附件"
				}
				b.Files = append(b.Files, TranscriptFile{Name: name, Kind: hub.InputMediaKind(file.MediaType), Bytes: file.Bytes})
			}
		}
		return changed
	}
	sequence := strconv.FormatUint(entry.Sequence, 10)
	if entry.Timeline != nil {
		event := entry.Timeline
		if event.Kind == "automatic_fallback" || event.Kind == hub.TimelineWaitResumed {
			// Both are committed in the transaction that began their attempt.
			p.beginAttempt(entry)
		}
		if settled := event.Approval; event.Kind == hub.TimelineApprovalSettled && settled != nil {
			view := &InteractionView{Kind: InteractionKindPermission, State: InteractionDenied, Effect: knownEffect(settled.Effect), Tool: engine.CloneToolDisplay(settled.Tool)}
			if settled.Allowed {
				view.State = InteractionAllowed
			}
			b := p.upsert(interactionBlockID(entry.AttemptID, InteractionKindPermission, "settled/"+sequence), entry, BlockKindInteraction, BlockStatusCompleted)
			b.Interaction, b.Status, b.final = view, BlockStatusCompleted, true
			if !settled.Allowed && settled.CallID != "" && entry.AttemptID != "" {
				b.deniedToolID = entry.AttemptID + "/" + settled.CallID
			}
			return changed
		}
		switch event.Kind {
		case "branch_switch":
			if entry.Sequence > p.context.sequence {
				// The old branch's measurement cannot describe the selected route.
				p.context = contextFact{sequence: entry.Sequence, decided: true}
			}
		case "route_resolved":
			return changed // audit fact only; never a message
		case "route_endpoint_changed", "fallback_unavailable", "fork_degraded":
			b := p.upsert("product/"+sequence, entry, BlockKindStatus, BlockStatusCompleted)
			b.Name, b.Text, b.final = "notice", event.Text, true
			return changed
		case hub.TimelineTurnChangesSkipped:
			// A notice like the ones above, named so a view can also withhold
			// "查看改动" for this Turn.
			b := p.upsert("product/"+sequence, entry, BlockKindStatus, BlockStatusCompleted)
			b.Name, b.Text, b.final = BlockNameSavepointSkipped, event.Text, true
			return changed
		case "automatic_fallback":
			p.rescue(entry)
		}
		b := p.upsert("product/"+sequence, entry, BlockKindTimeline, BlockStatusCompleted)
		b.Name, b.Text, b.HandoffID, b.final = event.Kind, event.Text+"\n"+event.FromBranchID+" → "+event.ToBranchID, event.HandoffID, true
		b.TargetBranchID = event.ToBranchID
		if status, settles := waitSettlement(event.Kind); settles && entry.TurnID != "" {
			p.addSettlement(entry.TurnID, settlement{sequence: entry.Sequence, status: status})
			for id, wait := range p.yielded {
				if i, shown := p.index[id]; shown && wait.turn == entry.TurnID {
					p.settleYielded(&p.blocks[i])
				}
			}
		}
		return changed
	}
	event := entry.Event
	id := entry.AttemptID + "/" + event.ID
	switch event.Kind {
	case engine.ExecutionActivity:
		if a := event.Activity; a != nil {
			known := ""
			if event.SessionID != "" {
				known = " Known native execution identity retained for inspection; this does not say the Agent started."
			}
			b := p.upsert(entry.AttemptID+"/activity/"+a.ID, entry, BlockKindActivity, BlockStatusCompleted)
			b.Name, b.Text, b.final = a.Name, "Committed before activity start; effect="+string(a.Effect)+". This is not a Tool.Execute start/result or proof of completion."+known, true
		}
	case engine.ReasoningDelta, engine.ContentBlock:
		kind := BlockKindReasoning
		if event.Kind == engine.ContentBlock && event.Name != "reasoning" {
			kind = BlockKindContent
		}
		b := p.upsert(id, entry, kind, BlockStatusRunning)
		if b.Name == "" {
			b.Name = event.Name
		}
		if event.Kind == engine.ReasoningDelta {
			b.Text += event.Text
		} else {
			b.Text, b.Status, b.final, b.Truncated, b.Ref = event.Text, BlockStatusCompleted, true, event.Truncated, cloneReference(event.Reference)
		}
	case engine.InputDelivered:
		// A message the user sent while the Turn ran, shown at the point it
		// reached the model.
		b := p.upsert(entry.AttemptID+"/interject/"+event.ID, entry, BlockKindUser, BlockStatusCompleted)
		b.Name, b.Text, b.final = "interjection", event.Text, true
	case engine.MessageDelta, engine.Message:
		b := p.upsert(id, entry, BlockKindReply, BlockStatusRunning)
		if event.Kind == engine.Message || event.Phase != "" {
			b.Phase = event.Phase
		}
		if event.Kind == engine.Message {
			b.Text, b.Status, b.final, b.Truncated, b.Ref = event.Text, BlockStatusCompleted, true, event.Truncated, cloneReference(event.Reference)
		} else {
			b.Text += event.Text
		}
	case engine.ToolStart:
		b := p.upsert(id, entry, BlockKindTool, BlockStatusRunning)
		rememberTool(b, entry)
		b.Text, b.Status, b.final, b.Truncated = event.Text, BlockStatusRunning, false, false
		b.Tool = foldToolView(b.Tool, b.Name, event)
		if b.Span.Start == 0 && entry.Time > 0 {
			b.Span.Start = entry.Time
		}
	case engine.ToolEnd:
		b := p.upsert(id, entry, BlockKindTool, BlockStatusRunning)
		rememberTool(b, entry)
		b.Text, b.Status, b.final, b.Truncated = event.Text, BlockStatusCompleted, true, event.Truncated
		if entry.Time > 0 {
			b.Span.End = entry.Time
		}
		if event.IsError {
			b.Status = BlockStatusFailed
		}
		b.Tool = foldToolView(b.Tool, b.Name, event)
	case engine.PermissionRequest, engine.UserInputRequested:
		kind, view := InteractionKindPermission, (*InteractionView)(nil)
		if event.Kind == engine.UserInputRequested {
			kind, view = InteractionKindQuestion, questionView(event.Question)
		} else {
			view = permissionView(event)
		}
		b := p.upsert(interactionBlockID(entry.AttemptID, kind, event.ID), entry, BlockKindInteraction, BlockStatusWaiting)
		b.Interaction, b.requested = view, true
	case engine.InteractionResolved:
		kind := resolvedKind(event.Name)
		b := p.upsert(interactionBlockID(entry.AttemptID, kind, event.ID), entry, BlockKindInteraction, BlockStatusCompleted)
		base := InteractionView{Kind: kind}
		if b.requested && b.Interaction != nil {
			base = *b.Interaction
		} else {
			// The request is outside this window; keep the facts for a merge.
			b.resolution = cloneResolution(event.Resolution)
		}
		b.Interaction, b.Status, b.final = base.resolve(event.Resolution), BlockStatusCompleted, true
	case engine.ContextUpdated:
		report := event.Context
		if report == nil {
			break
		}
		if report.Usage != nil && entry.Sequence >= p.context.sequence {
			p.context = contextFact{usage: cloneContextUsage(report.Usage), sequence: entry.Sequence, attempt: entry.AttemptID, decided: true}
		}
		if c := report.Compaction; c != nil {
			status := BlockStatusCompleted
			if c.Status == engine.ContextCompactionFailed || c.Status == engine.ContextSummaryCorrupt {
				status = BlockStatusFailed
			}
			b := p.upsert(entry.AttemptID+"/context/"+sequence, entry, BlockKindStatus, status)
			b.Name, b.Text, b.Ref, b.Context, b.final = "context", contextCompactionText(c), cloneReference(c.Reference), cloneContextCompaction(c), true
		}
	case engine.Error:
		if event.Failure == engine.FailureCancelled && !event.Recoverable {
			// A Stop is the attempt's cancelled outcome, not a failure: its
			// record stays in history and the trace, but no error block is shown.
			break
		}
		b := p.upsert(entry.AttemptID+"/error/"+sequence, entry, BlockKindStatus, BlockStatusFailed)
		b.Name, b.Text, b.final, b.Failure = "error", event.Text, true, event.Failure
		if event.Recoverable {
			b.Name = "retry"
		} else if at, rescued := p.fellBack[entry.TurnID]; rescued && entry.Sequence < at {
			demoteRescued(b)
		}
	case engine.Completed:
		outcome := BlockStatus(event.Outcome)
		if event.Text != "" {
			b := p.upsert(entry.AttemptID+"/settlement/"+sequence, entry, BlockKindStatus, outcome)
			b.Name, b.Text, b.Status, b.final = "settlement", event.Text, outcome, true
		}
		if usage := event.Usage; usage != nil && (usage.InputTokens != 0 || usage.OutputTokens != 0 || usage.CachedInputTokens != nil || usage.CacheWriteInputTokens != nil) {
			b := p.upsert(entry.AttemptID+"/usage", entry, BlockKindStatus, BlockStatusCompleted)
			b.Name, b.Usage, b.final = "usage", cloneUsage(usage), true
		}
		if entry.AttemptID != "" {
			p.outcomes[entry.AttemptID] = outcome
		}
		p.endAttempt(entry)
		if entry.AttemptID != p.context.attempt && entry.Sequence > p.context.sequence {
			// The newest attempt ended without measuring its context.
			p.context = contextFact{sequence: entry.Sequence, attempt: entry.AttemptID, decided: true}
		}
		for i := range p.blocks {
			b := &p.blocks[i]
			if b.AttemptID != entry.AttemptID {
				continue
			}
			if b.Kind != BlockKindUser && b.Status == BlockStatusRunning {
				b.Status = outcome
			}
			expireInteraction(b, outcome)
		}
		if event.Wait != nil && entry.AttemptID != "" {
			// The calls that yielded into this checkpoint wait; their tool
			// results only said so.
			for _, call := range event.Wait.Calls {
				id := entry.AttemptID + "/" + call
				p.yielded[id] = yield{turn: entry.TurnID, sequence: entry.Sequence}
				if i, shown := p.index[id]; shown {
					p.settleYielded(&p.blocks[i])
				}
			}
		}
	}
	return changed
}

// rescue greys every earlier failed attempt of the Turn the fallback saved.
func (p *projection) rescue(entry hub.HistoryEntry) {
	if entry.TurnID == "" {
		return
	}
	if p.fellBack == nil {
		p.fellBack = map[string]uint64{}
	}
	p.fellBack[entry.TurnID] = entry.Sequence
	for i := range p.blocks {
		b := &p.blocks[i]
		if b.TurnID == entry.TurnID && b.Name == "error" && b.first < entry.Sequence && b.AttemptID != entry.AttemptID {
			demoteRescued(b)
		}
	}
}

// demoteRescued turns a rescued attempt's failure into a grey notice.
func demoteRescued(b *blockState) {
	if b.Name != "error" {
		return
	}
	b.Name, b.Status = "fallback_notice", BlockStatusCompleted
	b.Text = "已切换到备用路由（原因：" + b.Text + "）"
}

func cloneContextUsage(usage *engine.ContextUsage) *engine.ContextUsage {
	value := *usage
	if value.CachedInputTokens != nil {
		cached := *value.CachedInputTokens
		value.CachedInputTokens = &cached
	}
	if value.Parts != nil {
		parts := *value.Parts
		value.Parts = &parts
	}
	return &value
}

func cloneContextCompaction(compaction *engine.ContextCompaction) *engine.ContextCompaction {
	value := *compaction
	value.Reference = cloneReference(compaction.Reference)
	if compaction.Usage != nil {
		value.Usage = cloneUsage(compaction.Usage)
	}
	return &value
}

// contextCompactionText is the block's plain fallback; interfaces present the
// typed Context fields in their own language.
func contextCompactionText(c *engine.ContextCompaction) string {
	switch c.Status {
	case engine.ContextCompacted:
		return "Earlier conversation compacted: records #" + strconv.FormatUint(c.FromSequence, 10) + "–#" + strconv.FormatUint(c.ThroughSequence, 10) + " (" + strconv.FormatUint(c.Messages, 10) + " messages) replaced by a summary."
	case engine.ContextCompactionSkipped:
		return "Compaction requested, but no earlier conversation could be summarized."
	case engine.ContextSummaryCorrupt:
		return "The stored summary record is unusable; this request used recent conversation only. " + c.Error
	}
	return "Compaction failed; this request used recent conversation only. " + c.Error
}

func cloneUsage(usage *engine.Usage) *engine.Usage {
	value := *usage
	for _, count := range []**uint64{&value.CachedInputTokens, &value.CacheWriteInputTokens} {
		if *count != nil {
			n := **count
			*count = &n
		}
	}
	return &value
}

func cloneResolution(resolution *engine.InteractionResolution) *engine.InteractionResolution {
	if resolution == nil {
		return nil
	}
	value := *resolution
	if value.Allowed != nil {
		allowed := *value.Allowed
		value.Allowed = &allowed
	}
	if value.Answers != nil {
		value.Answers = make(map[string][]string, len(resolution.Answers))
		for id, answers := range resolution.Answers {
			value.Answers[id] = append([]string(nil), answers...)
		}
	}
	return &value
}

// markTodos keeps only the latest todo block of each Turn complete: earlier
// ones are marked superseded. A changed flag replaces the shared view value.
func (p *projection) markTodos() {
	latest := map[string]bool{}
	for i := len(p.blocks) - 1; i >= 0; i-- {
		b := &p.blocks[i]
		if b.Tool == nil || b.Tool.Kind != engine.ToolTodo {
			continue
		}
		turn := b.TurnID
		if turn == "" {
			turn = "attempt/" + b.AttemptID
		}
		superseded := latest[turn]
		latest[turn] = true
		if b.Tool.Superseded != superseded {
			view := cloneToolView(*b.Tool)
			view.Superseded = superseded
			b.Tool = &view
		}
	}
}
