package guishare

import (
	"context"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
)

type historyFixture struct {
	end   int
	sends int
}

func (f *historyFixture) Detail(context.Context, string) (hub.Detail, error) {
	return hub.Detail{Session: hub.Session{ActiveBranchID: "branch"}}, nil
}
func (f *historyFixture) Active(string) (string, bool) { return "", false }
func (f *historyFixture) PendingInteractions(context.Context, string) ([]Interaction, error) {
	return nil, nil
}
func (f *historyFixture) SameInteraction(a, b Interaction) bool { return a.Token == b.Token }
func (f *historyFixture) RespondInteraction(context.Context, string, Interaction, InteractionResponse) error {
	return nil
}
func (f *historyFixture) Send(context.Context, string, string) error {
	f.sends++
	return nil
}
func (f *historyFixture) Stop(context.Context, string, string) error { return nil }
func (f *historyFixture) HistoryBefore(ctx context.Context, id string, _ uint64, limit int) ([]hub.HistoryEntry, error) {
	return f.History(ctx, id, uint64(max(0, f.end-limit)), limit)
}
func (f *historyFixture) History(_ context.Context, _ string, after uint64, limit int) (rows []hub.HistoryEntry, err error) {
	for i := after + 1; i <= uint64(f.end) && len(rows) < limit; i++ {
		row := hub.HistoryEntry{Sequence: i}
		if i%7 != 0 {
			row.Input = "visible"
		}
		rows = append(rows, row)
	}
	return
}

func TestReconnectLostReceipt(t *testing.T) {
	f := &historyFixture{end: 45}
	var clients journal
	hello := syncwire.Action{Type: "attach", Client: [16]byte{1}}
	submit := syncwire.Action{Type: "submit", Seq: 1, Text: "one"}
	run := func(drop bool, actions ...syncwire.Action) []syncwire.GUI {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 2*time.Second)
		defer cancel()
		var out []syncwire.GUI
		in := make(chan syncwire.Action, len(actions)+1)
		in <- hello
		v := viewer{service: f, id: "session", branch: "branch", write: true, send: func(g syncwire.GUI) bool {
			if g.Type == "receipt" && drop {
				return false
			}
			out = append(out, g)
			if g.Type == "state" {
				if len(actions) == 0 {
					return false
				}
				for _, a := range actions {
					in <- a
				}
			}
			return g.Type != "receipt"
		}}
		v.run(ctx, in, &clients)
		if ctx.Err() != nil {
			t.Fatal("timeout")
		}
		return out
	}
	first := run(true, submit)
	if f.sends != 1 || first[len(first)-2].Through != 45 {
		t.Fatal(first)
	}
	f.end = 128
	hello.Resume = true
	hello.After = 45
	next := run(false, submit)
	if !next[1].Resumed || !next[1].OK || next[1].Seq != 1 || f.sends != 1 || !next[len(next)-1].OK {
		t.Fatal(next)
	}
	cursor := uint64(45)
	for _, g := range next {
		for _, item := range g.Items {
			cursor++
			if cursor%7 == 0 {
				cursor++
			}
			if item.Seq != cursor {
				t.Fatal(item, cursor)
			}
		}
		if g.Type == "state" && cursor != 128 {
			t.Fatal("state overtook history")
		}
	}
	if cursor != 128 {
		t.Fatal(cursor)
	}
	hello.After = 128
	submit.Text = "changed"
	run(false, submit)
	if f.sends != 1 {
		t.Fatal("conflicting payload executed")
	}
	f.end = 17
	replaced := run(false)
	if replaced[1].Resumed || replaced[len(replaced)-2].Through != 17 || !replaced[1].OK || f.sends != 1 {
		t.Fatal("rewound history did not replace the stale projection independently of the command journal", replaced)
	}
	hello.After = 999
	if run(false)[1].Resumed {
		t.Fatal("accepted future cursor")
	}
}
func TestPollBudget(t *testing.T) {
	if nextPoll(0, true, true, true, false) != 0 || nextPoll(3*time.Second, false, false, false, false) != 3*time.Second || nextPoll(0, true, true, true, true) != 15*time.Second {
		t.Fatal("poll budget")
	}
}

type admitting struct{ *historyFixture }

func (admitting) Active(string) (string, bool) { return "", true }
func TestAdmittingIsBusyWithoutStopHandle(t *testing.T) {
	var state syncwire.GUI
	v := viewer{service: admitting{&historyFixture{}}, write: true, send: func(g syncwire.GUI) bool { state = g; return true }}
	if !v.syncState(t.Context(), true) || !state.Running || state.Stop != "" || v.apply(t.Context(), syncwire.Action{Type: "submit", Text: "again"}) {
		t.Fatal(state)
	}
}
