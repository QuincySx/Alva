package product

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// A coordinator auto-wake serves only its live checkpoints. An ordinary
// user turn retains the coordinator's original tools, context and follow-up.
type reviewReply struct {
	split  *botSplitChat
	native string
	mu     sync.Mutex
	last   acceptedGuide
}

type acceptedGuide struct {
	key                    reviewTeam
	run, call, check, text string
}

func (*reviewReply) Name() string { return "hub-live-review" }

func (*reviewReply) BeforeModel(_ context.Context, _ abi.RuntimeContext, req *abi.ModelRequest) error {
	if !req.Config.AllowsTool("hub_team") {
		return errors.New("the lead cannot use team guidance in this session")
	}
	for _, def := range req.Tools {
		if def.Name == "hub_team" {
			req.Tools = []wire.ToolDefinition{def}
			req.Config.AllowedTools = []string{"hub_team"}
			return nil
		}
	}
	return errors.New("the lead is missing its team tool")
}

func (r *reviewReply) accepted(key reviewTeam, e abi.ToolExecutionContext, a teamArgs) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.last = acceptedGuide{key, e.RunID, e.CallID, a.CheckID, strings.TrimSpace(a.Body)}
}

// Only reuse the lead's own model-authored reply after the matching success
// was committed. A veto, intervening input, other run or outstanding question
// still needs normal processing. Never synthesize a usage or delivery event.
func (r *reviewReply) WrapModel(ctx context.Context, rt abi.RuntimeContext, req abi.ModelRequest, emit func(wire.StreamChunk) error, next abi.ModelFunc) error {
	r.mu.Lock()
	last := r.last
	r.mu.Unlock()
	if rt.InvocationSessionID != r.native || rt.RunID == "" || last.run != rt.RunID || !last.matches(req.Messages) {
		return next(ctx, rt, req, emit)
	}
	p, err := r.split.review(ctx, last.key, 0)
	if err != nil {
		return err
	}
	if len(p.Checks) > 0 {
		return next(ctx, rt, req, emit)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: last.text}); err != nil {
		return err
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
}

func (a acceptedGuide) matches(messages []wire.Message) bool {
	if a.call == "" || a.check == "" || a.text == "" || len(messages) < 2 {
		return false
	}
	last := messages[len(messages)-1]
	if last.Role != wire.RoleTool || len(last.Content) != 1 {
		return false
	}
	result := last.Content[0].ToolResult
	if result == nil || result.IsError || result.CallID != a.call || len(result.Content) != 1 {
		return false
	}
	var ack struct {
		Status  string `json:"status"`
		CheckID string `json:"check_id"`
	}
	if json.Unmarshal([]byte(result.Content[0].Text), &ack) != nil || ack.Status != "answered" || ack.CheckID != a.check {
		return false
	}
	// Multiple calls in a batch may include failures or other work.
	msg := messages[len(messages)-2]
	if msg.Role != wire.RoleAssistant {
		return false
	}
	matched := false
	for _, c := range msg.Content {
		if c.ToolCall != nil {
			if matched || c.ToolCall.ID != a.call || c.ToolCall.Name != "hub_team" {
				return false
			}
			matched = true
		}
	}
	return matched
}
