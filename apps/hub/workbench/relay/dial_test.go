package relay

import (
	"context"
	"errors"
	"golang.org/x/net/websocket"
	"sync/atomic"
	"testing"
	"time"
)

// Simulate a stalled first flow. The second does a real TLS upgrade, not
// a second registration. Both losing and canceled dials must be joined.
func TestDialRelaySlowAndCanceled(t *testing.T) {
	c, _ := publicFixture(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	var calls, exited atomic.Int32
	ws, err := dialRelay(ctx, 20*time.Millisecond, func(ctx context.Context) (*websocket.Conn, error) {
		defer exited.Add(1)
		if calls.Add(1) == 1 {
			<-ctx.Done()
			return nil, ctx.Err()
		}
		return c.dial.DialContext(ctx)
	})
	if err != nil {
		t.Fatal(err)
	}
	interrupt(ws)
	if calls.Load() != 2 || exited.Load() != 2 {
		t.Fatal("stalled dial was not reaped")
	}
	calls.Store(0)
	exited.Store(0)
	_, err = dialRelay(ctx, 20*time.Millisecond, func(d context.Context) (*websocket.Conn, error) {
		defer exited.Add(1)
		if calls.Add(1) == 2 {
			cancel()
		}
		<-d.Done()
		return nil, d.Err()
	})
	if !errors.Is(err, context.Canceled) || exited.Load() != 2 {
		t.Fatal(err, exited.Load())
	}
}
