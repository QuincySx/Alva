package product

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	workspacefs "github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type mailActor struct {
	tool             *TeamTool
	calls, approvals int
	deny             bool
}

func (f channelFixture) actor(t *testing.T, w hub.Worker) *mailActor {
	t.Helper()
	ctx := t.Context()
	sid := w.SessionID
	if w.ID == "" {
		sid = f.lead.ID
		if _, err := f.s.Submit(ctx, sid, "bind lead", nil); err != nil {
			t.Fatal(err)
		}
	} else {
		if _, err := f.s.Teams.EnqueueWorker(ctx, f.lead.ID, f.team, w.ID, "secret scope "+w.ID, nil); err != nil {
			t.Fatal(err)
		}
		if err := f.s.Teams.Resume(ctx, f.lead.ID, f.team, w.ID); err != nil {
			t.Fatal(err)
		}
	}
	workerReceive(t, f.requests)
	waitIdle(t, f.s, sid)
	d, err := f.s.Store.Detail(ctx, sid)
	if err != nil {
		t.Fatal(err)
	}
	b, err := ActiveBranch(d)
	if err != nil || b.NativeSessionID == "" {
		t.Fatal(err)
	}
	ws, err := workspacefs.OpenWorkspace(d.Session.Workspace)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ws.Close() })
	actor := &mailActor{}
	guard, err := security.NewGuard(d.Session.Workspace, nil, ws, security.NewPermissionManager(security.Ask, security.ApprovalFunc(func(_ context.Context, r security.ApprovalRequest) (security.ApprovalDecision, error) {
		if r.SessionID != b.NativeSessionID {
			t.Fatal("approval requested from wrong owner")
		}
		actor.approvals++
		return security.ApprovalDecision{Allowed: !actor.deny, Scope: security.Once}, nil
	})))
	if err != nil {
		t.Fatal(err)
	}
	actor.tool, err = NewTeamTool(ctx, f.s, sid, b.NativeSessionID, guard)
	if err != nil {
		t.Fatal(err)
	}
	return actor
}

func (a *mailActor) call(t *testing.T, args map[string]any, want bool) string {
	t.Helper()
	a.calls++
	id := fmt.Sprintf("mail-%d", a.calls)
	// Model arguments can contain literal HTML characters. Exercise
	// expansion on the tool response independently of the input bound.
	var raw strings.Builder
	enc := json.NewEncoder(&raw)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(args); err != nil {
		t.Fatal(err)
	}
	encoded := []byte(raw.String())
	res, err := a.tool.Execute(t.Context(), abi.ToolExecutionContext{SessionID: a.tool.NativeID, RunID: "mail-run", CallID: id, ActualTool: a.tool}, wire.ToolCall{ID: id, Name: "hub_team", Arguments: encoded})
	if (err == nil) != want {
		t.Fatalf("action=%s expected success=%v err=%v", args["action"], want, err)
	}
	if err != nil {
		return ""
	}
	if len(res.Content) != 1 || len(res.Content[0].Text) > 8192 {
		t.Fatal("unbounded result")
	}
	return res.Content[0].Text
}

