// INPUT: context, encoding/json, errors, fmt
// OUTPUT: Runtime, Request (optional Fork, context compaction/report), Event (with explicit public MessagePhase, bounded tool Display, interaction Resolution, InputDelivered receipts and ContextReport), Usage with optional cache counts, Capabilities (incl. Interjection/Fork/ContextCompaction/ChildControl), PermissionDecision and stream validation
// POS: [L4.5 engine contract] Independent multi-engine execution contract without SDK or Hub product policy
package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
)

var ErrUnsupported = errors.New("engine capability unsupported")
var ErrSessionNotFound = errors.New("engine session not found")

type Capabilities struct {
	DurableWaits       bool `json:"durable_waits"`
	Streaming          bool `json:"streaming"`
	Resume             bool `json:"resume"`
	Cancel             bool `json:"cancel"`
	PermissionCallback bool `json:"permission_callback"`
	UserInputCallback  bool `json:"user_input_callback"`
	FileInputs         bool `json:"file_inputs"`
	SkillInputs        bool `json:"skill_inputs"`
	ToolControl        bool `json:"tool_control"`
	// Context (M4): the engine compacts its own context on request
	// (Request.CompactContext) and reports it through ContextUpdated.
	ContextCompaction bool `json:"context_compaction,omitempty"`
	// Interjection: the Runtime implements Interjector for a running execution.
	Interjection bool `json:"interjection"`
	// Fork: Execute honours Request.Fork, continuing from a cut copy.
	Fork bool `json:"fork"`
	// ChildControl: the Runtime implements ChildController for the native
	// sub-agents of a running execution (live view and per-child stop).
	ChildControl bool `json:"child_control,omitempty"`
}
type Request struct {
	OwnerID       string
	Prompt        string
	ResumeSession string
	// WaitRevision continues a reviewed durable checkpoint without resubmitting Prompt.
	WaitRevision  uint64
	Workspace     string
	Model         string
	Provider      string
	AccountSource string
	BillingRoute  string
	SystemPrompt  string
	MaxTurns      int
	Generation    GenerationOptions
	InputFiles    []InputFile
	InputSkills   []InputSkill
	// Fork continues from a new native session cut from an earlier one; it
	// excludes ResumeSession and is set only for an engine declaring Fork.
	Fork *ForkPoint
	// ReportActivity is rebound by an adapter to its actual event sink. A
	// harness factory must await it BEFORE starting native build/prepare work;
	// ToolIntent.NoSideEffect says nothing about those separate activities.
	ReportActivity func(Activity) error `json:"-"`
	// RetainWorkspace extends the actual admitted workspace lease for an
	// explicitly owned native background resource. Call only before Execute
	// returns; release only after physical cleanup. It grants no Tool rights,
	// is never serialized, and is absent for opaque external engines.
	RetainWorkspace func() (func(), error) `json:"-"`
	// Context (M4). CompactContext asks for one context compaction before
	// this execution's first model request; engines without
	// Capabilities.ContextCompaction reject it. ReportContext is rebound by an
	// adapter to its actual sink, like ReportActivity, for harness reports.
	CompactContext bool                      `json:"compact_context,omitempty"`
	ReportContext  func(ContextReport) error `json:"-"`
	// Interjections (M2). An adapter that declares Capabilities.Interjection
	// and runs a harness rebinds these like ReportActivity: TakeInterjections
	// drains the messages queued for this execution, and ReportDelivered emits
	// the InputDelivered receipt once one entered the model's request. A
	// harness factory that cannot honour them leaves them unused.
	TakeInterjections func() []Interjection    `json:"-"`
	ReportDelivered   func(Interjection) error `json:"-"`
}
type PermissionDecision struct {
	Allow        bool
	UpdatedInput json.RawMessage
	Reason       string
}
type Runtime interface {
	Execute(context.Context, Request, func(Event) error) error
	Cancel(context.Context, string) error
	RespondPermission(context.Context, string, string, PermissionDecision) error
	Capabilities() Capabilities
}
type Kind string

const (
	SessionStarted      Kind = "session_started"
	ExecutionActivity   Kind = "execution_activity"
	MessageDelta        Kind = "message_delta"
	Message             Kind = "message"
	ReasoningDelta      Kind = "reasoning_delta"
	ContentBlock        Kind = "content_block"
	ToolStart           Kind = "tool_start"
	ToolEnd             Kind = "tool_end"
	PermissionRequest   Kind = "permission_request"
	UserInputRequested  Kind = "user_input_requested"
	InteractionResolved Kind = "interaction_resolved"
	// InputDelivered is the engine's receipt that an interjection (ID, Text)
	// entered its model context, at that position in the stream.
	InputDelivered Kind = "input_delivered"
	Error          Kind = "error"
	Completed      Kind = "completed"
)

