package relay

import (
	"context"
	"time"

	"golang.org/x/net/websocket"
)

// Only race the unauthenticated upgrade. The winner alone reaches attach,
// so a slow TLS link never causes a second registration or input replay.
func dialRelay(ctx context.Context, stagger time.Duration, dial func(context.Context) (*websocket.Conn, error)) (*websocket.Conn, error) {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	type result struct {
		ws  *websocket.Conn
		err error
	}
	done := make(chan result, 2)
	launch := func() { go func() { ws, err := dial(ctx); done <- result{ws, err} }() }
	launch()
	timer := time.NewTimer(stagger)
	defer timer.Stop()
	var winner *websocket.Conn
	var err error
	pending := 1
	for pending > 0 {
		select {
		case <-timer.C:
			if ctx.Err() == nil {
				pending++
				launch()
			}
		case r := <-done:
			pending--
			if r.err != nil {
				err = r.err
				continue
			}
			winner = r.ws
		case <-ctx.Done():
		}
		if ctx.Err() != nil || winner != nil {
			break
		}
	}
	if ctx.Err() != nil {
		err = ctx.Err()
		if winner != nil {
			interrupt(winner)
			winner = nil
		}
	}
	cancel()
	for ; pending > 0; pending-- {
		if r := <-done; r.ws != nil {
			interrupt(r.ws)
		}
	}
	if winner != nil {
		return winner, nil
	}
	return nil, err
}
