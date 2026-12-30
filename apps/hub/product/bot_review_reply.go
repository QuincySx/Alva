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
	split    *botSplitChat
	native   string
	leadRoom reviewTeam
	mu       sync.Mutex
	batch    []acceptedGuide
}

type acceptedGuide struct {
	key                          reviewTeam
	run, call, check, name, text string
}

func (*reviewReply) Name() string { return "hub-live-review" }

func (*reviewReply) BeforeModel(_ context.Context, _ abi.RuntimeContext, req *abi.ModelRequest) error {
	return restrictTeamModel(req)
}

func restrictTeamModel(req *abi.ModelRequest) error {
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

func (r *reviewReply) accepted(key reviewTeam, e abi.ToolExecutionContext, a teamArgs, name string) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.batch = append(r.batch, acceptedGuide{key, e.RunID, e.CallID, a.CheckID, shortText(strings.Join(strings.Fields(name), " "), 48), strings.TrimSpace(a.Body)})
}

// Only reuse the lead's own model-authored reply after the matching success
// was committed. A veto, intervening input, other run or outstanding question
// still needs normal processing. Never synthesize a usage or delivery event.
func (r *reviewReply) WrapModel(ctx context.Context, rt abi.RuntimeContext, req abi.ModelRequest, emit func(wire.StreamChunk) error, next abi.ModelFunc) error {
	r.mu.Lock()
	batch := r.batch
	r.batch = nil
	r.mu.Unlock()
	if rt.InvocationSessionID != r.native || rt.RunID == "" {
		return next(ctx, rt, req, emit)
	}
	text := approvedBatchReply(rt.RunID, batch, req.Messages)
	if text == "" {
		// A malformed guide or denied approval can outlive the worker
		// that requested it. Do not spend another round on an empty
		// wake. Supervisors wait for their reports in workerReview.
		if r.leadRoom.lead != "" {
			page, err := r.split.review(ctx, r.leadRoom, 0)
			if err != nil {
				return err
			}
			if len(page.Checks) == 0 {
				return errStaleReview
			}
		}
		return next(ctx, rt, req, emit)
	}
	p, err := r.split.review(ctx, batch[0].key, 0)
	if err != nil {
		return err
	}
	if len(p.Checks) > 0 {
		// A lead wake has only the guide action. Refresh its bounded
		// page after an accepted batch. Supervisors already receive
		// their live reports in workerReview.BeforeModel.
		if batch[0].key.supervisor == "" {
			prompt, err := reviewWakePrompt(p)
			if err != nil {
				return err
			}
			req.Messages = append(req.Messages, wire.TextMessage(wire.RoleSystem, prompt))
		}
		return next(ctx, rt, req, emit)
	}
	if err = ctx.Err(); err != nil {
		return err
	}
	if err = emit(wire.StreamChunk{Kind: wire.ChunkText, Text: text}); err != nil {
		return err
	}
	return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: "stop"})
}

// Match exactly the last assistant batch and its ordered receipts. Never
// scan prior turns or combine a partial approval with an unanswered call.
func approvedBatchReply(run string, batch []acceptedGuide, messages []wire.Message) string {
	n := len(batch)
	if n == 0 || len(messages) <= n {
		return ""
	}
	calls := messages[len(messages)-n-1]
	if calls.Role != wire.RoleAssistant {
		return ""
	}
	byID := make(map[string]acceptedGuide, n)
	for _, a := range batch {
		if a.key != batch[0].key || a.run != run || a.call == "" || a.check == "" || a.text == "" {
			return ""
		}
		byID[a.call] = a
	}
	replies := make([]string, 0, n)
	for _, c := range calls.Content {
		if c.ToolCall == nil {
			continue
		}
		if c.Kind != wire.ContentToolCall || c.ToolCall.Name != "hub_team" || len(replies) == n {
			return ""
		}
		a, ok := byID[c.ToolCall.ID]
		if !ok || !a.matches(messages[len(messages)-n+len(replies)]) {
			return ""
		}
		delete(byID, a.call)
		text := a.text
		if n > 1 && a.name != "" {
			text = a.name + " · " + text
		}
		replies = append(replies, text)
	}
	if len(replies) != n {
		return ""
	}
	return strings.Join(replies, "\n\n")
}

func (a acceptedGuide) matches(last wire.Message) bool {
	if last.Role != wire.RoleTool || len(last.Content) != 1 || last.Content[0].Kind != wire.ContentToolResult {
		return false
	}
	result := last.Content[0].ToolResult
	if result == nil || result.IsError || result.CallID != a.call || len(result.Content) != 1 || result.Content[0].Kind != wire.ContentText {
		return false
	}
	var ack struct {
		Status  string `json:"status"`
		CheckID string `json:"check_id"`
	}
	return json.Unmarshal([]byte(result.Content[0].Text), &ack) == nil && ack.Status == "answered" && ack.CheckID == a.check
}