type Outcome string

const (
	Succeeded   Outcome = "completed"
	Failed      Outcome = "failed"
	Cancelled   Outcome = "cancelled"
	Interrupted Outcome = "interrupted"
	Waiting     Outcome = "waiting"
)

type FailureKind string

const (
	FailureStartup   FailureKind = "startup"
	FailureRateLimit FailureKind = "rate_limit"
	FailureAuth      FailureKind = "authentication"
	FailureProtocol  FailureKind = "protocol"
	FailureExecution FailureKind = "execution"
	FailureCancelled FailureKind = "cancelled"
)

type Effect string

const (
	EffectRead    Effect = "read"
	EffectWrite   Effect = "write"
	EffectNone    Effect = "none"
	EffectExecute Effect = "execute"
	EffectNetwork Effect = "network"
	EffectUnknown Effect = "unknown"
)

type Activity struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Effect Effect `json:"effect"`
}

type Reference struct {
	SessionID string `json:"session_id"`
	RecordID  string `json:"record_id,omitempty"`
	Sequence  uint64 `json:"sequence,omitempty"`
	URI       string `json:"uri,omitempty"`
}

// Usage counts are inclusive, as in the kernel's wire usage: cached and
// cache-write input are part of InputTokens. A nil cache counter means the
// engine did not report it, which differs from a reported zero.
type Usage struct {
	InputTokens           uint64  `json:"input_tokens"`
	OutputTokens          uint64  `json:"output_tokens"`
	CachedInputTokens     *uint64 `json:"cached_input_tokens,omitempty"`
	CacheWriteInputTokens *uint64 `json:"cache_write_input_tokens,omitempty"`
}

// Validate rejects cache counts that exceed the inclusive input count.
func (u Usage) Validate() error {
	var cached uint64
	for _, count := range []*uint64{u.CachedInputTokens, u.CacheWriteInputTokens} {
		if count == nil {
			continue
		}
		if *count > u.InputTokens || cached > u.InputTokens-*count {
			return errors.New("cache usage exceeds inclusive input usage")
		}
		cached += *count
	}
	return nil
}

// Add accumulates one more report. Token counts sum. A cache counter is
// reported only while every report carried it: a part without it would make
// the hit rate look lower than it was, so one unreported part leaves the
// aggregate unreported. The first report into a zero Usage sets the counters.
func (u *Usage) Add(other Usage) {
	first := u.InputTokens == 0 && u.OutputTokens == 0 && u.CachedInputTokens == nil && u.CacheWriteInputTokens == nil
	u.InputTokens += other.InputTokens
	u.OutputTokens += other.OutputTokens
	for _, pair := range []struct{ total, part **uint64 }{{&u.CachedInputTokens, &other.CachedInputTokens}, {&u.CacheWriteInputTokens, &other.CacheWriteInputTokens}} {
		switch {
		case *pair.part == nil:
			*pair.total = nil
		case first:
			value := **pair.part
			*pair.total = &value
		case *pair.total != nil:
			sum := **pair.total + **pair.part
			*pair.total = &sum
		}
	}
}

// InteractionResolution is an adapter's bounded account of how it settled a
// pending interaction: the permission decision it relayed, or the answers it
// delivered, after the adapter's own redaction (a secret answer stays
// redacted). An empty value is an explicitly skipped question. It belongs only
// to InteractionResolved and grants nothing.
type InteractionResolution struct {
	Allowed *bool               `json:"allowed,omitempty"`
	Answers map[string][]string `json:"answers,omitempty"`
}

// Validate checks the resolution against its interaction kind ("permission"
// or "user_input") and bounds.
func (r InteractionResolution) Validate(kind string) error {
	if kind == "permission" && (r.Allowed == nil || len(r.Answers) != 0) || kind == "user_input" && r.Allowed != nil {
		return errors.New("interaction resolution does not match its kind")
	}
	if len(r.Answers) > 16 {
		return errors.New("interaction resolution exceeds its bound")
	}
	for id, answers := range r.Answers {
		if !boundedQuestionText(id, 128, true) || len(answers) > 16 {
			return errors.New("interaction resolution exceeds its bound")
		}
		for _, answer := range answers {
			if !boundedQuestionText(answer, 4096, false) {
				return errors.New("interaction resolution exceeds its bound")
			}
		}
	}
	if data, err := json.Marshal(r); err != nil || len(data) > 16<<10 {
		return errors.New("interaction resolution exceeds its bound")
	}
	return nil
}

