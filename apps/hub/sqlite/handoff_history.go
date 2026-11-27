// INPUT: Owned product Turns/events, target model/window metadata and the saved handoff.
// OUTPUT: A bounded, chronological selection of historical messages and command results.
// POS: [L7 Hub product] Selects portable context inside the existing Turn admission transaction.
package sqlite

import (
	"cmp"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

const portableHistoryBytes = 8 << 10

func handoffHistoryBudget(ctx context.Context, tx *sql.Tx, session hub.Session, branch hub.Branch, prompt string, attachmentCount int) (int, error) {
	window, used := 128_000, 0
	if id, ok := strings.CutPrefix(branch.Target.AccountSource, "connection:"); ok && branch.Target.EngineID == "alva" {
		c, err := connection(ctx, tx, id)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		for _, model := range c.Models {
			if hub.RouteKey(c.Target(model)) == hub.RouteKey(branch.Target) && model.DeclaredContextWindow() > 0 {
				window = model.DeclaredContextWindow()
				break
			}
		}
	}
	if branch.NativeSessionID != "" && branch.Watermark > 0 {
		turn, err := read[hub.Turn](ctx, tx, `SELECT data FROM hub_turns WHERE session=? AND seq=?`, session.ID, branch.Watermark)
		if err != nil && !errors.Is(err, sql.ErrNoRows) {
			return 0, err
		}
		if turn.ActiveAttemptID != "" {
			attempt, err := read[hub.Attempt](ctx, tx, `SELECT data FROM hub_attempts WHERE id=? AND session=?`, turn.ActiveAttemptID, session.ID)
			if err != nil {
				return 0, err
			}
			if attempt.BranchID == branch.ID && attempt.NativeSessionID == branch.NativeSessionID && hub.RouteKey(attempt.Target) == hub.RouteKey(branch.Target) {
				var data []byte
				err = tx.QueryRowContext(ctx, `SELECT json_extract(data,'$.event.context.usage') FROM hub_events WHERE session=? AND turn=? AND attempt=? AND json_type(data,'$.event.context.usage')='object' ORDER BY seq DESC LIMIT 1`, session.ID, turn.ID, attempt.ID).Scan(&data)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return 0, err
				}
				var usage engine.ContextUsage
				if json.Unmarshal(data, &usage) == nil {
					if usage.WindowTokens > 0 {
						window = int(min(uint64(window), usage.WindowTokens))
					}
					used = int(min(uint64(window), usage.UsedTokens()))
				}
			}
		}
	}
	reserve := min(window/2, max(window/4, 16_000))
	return max(0, window-used-reserve-len(prompt)-attachmentCount*4096), nil
}

func addHandoffHistory(ctx context.Context, tx *sql.Tx, session hub.Session, branch hub.Branch, value *hub.Handoff, filter string, visibleArgs []any, prompt string, attachmentCount int) error {
	if len(value.Entries) == 0 {
		return nil
	}
	budget, err := handoffHistoryBudget(ctx, tx, session, branch, prompt, attachmentCount)
	if err != nil || budget == 0 {
		return err
	}
	base, err := json.Marshal(value)
	if err != nil {
		return err
	}
	budget = min(portableHistoryBytes, min(budget, 16<<10)-len(base)-512)
	if budget <= 0 {
		return nil
	}
	add := func(item hub.HandoffExcerpt) {
		if item.Text == "" || len(item.Text) > budget {
			return
		}
		for _, existing := range value.History {
			if existing.Sequence == item.Sequence {
				return
			}
		}
		data, err := json.Marshal(item)
		if err == nil && len(data)+1 <= budget {
			value.History = append(value.History, item)
			budget -= len(data) + 1
		}
	}
	var original hub.HandoffExcerpt
	original.Role = "user"
	args := append([]any{session.ID, branch.Watermark, hub.Running}, visibleArgs...)
	err = tx.QueryRowContext(ctx, `SELECT he.turn,he.seq,json_extract(he.data,'$.input') FROM hub_events he
		WHERE he.turn=(SELECT ht.id FROM hub_turns ht WHERE ht.session=? AND ht.seq>? AND ht.status!=?`+filter+`
			ORDER BY ht.seq LIMIT 1)
		AND json_type(he.data,'$.input')='text' ORDER BY he.seq LIMIT 1`, args...).Scan(&original.TurnID, &original.Sequence, &original.Text)
	if err != nil && !errors.Is(err, sql.ErrNoRows) {
		return err
	}
	add(original)

	for i := len(value.Entries) - 1; i >= max(0, len(value.Entries)-4) && budget > 0; i-- {
		if err := addRecentHandoffTurn(ctx, tx, session.ID, value.Entries[i].TurnID, add); err != nil {
			return err
		}
	}
	if len(value.History) == 0 {
		return nil
	}
	slices.SortFunc(value.History, func(a, b hub.HandoffExcerpt) int { return cmp.Compare(a.Sequence, b.Sequence) })
	value.Processing = strings.Replace(value.Processing, "Bounded product Turn/Team index only.", "Bounded selection of product history and Turn/Team references. Other history can be retrieved from the conversation when available.", 1)
	return nil
}

func addRecentHandoffTurn(ctx context.Context, tx *sql.Tx, sessionID, turnID string, add func(hub.HandoffExcerpt)) error {
	rows, err := tx.QueryContext(ctx, `SELECT he.seq,he.data FROM hub_events he JOIN hub_turns ht ON ht.id=he.turn
		WHERE he.session=? AND he.turn=? AND length(he.data)<=131072 AND (
			json_type(he.data,'$.input')='text' OR (
				he.attempt=json_extract(ht.data,'$.active_attempt_id') AND (
					(json_extract(he.data,'$.event.kind')='message' AND coalesce(json_extract(he.data,'$.event.phase'),'') NOT IN ('commentary','partial_answer')) OR
					(json_extract(he.data,'$.event.kind')='tool_end' AND json_extract(he.data,'$.event.display.kind')='command')
				)
			)
		) ORDER BY CASE json_extract(he.data,'$.event.kind') WHEN 'message' THEN 0 WHEN 'tool_end' THEN 2 ELSE 1 END,he.seq DESC LIMIT 8`, sessionID, turnID)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var item hub.HandoffExcerpt
		var raw []byte
		if err = rows.Scan(&item.Sequence, &raw); err != nil {
			return err
		}
		var entry hub.HistoryEntry
		if err = json.Unmarshal(raw, &entry); err != nil {
			return err
		}
		item.TurnID = turnID
		switch event := entry.Event; event.Kind {
		case engine.Message:
			if !event.Truncated {
				item.Role, item.Text = "assistant", event.Text
			}
		case engine.ToolEnd:
			display := event.Display
			item.Role, item.Text = "command", display.Command
			if display.ExitCode != nil {
				item.Text += "\nExit code: " + strconv.Itoa(*display.ExitCode)
			} else if display.Status != "" {
				item.Text += "\nStatus: " + display.Status
			}
			if event.Text != "" && !event.Truncated {
				item.Text += "\n" + event.Text
			}
		default:
			item.Role, item.Text = "user", entry.Input
		}
		add(item)
	}
	return rows.Err()
}
