// Package guishare projects a single Hub conversation over the existing Relay.
// Only stable display facts cross the connection. Decisions and execution
// handles remain bound to the host and are invalidated on every reconnect.
package guishare

import (
	"context"
	"crypto/rand"
	"errors"
	"hash/maphash"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/QuincySx/Alva/platform/storage"
)

func Share(ctx context.Context, s *product.HubService, id string, cfg relay.Config, announce func(string) error) error {
	return ShareWithStore(ctx, s, nil, id, cfg, announce)
}

// ShareWithStore injects the narrow remote-command store explicitly instead of
// requiring it on product.ServiceStore. When commands is nil, it falls back
// to the embedded service command journal.
func ShareWithStore(ctx context.Context, s *product.HubService, commands hub.RemoteCommandStore, id string, cfg relay.Config, announce func(string) error) error {
	tab, _, err := bind(ctx, s, commands, id, cfg)
	if err != nil {
		return err
	}
	return relay.ShareGUI(ctx, cfg, tab.Conversation, announce)
}

func resolveCommandStore(explicit hub.RemoteCommandStore, s *product.HubService) (hub.RemoteCommandStore, error) {
	if !storage.Missing(explicit) {
		return explicit, nil
	}
	if s != nil {
		if store := s.RemoteCommands(); !storage.Missing(store) {
			return store, nil
		}
	}
	return nil, errors.New("remote command storage required")
}

func bind(ctx context.Context, s *product.HubService, commands hub.RemoteCommandStore, id string, cfg relay.Config) (relay.Tab, string, error) {
	if id == "" || s == nil {
		return relay.Tab{}, "", errors.New("需要选择会话")
	}
	client := s.Workspace()
	detail, err := client.Detail(ctx, id)
	if err != nil {
		return relay.Tab{}, "", err
	}
	branch := detail.Session.ActiveBranchID
	seed := maphash.MakeSeed()
	var clients journal
	if cfg.AllowInput {
		store, err := resolveCommandStore(commands, s)
		if err != nil {
			return relay.Tab{}, "", err
		}
		clients.store = store
		clients.scope = commandScope(id, branch, detail.Session.ActiveLineID)
	}
	handler := func(ctx context.Context, requests <-chan relay.GUIAction, send func(syncwire.GUI) bool) {
		v := viewer{seed: seed, service: client, id: id, branch: branch, line: detail.Session.ActiveLineID, write: cfg.AllowInput, send: send}
		v.run(ctx, requests, &clients)
	}
	line := detail.Session.ActiveLineID
	// Verify each execution against the invitation. No database poll for
	// idle slots. With no pending brokers, a known execution needs only
	// in-memory checks. Never send the request or its decision handle here.
	var verified string
	activity := func(ctx context.Context) relay.TabActivity {
		exec, active := client.Active(id)
		if !active {
			verified = ""
			return relay.TabIdle
		}
		hasRequest := s.MayHavePendingInteractions(id)
		if exec != "" && exec == verified && !hasRequest {
			return relay.TabRunning
		}
		check, cancel := context.WithTimeout(ctx, time.Second)
		defer cancel()
		status := relay.TabRunning
		if hasRequest {
			if items, e := client.PendingInteractions(check, id); e == nil && len(items) > 0 {
				status = relay.TabWaiting
			}
		}
		current, err := client.Detail(check, id)
		if err != nil || current.Session.ActiveBranchID != branch || current.Session.ActiveLineID != line {
			return relay.TabIdle
		}
		if now, ok := client.Active(id); !ok || now != exec {
			return relay.TabIdle
		}
		verified = exec
		return status
	}
	return relay.Tab{Label: clip(detail.Session.Title, 240), Conversation: handler, Activity: activity}, detail.Session.Workspace, nil
}

type viewer struct {
	line                                  string
	seed                                  maphash.Seed
	service                               product.WorkspaceClient
	id, branch, execution, stop, decision string
	item                                  *product.Interaction
	write, active                         bool
	send                                  func(syncwire.GUI) bool
	cursor                                uint64
	more                                  bool
}

