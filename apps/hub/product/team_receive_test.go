package product

import (
	"context"
	"encoding/json"
	"errors"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestTeamReceiveOneReadWaitsForTheRightMailbox(t *testing.T) {
	f := newChannelFixture(t)
	a := f.actor(t, f.a)
	ctx := t.Context()
	rr := make(chan error, 1)
	go func() {
		for _, to := range []string{f.b.ID, hub.TeamLead, f.a.ID} {
			select {
			case <-ctx.Done():
				rr <- ctx.Err()
				return
			case <-time.After(45 * time.Millisecond):
			}
			if _, err := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, hub.TeamLead, to, "批次 131", "只给 "+to); err != nil {
				rr <- err
				return
			}
		}
		rr <- nil
	}()
	body := a.call(t, map[string]any{"action": "messages", "timeout_ms": 2000}, true)
	if err := <-rr; err != nil {
		t.Fatal(err)
	}
	var page teamMailPage
	if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Messages) != 1 || page.Messages[0].Body != "只给 "+f.a.ID || page.Next != page.Messages[0].Sequence || page.HasMore {
		t.Fatal("an empty or unrelated page required a second model call", body, err)
	}
	if a.approvals != 0 || a.calls != 1 {
		t.Fatal(a.calls, a.approvals)
	}
	res := a.call(t, map[string]any{"action": "messages", "timeout_ms": 50, "after": page.Next}, true)
	var empty struct {
		Status   string
		Next     uint64
		Messages []hub.TeamMessage
	}
	if err := json.Unmarshal([]byte(res), &empty); err != nil || empty.Status != "timeout" || empty.Next != page.Next || len(empty.Messages) != 0 {
		t.Fatal("empty receive did not report timeout", res)
	}
	a.call(t, map[string]any{"action": "messages", "to_worker_id": f.b.ID, "timeout_ms": 2000}, false)
	latest, e := f.mb.PostTeamMessage(ctx, f.lead.ID, f.team, f.b.ID, "", "all", "下一批 22")
	if e != nil {
		t.Fatal(e)
	}
	res = a.call(t, map[string]any{"action": "messages", "timeout_ms": 2000, "after": page.Next}, true)
	if e = json.Unmarshal([]byte(res), &page); e != nil || len(page.Messages) != 1 || page.Messages[0].ID != latest.ID || page.Next != latest.Sequence {
		t.Fatal("lost earlier delivery", res, e)
	}
}

func TestTeamReceiveWaitCancelsWithoutLeavingAnotherOwner(t *testing.T) {
	f := newChannelFixture(t)
	a := f.actor(t, f.a)
	ctx, cancel := context.WithTimeout(t.Context(), 125*time.Millisecond)
	defer cancel()
	id := "cancel-mail"
	_, err := a.tool.Execute(ctx, abi.ToolExecutionContext{SessionID: a.tool.NativeID, RunID: "mail-cancel-run", CallID: id, ActualTool: a.tool}, wire.ToolCall{ID: id, Name: "hub_team", Arguments: json.RawMessage(`{"action":"messages","timeout_ms":20000}`)})
	if !errors.Is(err, context.DeadlineExceeded) || a.approvals != 0 {
		t.Fatal("wait owner must honor cancellation", err)
	}
}

func TestTeamReceiveRejectsMixedCursorTypesBeforeReading(t *testing.T) {
	f := newChannelFixture(t)
	a := f.actor(t, f.a)
	if _, err := f.mb.PostTeamMessage(t.Context(), f.lead.ID, f.team, f.b.ID, f.a.ID, "", "do not replay"); err != nil {
		t.Fatal(err)
	}
	a.call(t, map[string]any{"action": "messages", "after_seq": 11}, false)
	a.call(t, map[string]any{"action": "wait", "after": 2, "timeout_ms": 0}, false)
	if a.approvals != 0 {
		t.Fatal("read requested an approval")
	}
}