// MessagePhase describes explicitly reported public assistant text.
// Empty is unknown and must remain visible; callers must not infer finality.
type MessagePhase string

const (
	MessageCommentary    MessagePhase = "commentary"
	MessagePartialAnswer MessagePhase = "partial_answer"
	MessageFinalAnswer   MessagePhase = "final_answer"
)

type Event struct {
	Phase       MessagePhase      `json:"phase,omitempty"`
	Kind        Kind              `json:"kind"`
	SessionID   string            `json:"session_id,omitempty"`
	ID          string            `json:"id,omitempty"`
	Name        string            `json:"name,omitempty"`
	Text        string            `json:"text,omitempty"`
	Input       json.RawMessage   `json:"input,omitempty"`
	Reference   *Reference        `json:"reference,omitempty"`
	Effect      Effect            `json:"effect,omitempty"`
	IsError     bool              `json:"is_error,omitempty"`
	Recoverable bool              `json:"recoverable,omitempty"`
	Failure     FailureKind       `json:"failure,omitempty"`
	Outcome     Outcome           `json:"outcome,omitempty"`
	Usage       *Usage            `json:"usage,omitempty"`
	Activity    *Activity         `json:"activity,omitempty"`
	Wait        *WaitCheckpoint   `json:"wait,omitempty"`
	Question    *UserInputRequest `json:"question,omitempty"`
	// Truncated says Text is only a bounded prefix. When Reference is set the
	// complete content is read through it; otherwise the prefix is all there is.
	Truncated bool `json:"truncated,omitempty"`
	// Display is the adapter's normalized, bounded presentation of a tool
	// call; it belongs only to ToolStart, ToolEnd and the PermissionRequest
	// that asks to run that call.
	Display *ToolDisplay `json:"display,omitempty"`
	// Resolution is how the adapter settled the interaction; it belongs only
	// to InteractionResolved and is optional (older events have none).
	Resolution *InteractionResolution `json:"resolution,omitempty"`
	// Context (M4) belongs only to ContextUpdated.
	Context *ContextReport `json:"context,omitempty"`
	// NativeTurn is the engine's own identity of the turn this execution ran,
	// reported on Completed by engines that have one. The product keeps it as
	// the absolute anchor of a later fork.
	NativeTurn string `json:"native_turn,omitempty"`
}

// StreamContract is a consumer-side invariant checker, not an execution owner.
// Completed is the only terminal edge; fatal Error may only be followed by it.
type StreamContract struct {
	Started, Terminal, Fatal bool
	NativeSessionID          string
	tools                    map[string]bool
}

// Clone permits validate-before-commit consumers to publish state only after
// their durable observation succeeds. The mutable tool set must not be shared.
func (s StreamContract) Clone() StreamContract {
	copy := s
	copy.tools = make(map[string]bool, len(s.tools))
	for id, open := range s.tools {
		copy.tools[id] = open
	}
	return copy
}

