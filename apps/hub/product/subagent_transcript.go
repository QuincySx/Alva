// INPUT: context, errors, hub HistoryEntry (record times as Unix milliseconds), the engine's optional EventInspector pages, the HubService's typed child routing and the shared transcript projection
// OUTPUT: SubagentTranscriptService (Locate/Tail/Older/Newer into TranscriptChunk), ErrSubagentTranscriptUnsupported and the pure ProjectSubagentConversation (that child's pending requests bound in, the live reply draft, a settled end)
// POS: [L7 Hub product] A sub-agent's own read-only Message Stream: bounded pages of its native records presented by its engine and folded by the same TranscriptWindow; no engine or tool names
package product

import (
	"context"
	"errors"
	"strconv"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// ErrSubagentTranscriptUnsupported reports an engine that keeps no native
// records of its sub-agents' conversations (or cannot present them): the
// panel shows only the task and status.
var ErrSubagentTranscriptUnsupported = errors.New("this engine provides no sub-agent conversation records")

const (
	// subagentLinkPages bounds the parent metadata pages searched for the
	// record linking a sub-agent whose link is not known from the live view.
	subagentLinkPages = 5
	// subagentDraftID is the suffix of the live reply draft block.
	subagentDraftID = "/draft"
)

// subagentTargets is the HubService's typed child routing.
type subagentTargets interface {
	inspectionTarget(ctx context.Context, id, branchID string, path []ChildHop) (engine.Inspector, engine.InspectionScope, error)
}

// SubagentTranscriptService reads one sub-agent's conversation from its
// native records in bounded pages for a TranscriptWindow, the same window and
// projection the Message Stream uses. It owns no window state, starts nothing
// and reads only through the parent branch's typed child path.
type SubagentTranscriptService struct{ targets subagentTargets }

// NewSubagentTranscriptService binds the service's Inspector routing.
func NewSubagentTranscriptService(service *HubService) *SubagentTranscriptService {
	return &SubagentTranscriptService{targets: service}
}

// eventInspector returns the routed Inspector when it presents records as
// events and pages backward; otherwise ErrSubagentTranscriptUnsupported.
func eventInspector(inspector engine.Inspector, err error) (engine.EventInspector, error) {
	if errors.Is(err, engine.ErrUnsupported) {
		return nil, ErrSubagentTranscriptUnsupported
	}
	if err != nil {
		return nil, err
	}
	events, ok := inspector.(engine.EventInspector)
	if capabilities := inspector.InspectionCapabilities(); !ok || !capabilities.Events || !capabilities.BackwardPages || !capabilities.RecursiveChildren {
		return nil, ErrSubagentTranscriptUnsupported
	}
	return events, nil
}

// Locate returns the child target of a sub-agent of parent (a session
// branch): through the live link when the row has one, else by finding the
// record that links the row's child session near the agent call's record
// (near, its Message Stream block reference; 0 = the end), within a few
// metadata pages. A child the engine keeps no records of is
// ErrSubagentTranscriptUnsupported.
func (s *SubagentTranscriptService) Locate(ctx context.Context, parent TraceTarget, row Subagent, near uint64) (TraceTarget, error) {
	if s == nil || s.targets == nil {
		return TraceTarget{}, errors.New("sub-agent conversation reader is unavailable")
	}
	inspector, scope, err := s.targets.inspectionTarget(ctx, parent.SessionID, parent.BranchID, parent.Path)
	if _, err = eventInspector(inspector, err); err != nil {
		return TraceTarget{}, err
	}
	target := parent
	target.Path = append([]ChildHop(nil), parent.Path...)
	if len(target.Path) >= 8 {
		return TraceTarget{}, errors.New("the child depth limit is reached")
	}
	if row.ChildLink != 0 {
		target.Path = append(target.Path, ChildHop{LinkSequence: row.ChildLink})
		return target, nil
	}
	if row.ChildSessionID == "" && row.CallID == "" {
		return TraceTarget{}, ErrSubagentTranscriptUnsupported
	}
	link, err := findChildLink(ctx, inspector, scope, row, near)
	if err != nil {
		return TraceTarget{}, err
	}
	target.Path = append(target.Path, ChildHop{LinkSequence: link})
	return target, nil
}

// findChildLink scans parent metadata backward from near (and a little
// forward when the call is still running) for the record that links the
// row's child: an Inspector Child hop whose child is the row's session, or,
// when that is unknown, whose link record names the row's call intent.
func findChildLink(ctx context.Context, inspector engine.Inspector, scope engine.InspectionScope, row Subagent, near uint64) (uint64, error) {
	intent := uint64(0)
	check := func(entries []engine.InspectionEntry) (uint64, bool) {
		for _, entry := range entries {
			if entry.Kind == "tool_intent" && entry.CallID == row.CallID {
				intent = entry.Sequence
			}
		}
		for _, entry := range entries {
			// A link record is an extension record naming the call's intent.
			if entry.Kind != "extension" || entry.Parent == nil {
				continue
			}
			if row.ChildSessionID == "" && (intent == 0 || entry.Parent == nil || entry.Parent.Sequence != intent) {
				continue
			}
			link, err := inspector.Child(ctx, scope, entry.Sequence)
			if err != nil {
				continue // not a link record
			}
			if row.ChildSessionID == "" || link.ChildID == row.ChildSessionID {
				return entry.Sequence, true
			}
		}
		return 0, false
	}
	before := engine.InspectionEnd
	if near != 0 {
		before = near + 1
	}
	for range subagentLinkPages {
		page, err := inspector.Page(ctx, scope, engine.InspectionQuery{Before: before, Limit: traceInspectorPage})
		if err != nil {
			return 0, err
		}
		if link, ok := check(page.Entries); ok {
			return link, nil
		}
		if !page.HasEarlier || len(page.Entries) == 0 {
			break
		}
		before = page.Before
	}
	if near != 0 {
		after := near
		for range 2 {
			page, err := inspector.Page(ctx, scope, engine.InspectionQuery{After: after, Limit: traceInspectorPage})
			if err != nil {
				return 0, err
			}
			if link, ok := check(page.Entries); ok {
				return link, nil
			}
			if !page.HasMore || len(page.Entries) == 0 {
				break
			}
			after = page.Next
		}
	}
	return 0, errors.New("no record of this sub-agent's conversation was found")
}

func (s *SubagentTranscriptService) open(ctx context.Context, target TraceTarget) (engine.EventInspector, engine.InspectionScope, error) {
	if s == nil || s.targets == nil {
		return nil, engine.InspectionScope{}, errors.New("sub-agent conversation reader is unavailable")
	}
	if len(target.Path) == 0 {
		return nil, engine.InspectionScope{}, errors.New("a sub-agent conversation needs its child path")
	}
	inspector, scope, err := s.targets.inspectionTarget(ctx, target.SessionID, target.BranchID, target.Path)
	events, err := eventInspector(inspector, err)
	return events, scope, err
}

// subagentAttemptID is the attempt and Turn identity every block of a child
// conversation carries; a block ID is it plus "/" plus the event ID.
func subagentAttemptID(nativeID string) string { return "subagent/" + nativeID }

// subagentEntries converts one events page into history entries the shared
// projection folds. A user message starts its own Turn identity so each one
// is a user block; the page's first and last records are kept as empty
// entries so the window's cursors cover what was read, not only what showed.
func subagentEntries(sessionID, nativeID string, page engine.InspectionEvents) ([]hub.HistoryEntry, int) {
	attempt := subagentAttemptID(nativeID)
	entries := make([]hub.HistoryEntry, 0, len(page.Events)+2)
	cursor := func(sequence uint64) hub.HistoryEntry {
		return hub.HistoryEntry{Sequence: sequence, SessionID: sessionID, TurnID: attempt, AttemptID: attempt}
	}
	if page.First != 0 && (len(page.Events) == 0 || page.Events[0].Sequence != page.First) {
		entries = append(entries, cursor(page.First))
	}
	visible := 0
	for _, item := range page.Events {
		entry := cursor(item.Sequence)
		if !item.Time.IsZero() {
			// Product history times are Unix milliseconds (call and attempt spans).
			entry.Time = item.Time.UnixMilli()
		}
		if item.Input != "" {
			entry.TurnID, entry.Input = attempt+"/"+strconv.FormatUint(item.Sequence, 10), item.Input
			visible++
		} else {
			entry.Event = item.Event
			entry.Event.SessionID = nativeID
			switch item.Event.Kind {
			case engine.Message, engine.ToolStart:
				visible++
			}
		}
		entries = append(entries, entry)
	}
	if page.Last != 0 && page.Last != page.First && (len(page.Events) == 0 || page.Events[len(page.Events)-1].Sequence != page.Last) {
		entries = append(entries, cursor(page.Last))
	}
	return entries, visible
}

// Tail reads the child's newest records until they show enough messages.
func (s *SubagentTranscriptService) Tail(ctx context.Context, target TraceTarget) (TranscriptChunk, error) {
	return s.backward(ctx, target, engine.InspectionEnd)
}

// Older reads the child's records strictly before the window's first.
func (s *SubagentTranscriptService) Older(ctx context.Context, target TraceTarget, before uint64) (TranscriptChunk, error) {
	if before <= 1 {
		return TranscriptChunk{}, nil
	}
	return s.backward(ctx, target, before)
}

func (s *SubagentTranscriptService) backward(ctx context.Context, target TraceTarget, before uint64) (TranscriptChunk, error) {
	inspector, scope, err := s.open(ctx, target)
	if err != nil {
		return TranscriptChunk{}, err
	}
	var pages [][]hub.HistoryEntry
	visible, more, highWater := 0, false, uint64(0)
	for range transcriptBackwardPages {
		page, err := inspector.Events(ctx, scope, engine.InspectionQuery{Before: before, HighWater: highWater, Limit: traceInspectorPage})
		if err != nil {
			return TranscriptChunk{}, err
		}
		highWater = page.HighWater
		entries, shown := subagentEntries(target.SessionID, scope.NativeID, page)
		pages, visible, more = append(pages, entries), visible+shown, page.HasEarlier
		if !more || page.First == 0 || visible >= transcriptVisibleBlocks {
			break
		}
		before = page.Before
	}
	var chunk TranscriptChunk
	for i := len(pages) - 1; i >= 0; i-- {
		chunk.entries = append(chunk.entries, pages[i]...)
	}
	chunk.More = more
	chunk.bounds()
	return chunk, nil
}

// Newer reads the child's records after the window's last, for a child that
// is running; it is called at the page's existing observation cadence.
func (s *SubagentTranscriptService) Newer(ctx context.Context, target TraceTarget, after uint64) (TranscriptChunk, error) {
	inspector, scope, err := s.open(ctx, target)
	if err != nil {
		return TranscriptChunk{}, err
	}
	var chunk TranscriptChunk
	highWater := uint64(0)
	for range transcriptForwardPages {
		page, err := inspector.Events(ctx, scope, engine.InspectionQuery{After: after, HighWater: highWater, Limit: traceInspectorPage})
		if err != nil {
			return TranscriptChunk{}, err
		}
		highWater = page.HighWater
		entries, _ := subagentEntries(target.SessionID, scope.NativeID, page)
		chunk.entries = append(chunk.entries, entries...)
		chunk.More = page.HasMore
		if !chunk.More || page.Last == 0 {
			break
		}
		after = page.Last
	}
	chunk.bounds()
	return chunk, nil
}

// ProjectSubagentConversation completes a child conversation window's blocks
// for display: the child's own pending requests bound in after the call that
// asks (BindInteractions, so a card is the same entry as in the conversation),
// the reply the child streams now while no committed reply superseded it,
// and, once the child ended, its calls without a result settled with its end.
// It performs no I/O and returns the actionable request of each card.
func ProjectSubagentConversation(blocks []Block, row Subagent, pending []Interaction) ([]Block, map[string]Interaction) {
	child := row.ChildSessionID
	var own []Interaction
	for _, item := range pending {
		if child != "" && item.NativeSessionID == child {
			own = append(own, item)
		}
	}
	out := blocks
	settle := BlockStatus("")
	if !row.Live {
		switch row.State {
		case SubagentStopped:
			settle = BlockStatusCancelled
		case SubagentFailed:
			settle = BlockStatusFailed
		case SubagentCompleted:
			settle = BlockStatusInterrupted
		}
	}
	if settle != "" {
		out = append([]Block(nil), blocks...)
		for i := range out {
			if out[i].Kind != BlockKindUser && out[i].Status == BlockStatusRunning {
				out[i].Status = settle
			}
		}
	}
	if row.Live && row.Reply != "" && child != "" && !replySuperseded(blocks, child, row.ReplyAfter) {
		attempt := subagentAttemptID(child)
		session := ""
		if len(blocks) > 0 {
			session = blocks[0].SessionID
		}
		out = append(append([]Block(nil), out...), Block{ID: attempt + subagentDraftID, Kind: BlockKindReply, SessionID: session, TurnID: attempt, AttemptID: attempt,
			Status: BlockStatusRunning, Text: row.Reply, NativeSessionID: child})
	}
	return BindInteractions(out, own)
}

// replySuperseded reports a committed reply of the child after its last
// committed message before the draft: the draft's own commit.
func replySuperseded(blocks []Block, child string, after uint64) bool {
	for i := len(blocks) - 1; i >= 0; i-- {
		b := blocks[i]
		if b.Kind == BlockKindReply && b.Ref != nil && b.Ref.SessionID == child && b.Ref.Sequence > after {
			return true
		}
	}
	return false
}