// Never deliver serialized tool inputs as permission summaries.
func displayReason(s string) string {
	t := strings.TrimSpace(s)
	if strings.HasPrefix(t, "{") || strings.HasPrefix(t, "[") || strings.HasPrefix(t, `"`) {
		return ""
	}
	return t
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}
func (v *viewer) valid(ctx context.Context) bool {
	d, e := v.service.Detail(ctx, v.id)
	return e == nil && d.Session.ActiveBranchID == v.branch && d.Session.ActiveLineID == v.line
}
func (v *viewer) run(ctx context.Context, requests <-chan relay.GUIAction, clients *journal) {
	d, e := v.service.Detail(ctx, v.id)
	if e != nil || d.Session.ActiveBranchID != v.branch || d.Session.ActiveLineID != v.line {
		return
	}
	var name string
	for _, b := range d.Branches {
		if b.ID == v.branch {
			name = b.Target.EngineID
		}
	}
	if !v.send(syncwire.GUI{Type: "ready", Scope: clients.scope, Title: clip(d.Session.Title, 240), Target: name, Write: v.write}) {
		return
	}
	timer := time.NewTimer(10 * time.Second)
	defer timer.Stop()
	var hello syncwire.Action
	select {
	case <-ctx.Done():
		return
	case <-timer.C:
		return
	case hello = <-requests:
		if hello.Type != "attach" {
			return
		}
	}
	c, release := clients.acquire(hello.Client)
	if c == nil {
		return
	}
	defer release()
	if !c.restore(ctx) {
		return
	}
	resume := hello.Resume && c.initialized && hello.After >= c.floor && hello.After <= c.through
	// Sequence numbers are sparse (private events are filtered). A client
	// watermark is not evidence the backing history still reaches it.
	if resume && hello.After != 0 {
		tail, err := v.service.HistoryBefore(ctx, v.id, 0, 1)
		if err != nil || !v.valid(ctx) {
			return
		}
		resume = len(tail) == 1 && tail[0].Sequence >= hello.After
	}
	if resume {
		v.cursor = hello.After
	}
	if !v.send(syncwire.GUI{Type: "attached", Unknown: c.unknown, Resumed: resume, Seq: c.last, OK: c.ok}) {
		return
	}
	initial, refresh, hidden := !resume, true, hello.Hidden
	var interval time.Duration
	for {
		if !v.valid(ctx) {
			return
		}
		if !hidden {
			before := v.cursor
			if !v.sync(ctx, initial, c) {
				return
			}
			initial = false
			if !v.more {
				if !v.syncState(ctx, refresh) {
					return
				}
				refresh = false
			}
			interval = nextPoll(interval, v.active, before != v.cursor, v.more, false)
		} else {
			interval = nextPoll(interval, false, false, false, true)
		}
		timer.Reset(interval)
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		case a := <-requests:
			if a.Type == "read_body" {
				if hidden || !v.readBody(ctx, c, a) {
					return
				}
				continue
			}
			if a.Type == "visibility" {
				if a.Hidden == hidden {
					return
				}
				hidden = a.Hidden
				refresh = true
				interval = 0
				continue
			}
			if a.Type == "attach" || !v.write {
				return
			}
			receipt, ok := c.execute(ctx, a, func() bool { return !hidden && !v.more && v.valid(ctx) && v.apply(ctx, a) })
			if !ok || !v.send(receipt) {
				return
			}
			interval = 0
		}
	}
}
func (v *viewer) sync(ctx context.Context, initial bool, client *attachment) bool {
	before := v.cursor
	c := v.service
	read := c.History
	if initial {
		read = c.HistoryBefore
	}
	rows, e := read(ctx, v.id, v.cursor, 32)
	if e != nil || len(rows) > 0 && !v.valid(ctx) {
		return false
	}
	if initial {
		client.bodies = nil
	}
	v.more = !initial && len(rows) == 32
	facts := make([]syncwire.Fact, 0, len(rows))
	for _, row := range rows {
		if row.Sequence <= v.cursor {
			continue
		}
		v.cursor = row.Sequence
		if f, ok := v.record(row); ok {
			if f.Result.TotalBytes != 0 {
				client.offer(f.Seq)
			}
			facts = appendRecord(facts, f)
		}
	}
	// Keep even worst-case UTF-8 pages inside the 64 KiB frame budget.
	for len(facts) > 0 {
		n := min(len(facts), 15)
		if !v.send(syncwire.GUI{Type: "facts", Items: facts[:n]}) {
			return false
		}
		facts = facts[n:]
	}
	if initial || before != v.cursor {
		if !v.send(syncwire.GUI{Type: "checkpoint", From: before, Through: v.cursor}) {
			return false
		}
		if initial {
			client.floor = v.cursor
		}
		client.through = v.cursor
		client.initialized = true
	}
	return true
}
func (v *viewer) syncState(ctx context.Context, initial bool) bool {
	execution, active := v.service.Active(v.id)
	changed := initial || active != v.active || execution != v.execution
	if changed {
		v.active, v.execution = active, execution
		v.stop = ""
		if execution != "" && v.write {
			v.stop = rand.Text()
		}
	}
	pending, e := v.service.PendingInteractions(ctx, v.id)
	if e != nil {
		return false
	}
	var current *product.Interaction
	if len(pending) > 0 {
		current = &pending[0]
	}
	if changed || (current == nil) != (v.item == nil) || current != nil && !current.Same(*v.item) {
		changed = true
		v.item = current
		v.decision = ""
		if current != nil && v.write && !current.View.Truncated {
			v.decision = rand.Text()
			for _, q := range current.View.Questions {
				if q.Secret {
					v.decision = ""
				}
			}
		}
	}
	if !changed {
		return true
	}
	state := syncwire.GUI{Type: "state", Running: active, Stop: v.stop}
	if current != nil {
		state.Kind = string(current.View.Kind)
		state.Name = current.View.Name
		state.Detail = displayReason(current.View.Detail)
		if current.View.Kind == product.InteractionKindPermission && (state.Detail == "" || current.View.RawInputDetail) {
			state.Detail = ""
			v.decision = ""
		}
		for _, q := range current.View.Questions {
			if !q.Secret {
				state.Questions = append(state.Questions, syncwire.Question{Text: q.Text, Options: q.Options, Multiple: q.Multiple, Other: q.Other})
			}
		}
		state.Handle = v.decision
	}
	return v.send(state)
}
func (v *viewer) apply(ctx context.Context, a relay.GUIAction) bool {
	if !v.write || ctx.Err() != nil {
		return false
	}
	switch a.Type {
	case "submit":
		if strings.TrimSpace(a.Text) == "" || len(a.Text) > 16384 || v.active || v.execution != "" || v.item != nil {
			return false
		}
		if _, busy := v.service.Active(v.id); busy {
			return false
		}
		_, e := v.service.Send(ctx, v.id, a.Text, nil)
		return e == nil
	case "stop":
		if a.Handle == "" || a.Handle != v.stop {
			return false
		}
		return v.service.Stop(ctx, v.id, v.execution) == nil
	case "allow", "deny", "answer":
		if v.item == nil || v.decision == "" || a.Handle != v.decision {
			return false
		}
		item := *v.item
		response := product.InteractionResponse{Allow: a.Type == "allow"}
		if a.Type == "answer" {
			if item.View.Kind != product.InteractionKindQuestion || len(a.Answers) != len(item.View.Questions) {
				return false
			}
			response.Answers = map[string]product.InteractionAnswer{}
			for i, q := range item.View.Questions {
				x := a.Answers[i]
				if q.Secret || !q.Other && x.Text != "" || !q.Multiple && len(x.Options) > 1 {
					return false
				}
				response.Answers[q.ID] = product.InteractionAnswer{QuestionID: q.ID, Text: x.Text, Options: x.Options}
			}
		} else if item.View.Kind != product.InteractionKindPermission {
			return false
		}
		if err := v.service.RespondInteraction(ctx, v.id, item, response); err != nil {
			return false
		}
		v.decision = ""
		return true
	}
	return false
}

// Only contiguous fragments of the same item and phase can share a record.
// Keep the last sequence so the page checkpoint remains an exact resume point.
func appendRecord(page []syncwire.Fact, f syncwire.Fact) []syncwire.Fact {
	if len(page) > 0 && f.Kind == "message_delta" && !f.Result.Truncated {
		last := &page[len(page)-1]
		if last.Kind == f.Kind && last.Seq+1 == f.Seq && last.ID == f.ID && last.Result == f.Result && len(last.Text)+len(f.Text) <= 4096 {
			last.Text += f.Text
			last.Seq = f.Seq
			return page
		}
	}
	return append(page, f)
}
