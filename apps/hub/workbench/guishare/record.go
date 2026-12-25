package guishare

import (
	"hash/crc32"
	"hash/maphash"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/QuincySx/Alva/integration/engine"
)

// No provider identifiers, tool inputs, shell output, native paths or hidden
// reasoning cross the invitation boundary. Preserve correlation on reconnect.
func (v *viewer) key(id string) uint64 {
	if id == "" {
		return 0
	}
	return maphash.String(v.seed, id)
}
func (v *viewer) record(row hub.HistoryEntry) (syncwire.Fact, bool) {
	ev := row.Event
	f := syncwire.Fact{Seq: row.Sequence, Kind: string(ev.Kind), ID: syncwire.Identity{
		Turn: v.key(row.TurnID), Attempt: v.key(row.AttemptID), Item: v.key(ev.ID),
	}}
	r := &f.Result
	body := func(s string) {
		if len(s) > 4096 && uint64(len(s)) <= 1<<32-1 && (f.Kind == "input" || f.Kind == "message") {
			r.TotalBytes = uint32(len(s))
			r.BodyCRC = crc32.ChecksumIEEE([]byte(s))
		}
		f.Text = clip(s, 4096)
		r.Truncated = len(s) > 4096 || ev.Truncated
	}
	if row.Input != "" {
		f.Kind = "input"
		body(row.Input)
		return f, true
	}
	switch ev.Kind {
	case engine.InputDelivered:
		f.Kind = "input"
		body(ev.Text)
	case engine.Message, engine.MessageDelta:
		body(ev.Text)
		r.Phase = string(ev.Phase)
	case engine.Error:
		body(ev.Text)
	case engine.ToolStart, engine.ToolEnd:
		f.Name = clip(ev.Name, 160)
		r.Effect = string(ev.Effect)
		if ev.Kind == engine.ToolEnd {
			r.Failed = ev.IsError
		}
		if d := ev.Display; d != nil {
			r.Tool = string(d.Kind)
			r.Child = v.key(d.ChildSessionID)
			if ev.Kind == engine.ToolEnd {
				if d.ExitCode != nil {
					r.HasExit = true
					r.Exit = int64(*d.ExitCode)
				}
				if d.Added != nil && d.Removed != nil && *d.Added >= 0 && *d.Removed >= 0 {
					r.HasChanges = true
					r.Added = uint64(*d.Added)
					r.Removed = uint64(*d.Removed)
				}
			}
		}
	case engine.Completed:
		r.Outcome = string(ev.Outcome)
		if ev.Usage != nil {
			r.HasUsage = true
			r.Input = ev.Usage.InputTokens
			r.Output = ev.Usage.OutputTokens
		}
	case engine.SessionStarted:
	case engine.ExecutionActivity:
		if a := ev.Activity; a != nil {
			f.ID.Item = v.key(a.ID)
			r.Effect = string(a.Effect)
			body(a.Name)
		} else {
			body(displayReason(ev.Text))
		}
	default:
		return syncwire.Fact{}, false
	}
	return f, true
}
