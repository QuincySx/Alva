package product

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// Resolve the actor from its bound product session, before asking for consent.
// The store rechecks both endpoints in the same transaction as the append.
type teamMailRoute struct {
	store          hub.TeamMailboxStore
	lead, from, to string
}

func (t *TeamTool) mailRoute(ctx context.Context, a teamArgs) (teamMailRoute, error) {
	fail := func(msg string) (teamMailRoute, error) { return teamMailRoute{}, &abi.ToolFailedError{Reason: msg} }
	store, ok := t.Service.Teams.Store.(hub.TeamMailboxStore)
	if !ok {
		return fail("team mailbox unavailable")
	}
	ch, err := t.channelDigest(ctx, t.Service.Teams.Store)
	if err != nil {
		return teamMailRoute{}, err
	}
	if ch.Team.ID == "" || ch.Team.ID != a.TeamID || ch.Self == "" {
		return fail("team_id must match the current digest")
	}
	route := teamMailRoute{store: store, lead: ch.Team.LeadSessionID, from: ch.Self, to: a.ToWorkerID}
	if a.FromWorkerID != "" && a.FromWorkerID != ch.Self || a.WorkerID != "" && a.WorkerID != ch.Self {
		return fail("the sender is bound to this session, omit from_worker_id and worker_id")
	}
	if a.Action == "messages" {
		if ch.Self != hub.TeamLead {
			if route.to != "" && route.to != ch.Self {
				return fail("workers can read only their own inbox")
			}
			route.to = ch.Self
		}
		if route.to != strings.TrimSpace(route.to) {
			return fail("invalid mailbox target")
		}
		return route, nil
	}
	if ch.Team.Status != "active" {
		return fail("team has ended")
	}
	if err := hub.ValidateTeamMessage(strings.TrimSpace(a.Topic), strings.TrimSpace(a.Body)); err != nil {
		return fail(err.Error())
	}
	senderOK := ch.Self == hub.TeamLead
	targetOK := route.to == hub.TeamLead || route.to == "all"
	for _, m := range ch.Members {
		if m.ID == ch.Self {
			senderOK = m.Lifecycle == hub.WorkerActive
		}
		if m.ID == route.to {
			targetOK = m.Lifecycle != hub.WorkerArchived
		}
	}
	if !senderOK {
		return fail("sending worker is no longer active")
	}
	if !targetOK {
		return fail("choose to_worker_id from digest, lead, or all for an explicit broadcast")
	}
	if route.to == "all" {
		route.to = ""
	}
	return route, nil
}

func (r teamMailRoute) send(ctx context.Context, a teamArgs) (any, error) {
	m, err := r.store.PostTeamMessage(ctx, r.lead, a.TeamID, r.from, r.to, a.Topic, a.Body)
	if err != nil {
		return nil, err
	}
	// Echo a bounded receipt, never the body. Even a heavily escaped message
	// cannot fail serialization after the durable side effect was committed.
	return map[string]any{"id": m.ID, "sequence": m.Sequence, "from_worker_id": m.FromWorkerID, "to_worker_id": a.ToWorkerID}, nil
}

type teamMailPage struct {
	Status     string            `json:"status,omitempty"`
	Messages   []hub.TeamMessage `json:"messages"`
	Next       uint64            `json:"next"`
	NextOffset int               `json:"next_offset,omitempty"`
	HasMore    bool              `json:"has_more"`
}

// Next advances only past complete messages. A single large message may need
// multiple byte-aligned fragments; resume with the returned (next,next_offset).
func (r teamMailRoute) inbox(ctx context.Context, a teamArgs) (teamMailPage, error) {
	const limit = 8
	page := teamMailPage{Messages: []hub.TeamMessage{}, Next: a.After}
	var items []hub.TeamMessage
	var err error
	if a.TimeoutMS != nil && *a.TimeoutMS > 0 && a.Offset == 0 {
		waiter, ok := r.store.(hub.TeamInboxWaiter)
		if !ok {
			return teamMailPage{}, &abi.ToolFailedError{Reason: "this mailbox does not support waiting, omit timeout_ms"}
		}
		var ended bool
		items, ended, err = waiter.WaitTeamMessages(ctx, r.lead, a.TeamID, r.to, a.After, limit+1, time.Duration(min(*a.TimeoutMS, 20000))*time.Millisecond)
		if len(items) == 0 {
			page.Status = "timeout"
			if ended {
				page.Status = "ended"
			}
		}
	} else {
		items, err = r.store.TeamMessages(ctx, r.lead, a.TeamID, r.to, a.After, limit+1)
	}
	if err != nil {
		return teamMailPage{}, err
	}
	if a.Offset < 0 || a.Offset != 0 && (len(items) == 0 || a.Offset >= len(items[0].Body) || !utf8.RuneStart(items[0].Body[a.Offset])) {
		return teamMailPage{}, &abi.ToolFailedError{Reason: "use next and next_offset from the previous messages page"}
	}
	for i, m := range items {
		if i == limit {
			page.HasMore = true
			break
		}
		if i == 0 {
			m.Body = m.Body[a.Offset:]
		}
		page.Messages = append(page.Messages, m)
		// Reserve space for the largest possible continuation fields.
		encoded, e := json.Marshal(page)
		if e != nil {
			return teamMailPage{}, e
		}
		if len(encoded) > 8000 {
			page.HasMore = true
			if i > 0 {
				page.Messages = page.Messages[:i]
				break
			}
			// A byte can expand to six JSON bytes. Metadata is bounded separately.
			end := min(len(m.Body), 1024)
			for end < len(m.Body) && !utf8.RuneStart(m.Body[end]) {
				end--
			}
			page.Messages[0].Body = m.Body[:end]
			page.NextOffset = a.Offset + end
			if end == 0 || end == len(m.Body) {
				return teamMailPage{}, errors.New("team message metadata exceeds the tool budget")
			}
			break
		}
		page.Next = m.Sequence
	}
	return page, nil
}
