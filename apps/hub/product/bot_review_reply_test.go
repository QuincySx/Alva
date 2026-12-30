package product

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBotReviewReplySchemaRequiresWholeGuide(t *testing.T) {
	auto := &TeamTool{reply: &reviewReply{}}
	var schema struct {
		Properties map[string]struct{ Enum []string }
		Required   []string
	}
	if err := json.Unmarshal(auto.ParametersSchema(), &schema); err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(schema.Properties["action"].Enum, []string{"guide"}) || len(schema.Required) != 4 {
		t.Fatalf("complete, guide-only schema required: %s", auto.ParametersSchema())
	}
	for _, k := range []string{"action", "check_id", "decision", "body"} {
		_, ok := schema.Properties[k]
		if !ok || !slices.Contains(schema.Required, k) {
			t.Fatalf("%s must be required on review wake", k)
		}
	}
	for _, t1 := range []*TeamTool{{}, {workerTeam: "t", step: &workerReview{assignment: hub.WorkerReview{Supervise: true, TaskID: "supervisor"}}}} {
		if !strings.Contains(string(t1.ParametersSchema()), `"review"`) {
			t.Fatal("lost on-demand review")
		}
	}
}

func TestBotReviewReplyRequiresMatchingTurnAndLastReceipt(t *testing.T) {
	for _, mode := range []string{"accepted", "unapproved", "other-run", "other-session", "new-input", "batch", "other-call", "denied", "other-check", "another-worker"} {
		t.Run(mode, func(t *testing.T) {
			key := reviewTeam{lead: "lead", team: "team"}
			var split botSplitChat
			defer split.close()
			r := &reviewReply{split: &split, native: "native"}
			ctx := t.Context()
			rt := abi.RuntimeContext{InvocationSessionID: r.native, RunID: "run"}
			if mode != "unapproved" {
				r.accepted(key, abi.ToolExecutionContext{RunID: rt.RunID, CallID: "call"}, teamArgs{Action: "guide", CheckID: "one", Body: "check sample"}, "name")
			}
			call := wire.ContentBlock{Kind: wire.ContentToolCall, ToolCall: &wire.ToolCall{ID: "call", Name: "hub_team"}}
			result, e := teamResult("call", map[string]string{"status": "answered", "check_id": "one"})
			if e != nil {
				t.Fatal(e)
			}
			req := abi.ModelRequest{Messages: []wire.Message{
				{Role: wire.RoleAssistant, Content: []wire.ContentBlock{call}},
				{Role: wire.RoleTool, Content: []wire.ContentBlock{{Kind: wire.ContentToolResult, ToolResult: &result}}},
			}}
			switch mode {
			case "other-run":
				rt.RunID = "new"
			case "other-session":
				rt.InvocationSessionID = "new"
			case "new-input":
				req.Messages = append(req.Messages, wire.TextMessage(wire.RoleUser, "stop"))
			case "batch":
				req.Messages[0].Content = append(req.Messages[0].Content, call)
			case "other-call":
				result.CallID = "different"
			case "denied":
				result.IsError = true
			case "other-check":
				result.Content[0].Text = `{"status":"answered","check_id":"two"}`
			case "another-worker":
				ready, done := make(chan struct{}), make(chan struct{})
				go func() {
					defer close(done)
					_, _ = split.checkIn(ctx, reviewOwner{reviewTeam: key, worker: "two"}, "other", "need guidance", time.Minute, func() { close(ready) })
				}()
				<-ready
				defer func() { split.close(); <-done }()
			}
			paid := false
			var emitted []wire.StreamChunk
			err := r.WrapModel(ctx, rt, req, func(c wire.StreamChunk) error { emitted = append(emitted, c); return nil }, func(_ context.Context, _ abi.RuntimeContext, next abi.ModelRequest, _ func(wire.StreamChunk) error) error {
				if mode == "another-worker" {
					if len(next.Messages) != len(req.Messages)+1 {
						t.Fatalf("missing next live brief")
					}
					msg := next.Messages[len(next.Messages)-1]
					if msg.Role != wire.RoleSystem || len(msg.Content) != 1 || !strings.Contains(msg.Content[0].Text, "need guidance") || strings.Contains(msg.Content[0].Text, "check sample") {
						t.Fatalf("unexpected brief %+v", msg)
					}
				} else if len(next.Messages) != len(req.Messages) {
					t.Fatal("unrelated follow-up changed")
				}
				paid = true
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "accepted" {
				if paid || len(emitted) != 2 || emitted[0].Text != "check sample" || emitted[1].Kind != wire.ChunkFinish {
					t.Fatal(paid, emitted)
				}
			} else if !paid || len(emitted) != 0 {
				t.Fatal("unexpected reuse", paid, emitted)
			}
		})
	}
}

func TestBotReviewReplyAllOrNothingAcrossWorkers(t *testing.T) {
	for _, mode := range []string{"accepted", "partial", "refused", "missing", "wrong-id", "unrelated", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			r := &reviewReply{split: &botSplitChat{}, native: "session"}
			rt := abi.RuntimeContext{InvocationSessionID: r.native, RunID: "work"}
			req := abi.ModelRequest{Messages: []wire.Message{{Role: wire.RoleAssistant}}}
			for _, id := range []string{"red", "blue"} {
				call := wire.ToolCall{ID: id, Name: "hub_team"}
				got, err := teamResult(id, map[string]string{"status": "answered", "check_id": "check-" + id})
				if err != nil {
					t.Fatal(err)
				}
				if id == "blue" {
					switch mode {
					case "refused":
						got.IsError = true
					case "wrong-id":
						got.CallID = "red"
					case "unrelated":
						call.Name = "other"
					case "duplicate":
						call.ID = "red"
					}
				}
				req.Messages[0].Content = append(req.Messages[0].Content, wire.ContentBlock{Kind: wire.ContentToolCall, ToolCall: &call})
				if mode != "missing" || id != "blue" {
					req.Messages = append(req.Messages, wire.Message{Role: wire.RoleTool, Content: []wire.ContentBlock{{Kind: wire.ContentToolResult, ToolResult: &got}}})
				}
			}
			// Approvals may resolve in a different order from the model calls.
			for _, id := range []string{"blue", "red"} {
				if mode == "partial" && id == "blue" {
					continue
				}
				r.accepted(reviewTeam{lead: "lead", team: "team"}, abi.ToolExecutionContext{RunID: rt.RunID, CallID: id}, teamArgs{CheckID: "check-" + id, Body: "use " + id}, id)
			}
			var text string
			sent := false
			err := r.WrapModel(t.Context(), rt, req, func(c wire.StreamChunk) error { text += c.Text; return nil }, func(context.Context, abi.RuntimeContext, abi.ModelRequest, func(wire.StreamChunk) error) error {
				sent = true
				return nil
			})
			if err != nil {
				t.Fatal(err)
			}
			if mode == "accepted" {
				if sent || text != "red · use red\n\nblue · use blue" {
					t.Fatalf("unnecessary request=%t, reply=%q", sent, text)
				}
			} else if !sent || text != "" {
				t.Fatalf("partial batch reused, reply=%q", text)
			}
		})
	}
}

func TestBotReviewReplyStopsBeforeAnotherRequestWhenLastBriefExpired(t *testing.T) {
	var split botSplitChat
	defer split.close()
	key := reviewTeam{lead: "lead", team: "team"}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	ready, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		_, _ = split.checkIn(ctx, reviewOwner{reviewTeam: key, worker: "waiting"}, "member", "sample", time.Minute, func() { close(ready) })
	}()
	<-ready
	reply := &reviewReply{split: &split, native: "native", leadRoom: key}
	rt := abi.RuntimeContext{InvocationSessionID: "native", RunID: "run"}
	calls := 0
	request := func() error {
		return reply.WrapModel(t.Context(), rt, abi.ModelRequest{}, nil, func(_ context.Context, _ abi.RuntimeContext, _ abi.ModelRequest, _ func(wire.StreamChunk) error) error {
			calls++
			return nil
		})
	}
	if err := request(); err != nil || calls != 1 {
		t.Fatal("active check", err, calls)
	}
	cancel()
	<-done
	if err := request(); !errors.Is(err, errStaleReview) || calls != 1 {
		t.Fatal("stale retry", err, calls)
	}
}
