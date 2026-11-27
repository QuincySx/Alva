// INPUT: Direct kernel context systems, conversation read faults and cancellation-aware lifecycle probes
// OUTPUT: Invalid executable context rejection and run cancellation/error identity through synchronous settlement
// POS: [L2 kernel runtime] Direct kernel entry validates executable context and preserves actual failure causes without depending on Agent assembly.
package core

import (
	"context"
	"errors"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type namedContext struct{}

func (namedContext) Name() string { return "direct-kernel-context" }

type absentContextHooks struct{ abi.ContextHooks }
type absentContextHandle struct{ abi.ContextHandle }
type absentContextApply struct{ abi.ContextApply }
type absentContextCounter struct{ abi.TokenCounter }

func TestDirectKernelRejectsTypedNilContextParts(t *testing.T) {
	for _, system := range []*abi.ContextSystem{
		{Hooks: (*absentContextHooks)(nil), Handle: absentContextHandle{}},
		{Hooks: namedContext{}, Handle: (*absentContextHandle)(nil)},
		{Hooks: namedContext{}, Handle: absentContextHandle{}, Apply: (*absentContextApply)(nil)},
		{Hooks: namedContext{}, Handle: absentContextHandle{}, Counter: (*absentContextCounter)(nil)},
	} {
		if err := NewContextRuntime("root", system).Bootstrap(t.Context()); err == nil {
			t.Fatal("direct kernel admitted a missing executable context part")
		}
	}
}

type absentDisposeHooks struct{ calls int }

func (*absentDisposeHooks) Name() string { return "missing-lifecycle" }
func (hooks *absentDisposeHooks) Dispose(context.Context) error {
	hooks.calls++
	return nil
}

func TestInvalidContextNeverInvokesLifecycleAfterBootstrapFailure(t *testing.T) {
	system := &abi.ContextSystem{Hooks: (*absentDisposeHooks)(nil), Handle: absentContextHandle{}}
	runtime := NewContextRuntime("invalid-lifecycle", system)
	defer func() {
		if recovered := recover(); recovered != nil {
			t.Fatal("invalid executable invoked after failed bootstrap", recovered)
		}
	}()
	if err := runtime.Bootstrap(t.Context()); err == nil {
		t.Fatal("invalid bootstrap admitted")
	}
	if err := runtime.OnMessage(t.Context(), wire.TextMessage(wire.RoleUser, "must not ingest")); err == nil {
		t.Fatal("invalid ingest admitted")
	}
	if _, _, err := runtime.Prepare(t.Context(), nil, nil); err == nil {
		t.Fatal("invalid prepare admitted")
	}
	if err := runtime.AfterTurn(t.Context()); err == nil {
		t.Fatal("invalid after-turn admitted")
	}
	if err := runtime.Dispose(t.Context()); err == nil {
		t.Fatal("invalid dispose admitted")
	}
}

type preflightHooks struct{ calls *int }

func (preflightHooks) Name() string { return "preflight-side-effect-probe" }
func (hook preflightHooks) OnRunStart(context.Context, abi.RuntimeContext) error {
	*hook.calls++
	return nil
}
func (hook preflightHooks) OnRunEnd(context.Context, abi.RuntimeContext, error) error {
	*hook.calls++
	return nil
}

type absentRunMiddleware struct {
	abi.Middleware
	abi.RunStartHook
	abi.RunEndHook
}

func TestDirectLoopRejectsMissingContributionsBeforeLifecycle(t *testing.T) {
	for _, name := range []string{"nil-middleware", "typed-nil-middleware", "invalid-context", "zero-state"} {
		t.Run(name, func(t *testing.T) {
			defer func() {
				if recovered := recover(); recovered != nil {
					t.Fatal("invalid direct-loop config invoked a missing implementation", recovered)
				}
			}()
			calls, events := 0, 0
			config := RunConfig{State: testState(t, "preflight"), Middleware: []abi.Middleware{preflightHooks{&calls}}}
			switch name {
			case "nil-middleware":
				config.Middleware = append(config.Middleware, nil)
			case "typed-nil-middleware":
				config.Middleware = append(config.Middleware, (*absentRunMiddleware)(nil))
			case "invalid-context":
				config.ContextSystem = &abi.ContextSystem{Hooks: (*absentDisposeHooks)(nil), Handle: absentContextHandle{}}
			case "zero-state":
				config.State = &abi.AgentState{}
			}
			err := (DefaultAgentLoop{}).Run(t.Context(), config, nil, func(abi.Event) error { events++; return nil })
			if err == nil || calls != 0 || events != 0 {
				t.Fatal("invalid config reached lifecycle side effects or emitted execution", calls, events, err)
			}
		})
	}
}

type contextSourceFunc func(context.Context, abi.ConversationReader) ([]wire.Message, error)

func (fn contextSourceFunc) Load(ctx context.Context, reader abi.ConversationReader) ([]wire.Message, error) {
	return fn(ctx, reader)
}

type sourceReader struct{ messages int }

func (*sourceReader) ID() string { return "source-session" }
func (reader *sourceReader) Messages(context.Context) ([]wire.Message, error) {
	reader.messages++
	return []wire.Message{wire.TextMessage(wire.RoleUser, "full history")}, nil
}
func (*sourceReader) Flush(context.Context) error { return nil }
func (*sourceReader) AppendRecords(context.Context, []abi.SessionRecord) ([]abi.SessionRecord, error) {
	panic("source obtained append authority")
}

type missingContextSource struct{ abi.ContextSource }

func TestContextSourceHasBoundReaderAndOwnedWorkingView(t *testing.T) {
	reader := &sourceReader{}
	original := []wire.Message{wire.TextMessage(wire.RoleUser, "bounded view")}
	source := contextSourceFunc(func(_ context.Context, bound abi.ConversationReader) ([]wire.Message, error) {
		if bound.ID() != reader.ID() {
			t.Fatal("session identity lost")
		}
		if _, mutable := bound.(abi.ConversationLog); mutable {
			t.Fatal("source received write authority")
		}
		return original, nil
	})
	messages, err := NewContextRuntime(reader.ID(), nil).Load(t.Context(), reader, source)
	if err != nil || reader.messages != 0 || len(messages) != 1 {
		t.Fatal(messages, err, reader.messages)
	}
	messages[0].Content[0].Text = "mutated"
	if original[0].Text() != "bounded view" {
		t.Fatal("source view aliased runtime")
	}
}
func TestContextSourceErrorsNeverFallBackToFullHistory(t *testing.T) {
	reader := &sourceReader{}
	failure := errors.New("source unavailable")
	for _, source := range []abi.ContextSource{contextSourceFunc(func(context.Context, abi.ConversationReader) ([]wire.Message, error) { return nil, failure }), (*missingContextSource)(nil), contextSourceFunc(func(context.Context, abi.ConversationReader) ([]wire.Message, error) {
		return []wire.Message{{Role: "invalid"}}, nil
	})} {
		if _, err := NewContextRuntime(reader.ID(), nil).Load(t.Context(), reader, source); err == nil {
			t.Fatal("invalid source accepted")
		}
	}
	if reader.messages != 0 {
		t.Fatal("source failure read full history")
	}
	if _, err := NewContextRuntime("foreign", nil).Load(t.Context(), reader, nil); err == nil {
		t.Fatal("foreign reader accepted")
	}
	messages, err := NewContextRuntime(reader.ID(), nil).Load(t.Context(), reader, nil)
	if err != nil || len(messages) != 1 || reader.messages != 1 {
		t.Fatal("default reader path changed", messages, err)
	}
}

type cancellationReadLog struct {
	fixtureLog
	cancel  func()
	failure error
	flushes int
}

func (log *cancellationReadLog) Messages(context.Context) ([]wire.Message, error) {
	if log.cancel != nil {
		log.cancel()
	}
	return nil, log.failure
}
func (*cancellationReadLog) AppendRecords(_ context.Context, records []abi.SessionRecord) ([]abi.SessionRecord, error) {
	return records, nil
}
func (log *cancellationReadLog) Flush(ctx context.Context) error {
	log.flushes++
	return ctx.Err()
}

type cancellationEndHook struct {
	observed error
	end      func()
	context  error
}

func (*cancellationEndHook) Name() string { return "cancellation-end-probe" }
func (hook *cancellationEndHook) OnRunEnd(ctx context.Context, _ abi.RuntimeContext, err error) error {
	hook.observed, hook.context = err, ctx.Err()
	if hook.end != nil {
		hook.end()
	}
	return nil
}

type finishedModel struct{}

func (finishedModel) Stream(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
}

func TestConversationReadFailureRetainsRunCancellationAndCause(t *testing.T) {
	failure := errors.New("backend interrupted conversation read")
	cause := errors.New("owner stopped this run")
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	log := &cancellationReadLog{fixtureLog: "cancelled-read", cancel: func() { cancel(cause) }, failure: failure}
	state, err := abi.NewAgentState(fixtureModel{}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	hook := &cancellationEndHook{}
	err = (DefaultAgentLoop{}).Run(ctx, RunConfig{State: state, Middleware: []abi.Middleware{hook}}, nil, func(abi.Event) error { return nil })
	for _, want := range []error{failure, context.Canceled, cause} {
		if !errors.Is(err, want) || !errors.Is(hook.observed, want) {
			t.Fatalf("run/end hook lost %v: returned=%v observed=%v", want, err, hook.observed)
		}
	}
	var sessionErr *abi.SessionError
	if !errors.As(err, &sessionErr) || sessionErr.Operation != "messages" || hook.context != nil || log.flushes != 1 {
		t.Fatal("cancelled read did not retain session evidence and settle with a live cleanup context", err, hook.context, log.flushes)
	}
}

func TestSuccessfulRunIsNotFailedByCancellationDuringSettlement(t *testing.T) {
	ctx, cancel := context.WithCancelCause(t.Context())
	defer cancel(nil)
	log := &cancellationReadLog{fixtureLog: "successful-read"}
	state, err := abi.NewAgentState(finishedModel{}, log, nil)
	if err != nil {
		t.Fatal(err)
	}
	hook := &cancellationEndHook{end: func() { cancel(errors.New("late owner cancellation")) }}
	err = (DefaultAgentLoop{}).Run(ctx, RunConfig{State: state, Middleware: []abi.Middleware{hook}}, nil, func(abi.Event) error { return nil })
	if err != nil || hook.observed != nil || hook.context != nil || ctx.Err() == nil || log.flushes != 1 {
		t.Fatal("settled success changed after late cancellation", err, hook.observed, hook.context, log.flushes)
	}
}

type probeContextHooks struct {
	ingestedIDs []string
	assembled   []abi.ContextEntry
	afterTurns  int
	modifyTo    *wire.Message
}

func (probeContextHooks) Name() string { return "probe-context" }
func (h *probeContextHooks) Ingest(_ context.Context, _ abi.ContextHandle, _ string, entry abi.ContextEntry) (abi.IngestAction, error) {
	h.ingestedIDs = append(h.ingestedIDs, entry.ID)
	if h.modifyTo != nil {
		return abi.IngestAction{Kind: abi.IngestModify, Message: h.modifyTo}, nil
	}
	return abi.IngestAction{Kind: abi.IngestKeep}, nil
}
func (h *probeContextHooks) OnMessage(_ context.Context, _ abi.ContextHandle, _ string, message wire.Message) ([]abi.Injection, error) {
	return []abi.Injection{{Kind: abi.InjectMessage, Message: &wire.Message{Role: wire.RoleUser, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "injected-" + message.ID}}}}}, nil
}
func (h *probeContextHooks) Assemble(_ context.Context, _ abi.ContextHandle, _ string, entries []abi.ContextEntry, _ int) ([]abi.ContextEntry, error) {
	h.assembled = append([]abi.ContextEntry(nil), entries...)
	return entries, nil
}
func (h *probeContextHooks) AfterTurn(context.Context, abi.ContextHandle, string) error {
	h.afterTurns++
	return nil
}

