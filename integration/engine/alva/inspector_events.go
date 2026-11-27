// INPUT: context, encoding/json, errors, strconv, strings, engine Inspector/Event contract, agent context reference pages, shared record redaction, kernel/abi records and the adapter's tool display mapping
// OUTPUT: RepositoryInspector.Events presenting committed user/assistant messages, tool intents/outcomes and failed model outcomes as the adapter's own engine.Events
// POS: [L7 Alva product adapter] One record yields at most one event; bodies are read in bounded reference pages and get the same redaction, bounds and ToolDisplay Execute gives them live
package alva

import (
	"context"
	"encoding/json"
	"errors"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage/redaction"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

const (
	// eventBodyBytes bounds a record body decoded for presentation; a larger
	// record is presented from its metadata as a truncated event.
	eventBodyBytes = 128 << 10
	// eventInputBytes bounds a user message (a sub-agent's task).
	eventInputBytes = 16 << 10
	// eventReplyBytes matches the live final message bound.
	eventReplyBytes = 60 << 10
	// eventLookbackPages bounds the metadata pages searched for the intent of
	// an outcome whose intent is not on the same page.
	eventLookbackPages = 3
)

// Events presents one metadata page of committed records as engine events.
func (i *RepositoryInspector) Events(ctx context.Context, scope engine.InspectionScope, query engine.InspectionQuery) (engine.InspectionEvents, error) {
	if query.Literal != "" {
		return engine.InspectionEvents{}, errors.New("inspection events page records, not search results")
	}
	page, err := i.Page(ctx, scope, query)
	if err != nil {
		return engine.InspectionEvents{}, err
	}
	result := engine.InspectionEvents{Next: page.Next, HighWater: page.HighWater, HasMore: page.HasMore, Before: page.Before, HasEarlier: page.HasEarlier}
	if len(page.Entries) == 0 {
		return result, nil
	}
	result.First, result.Last = page.Entries[0].Sequence, page.Entries[len(page.Entries)-1].Sequence
	backend, err := i.repository.BoundReferences(ctx, scope.OwnerID, scope.NativeID)
	if err != nil {
		return engine.InspectionEvents{}, err
	}
	// With no literals NewRedactor cannot fail; a nil Redactor still applies
	// the record markers.
	redactor, _ := redaction.NewRedactor()
	present := eventPresenter{inspector: i, scope: scope, backend: backend, redactor: redactor, highWater: page.HighWater, tools: map[string]openTool{}}
	for _, entry := range page.Entries {
		event, ok, err := present.entry(ctx, entry)
		if err != nil {
			return engine.InspectionEvents{}, err
		}
		if ok {
			event.Sequence, event.Time = entry.Sequence, entry.Time
			result.Events = append(result.Events, event)
		}
	}
	return result, nil
}

// eventPresenter turns one page's records into events; tools keeps the
// started calls of the page (or found by lookback) for their outcomes.
type eventPresenter struct {
	inspector *RepositoryInspector
	scope     engine.InspectionScope
	backend   agentcontext.ReferenceBackend
	redactor  *redaction.Redactor
	highWater uint64
	tools     map[string]openTool
}

func toolKey(run, call string) string { return run + "\x00" + call }

// record reads and decodes a record body within eventBodyBytes; false when
// the body is larger or not a record.
func (e *eventPresenter) record(ctx context.Context, entry engine.InspectionEntry) (abi.SessionRecord, bool, error) {
	var record abi.SessionRecord
	if entry.Value.URI == "" || entry.Value.Bytes > eventBodyBytes {
		return record, false, nil
	}
	var body strings.Builder
	offset := int64(0)
	for body.Len() <= eventBodyBytes {
		page, err := e.backend.ReadText(ctx, entry.Value.URI, offset, agentcontext.MaxTextPageBytes)
		if err != nil {
			return record, false, err
		}
		body.WriteString(page.Text)
		if !page.Truncated || page.NextOffset <= offset {
			return record, json.Unmarshal([]byte(body.String()), &record) == nil, nil
		}
		offset = page.NextOffset
	}
	return record, false, nil
}

func (e *eventPresenter) reference(entry engine.InspectionEntry) *engine.Reference {
	return &engine.Reference{SessionID: e.scope.NativeID, RecordID: entry.ID, Sequence: entry.Sequence}
}

func (e *eventPresenter) entry(ctx context.Context, entry engine.InspectionEntry) (engine.InspectionEvent, bool, error) {
	switch abi.RecordKind(entry.Kind) {
	case abi.RecordConversation:
		return e.message(ctx, entry)
	case abi.RecordToolIntent:
		return e.toolStart(ctx, entry)
	case abi.RecordToolOutcome:
		return e.toolEnd(ctx, entry)
	case abi.RecordModelOutcome:
		if abi.OutcomeStatus(entry.Status) != abi.OutcomeFailed {
			return engine.InspectionEvent{}, false, nil
		}
		record, ok, err := e.record(ctx, entry)
		if err != nil {
			return engine.InspectionEvent{}, false, err
		}
		text := "The model request failed; see the trace for its record."
		if ok && record.ModelOutcome != nil && record.ModelOutcome.Error != "" {
			text = boundedError(e.redactor.Text(record.ModelOutcome.Error))
		}
		return engine.InspectionEvent{Event: engine.Event{Kind: engine.Error, Text: text}}, true, nil
	}
	return engine.InspectionEvent{}, false, nil
}

// message presents a user message as Input and an assistant message with
// text as a final Message; tool-result messages are covered by outcomes.
func (e *eventPresenter) message(ctx context.Context, entry engine.InspectionEntry) (engine.InspectionEvent, bool, error) {
	role, summary, _ := strings.Cut(entry.Summary, ": ")
	if role != "user" && role != "assistant" {
		return engine.InspectionEvent{}, false, nil
	}
	record, ok, err := e.record(ctx, entry)
	if err != nil {
		return engine.InspectionEvent{}, false, err
	}
	text, truncated := summary, true
	if ok && record.Message != nil {
		text, truncated = record.Message.Text(), false
	}
	if strings.TrimSpace(text) == "" {
		return engine.InspectionEvent{}, false, nil
	}
	if role == "user" {
		text, _ = bounded(text, eventInputBytes)
		return engine.InspectionEvent{Input: text}, true, nil
	}
	text, clipped := bounded(text, eventReplyBytes)
	return engine.InspectionEvent{Event: engine.Event{Kind: engine.Message, ID: "message-" + strconv.FormatUint(entry.Sequence, 10), Text: text, Truncated: truncated || clipped, Reference: e.reference(entry)}}, true, nil
}

func (e *eventPresenter) toolStart(ctx context.Context, entry engine.InspectionEntry) (engine.InspectionEvent, bool, error) {
	record, ok, err := e.record(ctx, entry)
	if err != nil {
		return engine.InspectionEvent{}, false, err
	}
	name, call, arguments := intentName(entry), entry.CallID, json.RawMessage(nil)
	if ok && record.ToolIntent != nil {
		name, call = record.ToolIntent.Call.Name, record.ToolIntent.Call.ID
		// Arguments get the intent record's redaction before they are bounded.
		if redacted, redactErr := e.redactor.JSON(record.ToolIntent.Call.Arguments); redactErr == nil {
			arguments = redacted
		}
	}
	if call == "" {
		return engine.InspectionEvent{}, false, nil
	}
	display := finishDisplay(startDisplay(name, arguments), e.redactor)
	e.tools[toolKey(entry.RunID, call)] = openTool{name: name, display: display}
	return engine.InspectionEvent{Event: engine.Event{Kind: engine.ToolStart, ID: call, Name: name, Input: boundedInput(arguments), Reference: e.reference(entry), Effect: engine.EffectUnknown, Display: display}}, true, nil
}

// intentName is the tool name an intent's summary ("name callID") carries.
func intentName(entry engine.InspectionEntry) string {
	return strings.TrimSpace(strings.TrimSuffix(entry.Summary, " "+entry.CallID))
}

// started returns an outcome's call: from this page, else the intent's
// metadata found within eventLookbackPages earlier pages (name only), else
// an unknown call without a display.
func (e *eventPresenter) started(ctx context.Context, entry engine.InspectionEntry) (openTool, error) {
	key := toolKey(entry.RunID, entry.CallID)
	if tool, ok := e.tools[key]; ok {
		return tool, nil
	}
	before := entry.Sequence
	for range eventLookbackPages {
		if before <= 1 {
			break
		}
		page, err := e.inspector.Page(ctx, e.scope, engine.InspectionQuery{Before: before, HighWater: e.highWater, Limit: 20})
		if err != nil {
			return openTool{}, err
		}
		for _, candidate := range page.Entries {
			if abi.RecordKind(candidate.Kind) == abi.RecordToolIntent && candidate.CallID == entry.CallID && candidate.RunID == entry.RunID {
				name := intentName(candidate)
				tool := openTool{name: name, display: finishDisplay(startDisplay(name, nil), e.redactor)}
				e.tools[key] = tool
				return tool, nil
			}
		}
		if !page.HasEarlier || len(page.Entries) == 0 {
			break
		}
		before = page.Before
	}
	// Unknown here: the outcome adds no display, so it never overrides the
	// start's kind when a window holds both.
	return openTool{}, nil
}

func (e *eventPresenter) toolEnd(ctx context.Context, entry engine.InspectionEntry) (engine.InspectionEvent, bool, error) {
	if entry.CallID == "" {
		return engine.InspectionEvent{}, false, nil
	}
	tool, err := e.started(ctx, entry)
	if err != nil {
		return engine.InspectionEvent{}, false, err
	}
	record, ok, err := e.record(ctx, entry)
	if err != nil {
		return engine.InspectionEvent{}, false, err
	}
	event := engine.Event{Kind: engine.ToolEnd, ID: entry.CallID, Name: tool.name, Reference: e.reference(entry), IsError: abi.OutcomeStatus(entry.Status) != abi.OutcomeSucceeded}
	if !ok || record.ToolOutcome == nil {
		// Too large to decode here: the record holds the result.
		event.Truncated, event.Display = true, tool.display
		return engine.InspectionEvent{Event: event}, true, nil
	}
	result := redactResult(record.ToolOutcome.Result, e.redactor)
	event.IsError = event.IsError || result.IsError
	event.Text, event.Truncated = bounded(toolResultText(result), toolResultPrefix)
	if tool.display != nil {
		event.Display = finishDisplay(endDisplay(tool.display, result), e.redactor)
	}
	return engine.InspectionEvent{Event: event}, true, nil
}

var _ engine.EventInspector = (*RepositoryInspector)(nil)
