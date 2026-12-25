package guishare

import (
	"context"
	"slices"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"github.com/QuincySx/Alva/integration/engine"
)

// Store only the most recent advertised references, never their contents.
func (c *attachment) offer(seq uint64) {
	if len(c.bodies) == 256 {
		copy(c.bodies, c.bodies[1:])
		c.bodies = c.bodies[:255]
	}
	c.bodies = append(c.bodies, seq)
}

func (v *viewer) readBody(ctx context.Context, c *attachment, a syncwire.Action) bool {
	reply := syncwire.GUI{Type: "body", Seq: a.Seq, Offset: a.Offset}
	if a.Seq == 0 || a.Seq > v.cursor || !slices.Contains(c.bodies, a.Seq) {
		return v.send(reply)
	}
	rows, err := v.service.History(ctx, v.id, a.Seq-1, 1)
	if err != nil || !v.valid(ctx) {
		return false
	}
	if len(rows) != 1 || rows[0].Sequence != a.Seq {
		return v.send(reply)
	}
	row := rows[0]
	text := row.Input
	if text == "" && (row.Event.Kind == engine.Message || row.Event.Kind == engine.InputDelivered) {
		text = row.Event.Text
	}
	if uint64(a.Offset) >= uint64(len(text)) || !utf8.RuneStart(text[a.Offset]) {
		return v.send(reply)
	}
	start := int(a.Offset)
	end := min(start+syncwire.MaxBodyPage, len(text))
	for end < len(text) && !utf8.RuneStart(text[end]) {
		end--
	}
	reply.Body = text[start:end]
	reply.More = end < len(text)
	return v.send(reply)
}