type probeContextHandle struct{ abi.ContextHandle }

func (probeContextHandle) InjectMessage(string, abi.ContextLayer, wire.Message) error { return nil }
func (probeContextHandle) TagPriority(string, string, abi.Priority) error             { return nil }
func (probeContextHandle) ReadMessage(string, string) (abi.ContextEntry, bool) {
	return abi.ContextEntry{}, false
}
func (probeContextHandle) Budget(string) abi.BudgetInfo { return abi.BudgetInfo{BudgetTokens: 10000} }

type probeContextApply struct{}

func (probeContextApply) ApplyInjections(_ context.Context, injections []abi.Injection, _ *[]string, messages *[]wire.Message) error {
	for _, inj := range injections {
		if inj.Kind == abi.InjectMessage && inj.Message != nil {
			*messages = append(*messages, *inj.Message)
		}
	}
	return nil
}
func (probeContextApply) ApplyCompressions(context.Context, []abi.CompressAction, *[]wire.Message, abi.ContextHandle, string) error {
	return nil
}

func TestContextRuntimeAssignsIDsAndChecksCancellationAndIngestModify(t *testing.T) {
	hooks := &probeContextHooks{}
	system := &abi.ContextSystem{Hooks: hooks, Handle: probeContextHandle{}, Apply: probeContextApply{}}
	rt := NewContextRuntime("agent", system)

	if err := rt.OnMessage(t.Context(), wire.TextMessage(wire.RoleUser, "hello")); err != nil {
		t.Fatal(err)
	}
	if len(hooks.ingestedIDs) != 1 || hooks.ingestedIDs[0] == "" {
		t.Fatalf("expected OnMessage to assign non-empty ID, got %v", hooks.ingestedIDs)
	}
	_, working, err := rt.Prepare(t.Context(), []string{"sys"}, []wire.Message{wire.TextMessage(wire.RoleUser, "hello")})
	if err != nil {
		t.Fatal(err)
	}
	if len(working) != 2 || len(hooks.assembled) != 2 || hooks.assembled[1].ID == "" {
		t.Fatalf("expected post-ApplyInjections ID assignment, assembled=%+v", hooks.assembled)
	}

	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := rt.Prepare(canceled, nil, nil); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected Prepare to reject canceled ctx, got %v", err)
	}
	if err := rt.AfterTurn(canceled); !errors.Is(err, context.Canceled) || hooks.afterTurns != 0 {
		t.Fatalf("expected AfterTurn to reject canceled ctx before hook, got err=%v calls=%d", err, hooks.afterTurns)
	}

	invalidMsg := wire.Message{Role: wire.Role("bogus")}
	hooks.modifyTo = &invalidMsg
	if err := rt.OnMessage(t.Context(), wire.TextMessage(wire.RoleUser, "bad")); err == nil {
		t.Fatal("expected IngestModify with invalid message to fail")
	}
}