func TestTeamChannelBoundMemberRoundTrip(t *testing.T) {
	f := newChannelFixture(t)
	lead, a, b := f.actor(t, hub.Worker{}), f.actor(t, f.a), f.actor(t, f.b)
	digest := func(actor *mailActor) teamDigestPayload {
		raw := actor.call(t, map[string]any{"action": "digest"}, true)
		var d teamDigestPayload
		if err := json.Unmarshal([]byte(raw), &d); err != nil {
			t.Fatal(err)
		}
		if actor != lead && (strings.Contains(raw, f.lead.ID) || strings.Contains(raw, f.b.SessionID) || strings.Contains(raw, "secret scope") || strings.Contains(raw, f.a.SessionID)) {
			t.Fatalf("peer learned protected details %s", raw)
		}
		return d
	}
	beforeA, beforeB, beforeLead := digest(a), digest(b), digest(lead)
	if beforeA.Self != f.a.ID || beforeB.Self != f.b.ID || len(beforeA.Workers) != 2 || beforeLead.Self != hub.TeamLead {
		t.Fatalf("wrong membership A=%s B=%s lead=%s", beforeA.Self, beforeB.Self, beforeLead.Self)
	}
	send := func(to, body string) map[string]any {
		return map[string]any{"action": "send_message", "team_id": f.team, "to_worker_id": to, "body": body}
	}
	read := func(actor *mailActor, after uint64) []hub.TeamMessage {
		var page struct {
			Messages []hub.TeamMessage `json:"messages"`
		}
		if err := json.Unmarshal([]byte(actor.call(t, map[string]any{"action": "messages", "team_id": f.team, "after": after}, true)), &page); err != nil {
			t.Fatal(err)
		}
		return page.Messages
	}
	a.call(t, send(f.b.ID, "核对订单 734"), true)
	got := read(b, 0)
	if len(got) != 1 || got[0].Body != "核对订单 734" || got[0].FromWorkerID != f.a.ID || got[0].ToWorkerID != f.b.ID {
		t.Fatalf("direct: %+v", got)
	}
	if len(read(a, 0)) != 0 || digest(a).LatestSeq != beforeA.LatestSeq || digest(b).LatestSeq <= beforeB.LatestSeq || digest(lead).LatestSeq <= beforeLead.LatestSeq {
		t.Fatal("unrelated message incorrectly changed a viewer's inbox")
	}
	b.call(t, send(hub.TeamLead, "订单 734 已核对"), true)
	if len(read(b, got[0].Sequence)) != 0 || len(read(a, 0)) != 0 {
		t.Fatal("reply to lead leaked")
	}
	lead.call(t, send("all", "截止 16 时"), true)
	if aMsgs, bMsgs, lMsgs := read(a, 0), read(b, got[0].Sequence), read(lead, 0); len(aMsgs) != 1 || len(bMsgs) != 1 || len(lMsgs) != 3 || aMsgs[0].ID != bMsgs[0].ID || lMsgs[1].FromWorkerID != f.b.ID || lMsgs[1].ToWorkerID != hub.TeamLead || aMsgs[0].ToWorkerID != "" {
		t.Fatalf("wrong routing: %v %v %v", aMsgs, bMsgs, lMsgs)
	}
	if a.approvals != 1 || b.approvals != 1 || lead.approvals != 1 {
		t.Fatalf("approvals=%d %d %d", a.approvals, b.approvals, lead.approvals)
	}
	if f.s.Runtime.HasActive() {
		t.Fatal("mail delivery ran another model")
	}
}

func TestTeamChannelRejectSpoofingAndAccidentalBroadcast(t *testing.T) {
	f := newChannelFixture(t)
	lead, a := f.actor(t, hub.Worker{}), f.actor(t, f.a)
	for _, actor := range []*mailActor{lead, a} {
		for _, bad := range []map[string]any{
			{"team_id": f.team, "from_worker_id": f.b.ID, "to_worker_id": f.a.ID},
			{"team_id": f.team, "worker_id": f.b.ID, "to_worker_id": f.a.ID},
			{"team_id": "other", "to_worker_id": f.b.ID},
			{"team_id": f.team, "to_worker_id": "unknown"},
			{"team_id": f.team},
		} {
			bad["action"] = "send_message"
			bad["body"] = "wrong"
			actor.call(t, bad, false)
		}
		if actor.approvals != 0 {
			t.Fatal("requested consent for invalid send")
		}
	}
	a.call(t, map[string]any{"action": "messages", "team_id": f.team, "to_worker_id": f.b.ID}, false)
	a.deny = true
	a.call(t, map[string]any{"action": "send_message", "team_id": f.team, "to_worker_id": f.b.ID, "body": "denied"}, false)
	if msgs, err := f.mb.TeamMessages(t.Context(), f.lead.ID, f.team, "", 0, 32); err != nil || len(msgs) != 0 || a.approvals != 1 {
		t.Fatalf("invalid sends persisted: %d %v", len(msgs), err)
	}
}