func (s *StreamContract) Accept(event Event) error {
	if s.Terminal {
		return errors.New("engine emitted after completion")
	}
	if s.Fatal && event.Kind != Completed {
		return errors.New("engine emitted after fatal error")
	}
	if len(event.Text) > 64<<10 || len(event.Input) > 16<<10 {
		return errors.New("engine event requires a bounded reference")
	}
	if event.Wait != nil && (event.Kind != Completed || event.Outcome != Waiting) {
		return errors.New("checkpoint only belongs to a waiting completion")
	}
	if event.Question != nil && event.Kind != UserInputRequested {
		return errors.New("user input belongs only to an explicit question event")
	}
	if event.Phase != "" {
		if event.Kind != Message && event.Kind != MessageDelta {
			return errors.New("message phase belongs only to assistant text")
		}
		switch event.Phase {
		case MessageCommentary, MessagePartialAnswer, MessageFinalAnswer:
		default:
			return errors.New("unknown assistant message phase")
		}
	}
	if event.Truncated && event.Kind != Message && event.Kind != ContentBlock && event.Kind != ToolEnd {
		return errors.New("only a final message, content block or tool result can be truncated")
	}
	if event.Display != nil {
		if event.Kind != ToolStart && event.Kind != ToolEnd && event.Kind != PermissionRequest {
			return errors.New("tool display belongs only to tool events and their permission requests")
		}
		if err := event.Display.Validate(); err != nil {
			return err
		}
	}
	if event.Resolution != nil && event.Kind != InteractionResolved {
		return errors.New("interaction resolution belongs only to a resolved interaction")
	}
	if event.Usage != nil {
		if err := event.Usage.Validate(); err != nil {
			return err
		}
	}
	if event.Context != nil && event.Kind != ContextUpdated {
		return errors.New("context report belongs only to a context update")
	}
	if event.SessionID != "" {
		if s.NativeSessionID != "" && event.SessionID != s.NativeSessionID {
			return errors.New("engine changed known native identity")
		}
		s.NativeSessionID = event.SessionID
	}
	switch event.Kind {
	case ExecutionActivity:
		if event.Activity == nil || event.Activity.ID == "" || event.Activity.Name == "" || len(event.Activity.ID) > 128 || len(event.Activity.Name) > 128 {
			return errors.New("bounded typed execution activity identity required")
		}
		switch event.Activity.Effect {
		case EffectNone, EffectRead, EffectWrite, EffectExecute, EffectNetwork, EffectUnknown:
		default:
			return errors.New("unknown activity effect")
		}
	case SessionStarted:
		if s.Started || event.SessionID == "" {
			return errors.New("engine native identity is missing or repeated")
		}
		s.Started = true
	case MessageDelta, Message, ReasoningDelta, ContentBlock:
		if event.ID == "" {
			return errors.New("message identity missing")
		}
		if event.Kind == ContentBlock && event.Name == "" {
			return errors.New("content kind missing")
		}
	case ToolStart:
		if s.tools == nil {
			s.tools = make(map[string]bool)
		}
		if event.ID == "" || event.Name == "" || s.tools[event.ID] {
			return errors.New("tool identity missing or already open")
		}
		s.tools[event.ID] = true
	case ToolEnd:
		if !s.tools[event.ID] {
			return errors.New("tool ended without start")
		}
		delete(s.tools, event.ID)
	case PermissionRequest:
		if event.ID == "" || event.Name == "" {
			return errors.New("permission identity missing")
		}
	case UserInputRequested:
		if event.ID == "" || event.Question == nil {
			return errors.New("user input identity and request required")
		}
		if err := event.Question.Validate(); err != nil {
			return err
		}
	case InteractionResolved:
		if event.ID == "" || (event.Name != "permission" && event.Name != "user_input") {
			return errors.New("resolved interaction requires its identity and kind")
		}
		if event.Resolution != nil {
			if err := event.Resolution.Validate(event.Name); err != nil {
				return err
			}
		}
	case ContextUpdated:
		if event.Context == nil {
			return errors.New("context update requires its report")
		}
		if err := event.Context.Validate(); err != nil {
			return err
		}
	case InputDelivered:
		if (Interjection{ID: event.ID, Text: event.Text}).Validate() != nil {
			return errors.New("delivered input requires its bounded interjection identity and text")
		}
	case Error:
		if event.Text == "" {
			return errors.New("error detail missing")
		}
		s.Fatal = !event.Recoverable
	case Completed:
		if len(s.tools) != 0 {
			return errors.New("completion left tools running")
		}
		if event.Outcome != Succeeded && event.Outcome != Failed && event.Outcome != Cancelled && event.Outcome != Interrupted && event.Outcome != Waiting {
			return errors.New("unknown completion outcome")
		}
		if s.Fatal && (event.Outcome == Succeeded || event.Outcome == Waiting) {
			return errors.New("fatal engine falsely completed successfully")
		}
		if event.NativeTurn != "" && !nativeID(event.NativeTurn) {
			return errors.New("native turn identity is not bounded")
		}
		if event.Outcome == Waiting {
			if !s.Started || event.Wait == nil || event.Wait.Validate() != nil {
				return errors.New("waiting requires an actual started session and durable checkpoint")
			}
		} else if event.Wait != nil {
			return errors.New("checkpoint only belongs to a waiting outcome")
		}
		s.Terminal = true
	default:
		return fmt.Errorf("unknown engine event %q", event.Kind)
	}
	return nil
}
