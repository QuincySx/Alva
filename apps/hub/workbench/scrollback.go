package workbench

import (
	"bytes"
	"context"
	"errors"
	"os/exec"
	"strings"
	"time"
)

const maxHistoryBytes = 8 << 20
const HistoryRows = 10000

type historyBuffer struct{ data bytes.Buffer }

func (b *historyBuffer) Write(p []byte) (int, error) {
	if len(p) > maxHistoryBytes-b.data.Len() {
		return 0, errors.New("终端历史超过读取上限")
	}
	return b.data.Write(p)
}

// Scrollback is a single bounded snapshot of this attachment, never a poll.
// Keep the private namespace alive until the short lived hc reader exits.
func (l *Local) Scrollback(ctx context.Context) ([]string, error) {
	h := l.core
	if h == nil {
		return nil, errors.New("终端没有可用历史")
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	for !h.mu.TryLock() {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer h.mu.Unlock()
	id := l.session.target.Identity
	if !h.owned[id] || !validCoreName(id) {
		return nil, errors.New("终端已结束")
	}
	hc, err := resolveCorePath()
	if err != nil {
		return nil, err
	}
	cmd := exec.CommandContext(ctx, hc, "read", "--lines", "10000", id)
	cmd.Dir, cmd.Env, cmd.WaitDelay = h.dir, h.environment(), time.Second
	var out historyBuffer
	cmd.Stdout = &out
	if err = cmd.Run(); err != nil {
		return nil, errors.New("未能读取终端历史")
	}
	text := strings.TrimSuffix(strings.ToValidUTF8(out.data.String(), "�"), "\n")
	// Discard excessive newlines before allocating the line index.
	for i, n := len(text)-1, 0; i >= 0; i-- {
		if text[i] == '\n' {
			n++
			if n == HistoryRows {
				text = text[i+1:]
				break
			}
		}
	}
	return strings.Split(text, "\n"), nil
}