func TestTeamChannelPagesLargeEscapedAndMultibyteMessages(t *testing.T) {
	f := newChannelFixture(t)
	lead, b := f.actor(t, hub.Worker{}), f.actor(t, f.b)
	// A legal body can exceed the wire budget when escaped by a client.
	oversized, _ := json.Marshal(map[string]any{"action": "send_message", "team_id": f.team, "to_worker_id": f.b.ID, "body": strings.Repeat(">", 4096)})
	if _, err := lead.tool.Execute(t.Context(), abi.ToolExecutionContext{SessionID: lead.tool.NativeID, CallID: "oversize", ActualTool: lead.tool}, wire.ToolCall{ID: "oversize", Name: "hub_team", Arguments: oversized}); err == nil || lead.approvals != 0 {
		t.Fatal("oversized arguments reached approval or execution")
	}
	body := strings.Repeat("<&好", 819)
	var originals []string
	for i := 0; i < 11; i++ {
		msg := body
		if i%2 == 0 {
			msg = strings.Repeat(">", 4096)
		}
		originals = append(originals, msg)
		reply := lead.call(t, map[string]any{"action": "send_message", "team_id": f.team, "to_worker_id": f.b.ID, "body": msg, "topic": strings.Repeat("&", 120)}, true)
		if len(reply) > 512 {
			t.Fatal("receipt repeated the body")
		}
	}
	var got []string
	var next uint64
	var offset int
	var unassembled string
	for pages := 0; pages < 80; pages++ {
		raw := b.call(t, map[string]any{"action": "messages", "team_id": f.team, "after": next, "offset": offset}, true)
		var page struct {
			Messages   []hub.TeamMessage `json:"messages"`
			Next       uint64            `json:"next"`
			NextOffset int               `json:"next_offset"`
			HasMore    bool              `json:"has_more"`
		}
		if err := json.Unmarshal([]byte(raw), &page); err != nil {
			t.Fatal(err)
		}
		if page.Next < next || page.Next == next && page.NextOffset <= offset {
			t.Fatal("mail pagination stalled")
		}
		for _, m := range page.Messages {
			unassembled += m.Body
			if m.Sequence <= page.Next {
				got = append(got, unassembled)
				unassembled = ""
			}
		}
		next, offset = page.Next, page.NextOffset
		if !page.HasMore {
			break
		}
	}
	if len(got) != len(originals) || unassembled != "" {
		t.Fatalf("got %d complete messages, extra bytes=%d", len(got), len(unassembled))
	}
	for i := range got {
		if got[i] != originals[i] {
			t.Fatalf("message %d corrupted", i)
		}
	}
	if b.approvals != 0 || lead.approvals != len(originals) {
		t.Fatal("read triggered mutation")
	}
}

func TestTeamChannelWorkerOnlyUsesCommunicationTools(t *testing.T) {
	f := newChannelFixture(t)
	lead, a, b := f.actor(t, hub.Worker{}), f.actor(t, f.a), f.actor(t, f.b)
	full, slim := lead.tool.ParametersSchema(), a.tool.ParametersSchema()
	if !json.Valid(slim) || !strings.Contains(string(full), `"routes"`) ||
		len(slim) >= len(full) || string(slim) != string(b.tool.ParametersSchema()) ||
		strings.Contains(a.tool.Description(), f.team) || strings.Contains(string(slim), f.a.ID) {
		t.Errorf("worker schema must be compact and stable across participants, full=%d worker=%d", len(full), len(slim))
	}
	for _, action := range []string{"digest", "messages", "send_message", "wait"} {
		if !strings.Contains(string(slim), `"`+action+`"`) {
			t.Error("missing communication action", action)
		}
	}
	for _, action := range []string{"create", "routes", "add", "stop", "enqueue", "end", "resume", "list", "tasks", "read"} {
		if strings.Contains(string(slim), `"`+action+`"`) {
			t.Error("worker offered a lead action", action)
		}
	}
	t.Logf("lead schema %d bytes, worker schema %d bytes", len(full), len(slim))
	t.Run("reject_lead_only", func(t *testing.T) {
		for _, action := range []string{"routes", "create", "end", "resume", "stop", "enqueue"} {
			a.call(t, map[string]any{"action": action, "team_id": f.team, "worker_id": f.b.ID, "scope": "not a worker capability"}, false)
		}
		if a.approvals != 0 {
			t.Fatal("worker was prompted for lead action", a.approvals)
		}
	})
	t.Run("bound_inbox", func(t *testing.T) {
		lead.call(t, map[string]any{"action": "send_message", "team_id": f.team, "to_worker_id": f.a.ID, "body": "approval-51"}, true)
		in := a.call(t, map[string]any{"action": "messages"}, true)
		if !strings.Contains(in, "approval-51") {
			t.Fatal("worker needed discovery to read its inbox")
		}
		if s := b.call(t, map[string]any{"action": "messages"}, true); strings.Contains(s, "approval-51") {
			t.Fatal("cross-inbox leak")
		}
		a.call(t, map[string]any{"action": "send_message", "to_worker_id": "lead", "body": "61"}, true)
		if a.approvals != 1 {
			t.Fatalf("reply should have one approval, got %d", a.approvals)
		}
		if !strings.Contains(lead.call(t, map[string]any{"action": "messages", "team_id": f.team, "to_worker_id": "lead"}, true), `"body":"61"`) {
			t.Fatal("lead missed reply")
		}
		a.call(t, map[string]any{"action": "messages", "team_id": "wrong"}, false)
		a.call(t, map[string]any{"action": "send_message", "team_id": "wrong", "to_worker_id": "lead", "body": "55"}, false)
		lead.call(t, map[string]any{"action": "messages"}, false)
		lead.call(t, map[string]any{"action": "send_message", "to_worker_id": f.b.ID, "body": "55"}, false)
		if a.approvals != 1 || lead.approvals != 1 {
			t.Fatal("ambiguous route reached approval")
		}
	})
}
