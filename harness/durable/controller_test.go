package durable

import (
	"context"
	"encoding/json"
	"errors"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/extension/interaction"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type modelFunc func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error

func (fn modelFunc) Stream(ctx context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	return fn(ctx, r, emit)
}
func call(emit func(wire.StreamChunk) error, id, name, args string) error {
	if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: id, Name: name, Arguments: json.RawMessage(args)}}); err != nil {
		return err
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
}
func discard(abi.Event) error { return nil }
func controller(t *testing.T) (*Controller, *MemoryBackend) {
	t.Helper()
	b := NewMemoryBackend(t.Name())
	c, err := New(Config{Backend: b, TTL: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	return c, b
}
func assemble(t *testing.T, c *Controller, m abi.LanguageModel, tools ...abi.Tool) *core.Agent {
	t.Helper()
	b := core.NewBuilder(m, c.config.Backend.Log()).Plugin(c)
	for _, tool := range tools {
		b.Tool(tool)
	}
	a, err := b.Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	return a
}
func resolve(t *testing.T, c *Controller, r Request, value string) {
	t.Helper()
	if err := c.Resolve(t.Context(), Resolution{r.ID, r.Binding, json.RawMessage(value)}); err != nil {
		t.Fatal(err)
	}
}

func TestExternalWaitExitsThenDeliversExactlyOnce(t *testing.T) {
	c, b := controller(t)
	models := 0
	m := modelFunc(func(_ context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		models++
		if models == 1 {
			return call(emit, "external", "await_external", `{"request":{"job":"explicit-host-job"}}`)
		}
		if models != 2 || !strings.Contains(r.Messages[len(r.Messages)-1].Text(), `"answer":42`) {
			t.Fatal("external result missing/duplicated", models, r.Messages)
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
	})
	a := assemble(t, c, m)
	terminals := 0
	out, err := c.Start(t.Context(), a, []wire.Message{wire.TextMessage(wire.RoleUser, "work")}, func(e abi.Event) error {
		if e.Kind == abi.EventRunFailed || e.Kind == abi.EventRunCompleted {
			terminals++
		}
		return nil
	})
	if err != nil || !out.Suspended || len(out.Requests) != 1 || models != 1 || terminals != 0 {
		t.Fatal("wait pretended completion/failure", out, err, models, terminals)
	}
	r := out.Requests[0]
	if err := c.Resolve(t.Context(), Resolution{r.ID, "changed", json.RawMessage(`{"answer":42}`)}); err == nil {
		t.Fatal("unreviewed binding accepted")
	}
	resolve(t, c, r, `{"answer":42}`)
	resolve(t, c, r, `{"answer":42}`)
	if err := c.Resolve(t.Context(), Resolution{r.ID, r.Binding, json.RawMessage(`{"answer":43}`)}); err == nil {
		t.Fatal("resolved result overwritten")
	}
	out, err = c.Resume(t.Context(), a, func(e abi.Event) error {
		if e.Kind == abi.EventRunCompleted {
			if _, err := c.Snapshot(t.Context()); err != nil {
				t.Fatal(err)
			}
		}
		return nil
	})
	if err != nil || out.Suspended || models != 2 {
		t.Fatal(out, err, models)
	}
	if _, err := c.Resume(t.Context(), a, discard); err == nil || models != 2 {
		t.Fatal("resume replayed completed work", err, models)
	}
	messages, err := b.Log().Messages(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	deliveries := 0
	for _, m := range messages {
		if strings.Contains(m.Text(), `"durable_results"`) {
			deliveries++
		}
	}
	if deliveries != 1 {
		t.Fatal("external result delivered multiple times", deliveries)
	}
}

type guardedTool struct {
	guard    *security.Guard
	executed *int
}

func (*guardedTool) Name() string                            { return "side_effect" }
func (*guardedTool) Description() string                     { return "fixture explicit side effect" }
func (*guardedTool) ParametersSchema() json.RawMessage       { return json.RawMessage(`{"type":"object"}`) }
func (*guardedTool) Scheduling(wire.ToolCall) abi.Scheduling { return abi.Scheduling{} }
func (*guardedTool) DescribeEffect(wire.ToolCall) abi.Effect {
	return abi.Effect{Kind: abi.EffectUnknown, Description: "fixture mutation"}
}
func (*guardedTool) IsReadOnly(wire.ToolCall) bool { return false }
func (t *guardedTool) Execute(ctx context.Context, e abi.ToolExecutionContext, call wire.ToolCall) (wire.ToolResult, error) {
	if err := t.guard.Authorize(ctx, e, call, t.DescribeEffect(call)); err != nil {
		return wire.ToolResult{}, err
	}
	*t.executed++
	return wire.ToolResult{}, nil
}
func TestApprovalMatchesExactActionAndIsConsumedOnce(t *testing.T) {
	for _, changed := range []bool{false, true} {
		t.Run(map[bool]string{false: "once", true: "changed arguments"}[changed], func(t *testing.T) {
			c, _ := controller(t)
			executed, models := 0, 0
			// This fixture performs only a counter mutation and has no OS paths.
			// It also runs in WASIp1 with no filesystem preopens.
			workspace := "/workspace"
			if runtime.GOOS == "windows" {
				workspace = `C:\workspace`
			}
			guard, err := security.NewGuard(workspace, nil, nil, security.NewPermissionManager(security.Ask, c))
			if err != nil {
				t.Fatal(err)
			}
			tool := &guardedTool{guard: guard, executed: &executed}
			m := modelFunc(func(_ context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				models++
				if models == 2 {
					var delivery struct {
						Results []Request `json:"durable_results"`
						Notice  string
					}
					if err := json.Unmarshal([]byte(req.Messages[len(req.Messages)-1].Text()), &delivery); err != nil {
						t.Fatal(err)
					}
					if executed != 0 || len(delivery.Results) != 1 || delivery.Results[0].Kind != "approval" ||
						!strings.Contains(delivery.Notice, "result.allow=true") || !strings.Contains(delivery.Notice, "zero executions") ||
						!strings.Contains(delivery.Notice, "same tool") || !strings.Contains(delivery.Notice, "result.allow=false") {
						t.Fatalf("missing approval continuation policy before first execution: %q", delivery.Notice)
					}
				}
				args := `{"value":1}`
				if changed && models > 1 {
					args = `{"value":2}`
				}
				return call(emit, strings.Repeat("c", models), tool.Name(), args)
			})
			a := assemble(t, c, m, tool)
			out, err := c.Start(t.Context(), a, nil, discard)
			if err != nil || !out.Suspended || executed != 0 {
				t.Fatal(out, err, executed)
			}
			resolve(t, c, out.Requests[0], `{"allow":true}`)
			out, err = c.Resume(t.Context(), a, discard)
			want := 1
			if changed {
				want = 0
			}
			if err != nil || !out.Suspended || executed != want || len(out.Requests) != 1 {
				t.Fatal("approval broadened/replayed", out, err, executed)
			}
		})
	}
}
func TestQuestionAnswerSurvivesYieldWithoutAskingAgain(t *testing.T) {
	c, _ := controller(t)
	asks := 0
	tool, err := interaction.NewTool(interaction.ToolConfig{Handler: c})
	if err != nil {
		t.Fatal(err)
	}
	m := modelFunc(func(_ context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		asks++
		if asks < 3 {
			return call(emit, strings.Repeat("q", asks), tool.Name(), `{"question":"Pick","options":[{"label":"A"},{"label":"B"}]}`)
		}
		last := r.Messages[len(r.Messages)-1].Content[0].ToolResult
		if last == nil || !strings.Contains(last.Content[0].Text, `"text":"B"`) {
			t.Fatal("restored human answer missing", last)
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
	})
	a := assemble(t, c, m, tool)
	out, err := c.Start(t.Context(), a, nil, discard)
	if err != nil || !out.Suspended || asks != 1 {
		t.Fatal(out, err)
	}
	var source interaction.Question
	if json.Unmarshal(out.Requests[0].Payload, &source) != nil || source.ID == "" || source.RunID != out.Requests[0].RunID || source.CallID != out.Requests[0].CallID {
		t.Fatal("question source identity was fabricated", source, out.Requests)
	}
	if err := c.Resolve(t.Context(), Resolution{out.Requests[0].ID, out.Requests[0].Binding, json.RawMessage(`{"selected":[9]}`)}); err == nil {
		t.Fatal("invalid option accepted")
	}
	resolve(t, c, out.Requests[0], `{"selected":[2]}`)
	out, err = c.Resume(t.Context(), a, discard)
	if err != nil || out.Suspended || asks != 3 {
		t.Fatal(out, err, asks)
	}
}
func TestWaitExpiryAndInterruptedStateNeverReplay(t *testing.T) {
	c, b := controller(t)
	now := time.Now()
	c.config.Now = func() time.Time { return now }
	models := 0
	a := assemble(t, c, modelFunc(func(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		models++
		return call(emit, "c", "await_external", `{"request":{}}`)
	}))
	out, err := c.Start(t.Context(), a, nil, discard)
	if err != nil {
		t.Fatal(err)
	}
	now = now.Add(2 * time.Hour)
	if err := c.Resolve(t.Context(), Resolution{out.Requests[0].ID, out.Requests[0].Binding, json.RawMessage(`{}`)}); !errors.Is(err, ErrExpired) {
		t.Fatal(err)
	}
	if _, err := c.Resume(t.Context(), a, discard); !errors.Is(err, ErrExpired) || models != 1 {
		t.Fatal(err, models)
	}
	if err := c.Abandon(t.Context()); err != nil {
		t.Fatal(err)
	}
	s, _ := b.Load(t.Context())
	s.State.Status = Running
	if _, err := b.Commit(t.Context(), s.Revision, s.State, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(t.Context(), a, nil, discard); !errors.Is(err, ErrInterrupted) || models != 1 {
		t.Fatal("running state auto-replayed", err, models)
	}
}
func TestUnsupportedStateAndRawAgentAdmissionFailBeforeIO(t *testing.T) {
	c, b := controller(t)
	models := 0
	a := assemble(t, c, modelFunc(func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error { models++; return nil }))
	if err := a.Run(t.Context(), nil, discard); err == nil || models != 0 {
		t.Fatal("raw Agent bypassed wait owner", err, models)
	}
	b.snapshot.State.Version = 2
	if _, err := c.Start(t.Context(), a, nil, discard); err == nil || models != 0 {
		t.Fatal("unsupported checkpoint executed", err, models)
	}
}

func TestSuspensionNeverHidesActualCleanupFailure(t *testing.T) {
	c, _ := controller(t)
	failure := &abi.SessionError{Operation: "flush", SessionID: c.config.Backend.Log().ID(), Err: errors.New("disk unavailable")}
	m := modelFunc(func(_ context.Context, _ abi.ModelRequest, e func(wire.StreamChunk) error) error {
		return call(e, "c", "await_external", `{"request":{}}`)
	})
	a, err := core.NewBuilder(m, c.config.Backend.Log()).Plugin(c).Middleware(core.RunEnd("failed cleanup", func(context.Context, abi.RuntimeContext, error) error { return failure })).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Start(t.Context(), a, nil, discard)
	if !errors.Is(err, failure) || out.Suspended {
		t.Fatal("cleanup failure disguised as durable wait", out, err)
	}
	s, err := c.Snapshot(t.Context())
	if err != nil || s.State.Status != Interrupted {
		t.Fatal("invalid checkpoint after cleanup failure", s, err)
	}
	if onlySuspension(&abi.SessionError{Operation: "append", SessionID: "s", Err: &suspension{}}) {
		t.Fatal("typed commit failure became a suspension")
	}
}

func TestControllerRejectsNativeClaimRejectsGrantPlusRequestOverflowAndSettlesMaxIterationsExternalAsWaiting(t *testing.T) {
	// 1. native-run-claim middleware must be rejected before transitioning to Running.
	c, b := controller(t)
	aClaim, err := core.NewBuilder(modelFunc(func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error {
		return nil
	}), b.Log()).Plugin(c).Middleware(core.RunStart("native-run-claim", func(context.Context, abi.RuntimeContext) error {
		return nil
	})).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	if _, err := c.Start(t.Context(), aClaim, nil, discard); err == nil {
		t.Fatal("Controller admitted an Agent holding native-run-claim")
	}
	if s, err := c.Snapshot(t.Context()); err != nil || s.State.Status != Idle {
		t.Fatalf("native-run-claim error polluted durable state: %+v err=%v", s, err)
	}

	// 2. Grants + Requests total >= 16 is rejected early in enqueue.
	c, b = controller(t)
	s, _ := b.Load(t.Context())
	for i := 0; i < 15; i++ {
		req, err := newRequest("approval", "r1", strings.Repeat("a", i+1), json.RawMessage(`{"SessionID":"s","ToolName":"t","ArgumentsSHA256":"`+strings.Repeat("0", 64)+`"}`), c.config.Now().Add(time.Hour))
		if err != nil {
			t.Fatal(err)
		}
		req.Result = json.RawMessage(`{"allow":true}`)
		s.State.Grants = append(s.State.Grants, req)
	}
	s.State.Status = Waiting
	reqWaiting, err := newRequest("external", "r1", "w0", json.RawMessage(`{}`), c.config.Now().Add(time.Hour))
	if err != nil {
		t.Fatal(err)
	}
	reqWaiting.Result = json.RawMessage(`{"ok":true}`)
	s.State.Requests = []Request{reqWaiting}
	if _, err := b.Commit(t.Context(), s.Revision, s.State, nil); err != nil {
		t.Fatal(err)
	}
	mOverflow := modelFunc(func(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: "e1", Name: "await_external", Arguments: json.RawMessage(`{"request":{}}`)}}); err != nil {
			return err
		}
		return call(emit, "e2", "await_external", `{"request":{}}`)
	})
	aOverflow := assemble(t, c, mOverflow)
	if _, err := c.Resume(t.Context(), aOverflow, discard); err == nil {
		t.Fatal("enqueue exceeded grants+requests=16 budget")
	}

	// 3. MaxIterations == 1 after await_external settles as Waiting, not Interrupted.
	c, b = controller(t)
	aMax, err := core.NewBuilder(modelFunc(func(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		return call(emit, "ext-1", "await_external", `{"request":{"job":"one-shot"}}`)
	}), b.Log()).Plugin(c).MaxIterations(1).Build(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	out, err := c.Start(t.Context(), aMax, []wire.Message{wire.TextMessage(wire.RoleUser, "go")}, discard)
	if err != nil || !out.Suspended || len(out.Requests) != 1 {
		t.Fatalf("MaxIterations=1 await_external did not settle Waiting: out=%+v err=%v", out, err)
	}
	if snap, err := c.Snapshot(t.Context()); err != nil || snap.State.Status != Waiting {
		t.Fatalf("MaxIterations=1 left state non-Waiting: %+v err=%v", snap, err)
	}
}

func TestMemoryBackendProjectsLargeDeliveryWithReferences(t *testing.T) {
	b := NewMemoryBackend("mem-ref")
	refs, err := agentcontext.NewMemoryReferences("mem-ref", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	c, err := New(Config{Backend: b, TTL: time.Hour, References: refs})
	if err != nil {
		t.Fatal(err)
	}
	largePayload := strings.Repeat("delivery-data-", 400)
	models := 0
	m := modelFunc(func(_ context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
		models++
		if models == 1 {
			return call(emit, "ext", "await_external", `{"request":{"job":"large"}}`)
		}
		last := r.Messages[len(r.Messages)-1]
		if len(last.Content) != 2 || last.Content[1].Kind != wire.ContentReference || last.Content[1].Reference == nil {
			t.Fatalf("expected reference-projected delivery, got %+v", last.Content)
		}
		return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
	})
	a := assemble(t, c, m)
	out, err := c.Start(t.Context(), a, []wire.Message{wire.TextMessage(wire.RoleUser, "go")}, discard)
	if err != nil || !out.Suspended || len(out.Requests) != 1 {
		t.Fatal(out, err)
	}
	resolveJSON, _ := json.Marshal(map[string]string{"payload": largePayload})
	resolve(t, c, out.Requests[0], string(resolveJSON))
	out, err = c.Resume(t.Context(), a, discard)
	if err != nil || out.Suspended || models != 2 {
		t.Fatal(out, err, models)
	}
	messages, err := b.Log().Messages(t.Context())
	if err != nil || len(messages) < 1 {
		t.Fatal(err)
	}
	var ref *wire.Reference
	for _, msg := range messages {
		if strings.Contains(msg.Text(), largePayload) {
			t.Fatal("large delivery text stayed inline")
		}
		for _, block := range msg.Content {
			if block.Kind == wire.ContentReference && block.Reference != nil {
				ref = block.Reference
			}
		}
	}
	if ref == nil {
		t.Fatal("projected reference missing from log")
	}
	page, err := refs.ReadText(t.Context(), ref.URI, 0, agentcontext.MaxTextPageBytes)
	if err != nil || !strings.Contains(page.Text, largePayload[:100]) {
		t.Fatalf("referenced payload unreadable: %+v err=%v", page, err)
	}
}

func TestProjectDeliveryMessagesPreservesOtherBlocks(t *testing.T) {
	refs, err := agentcontext.NewMemoryReferences("delivery-other", 1<<20)
	if err != nil {
		t.Fatal(err)
	}
	other, err := refs.StoreText(t.Context(), "other explicit evidence")
	if err != nil {
		t.Fatal(err)
	}
	large := strings.Repeat("delivery-data-", 400)
	input := []wire.Message{{
		Role: wire.RoleUser,
		Content: []wire.ContentBlock{
			{Kind: wire.ContentText, Text: "small prefix"},
			{Kind: wire.ContentText, Text: large},
			{Kind: wire.ContentReference, Reference: &other},
		},
	}}
	projected, err := projectDeliveryMessages(t.Context(), refs, input)
	if err != nil {
		t.Fatal(err)
	}
	if len(projected) != 1 || len(projected[0].Content) != 4 {
		t.Fatalf("unexpected block count: %+v", projected)
	}
	if projected[0].Content[0].Text != "small prefix" || projected[0].Content[2].Kind != wire.ContentReference || projected[0].Content[3].Reference.URI != other.URI {
		t.Fatalf("non-large or existing reference blocks were dropped: %+v", projected[0].Content)
	}
}
