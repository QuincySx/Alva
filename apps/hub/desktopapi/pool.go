package desktopapi

import (
	"context"
	"net"
	"reflect"
	"sync"
)

// Increment (toward more negative values) whenever the positional codec,
// port method table, or any wire-encoded struct layout changes incompatibly.
// Negative revisions cannot collide with legacy filesystem timestamps.
//
// History:
//
//	-1: 2026.12.27 release baseline (a9757d34, 133 Operations methods)
//	-2: 2026-12-28 baseline (151 Operations methods + trace/bot/companion fields)
//	-3: 2026-12-28 AttentionPort + PullRequestsPort for right-side group panel
//	-4: 2026-12-29 Session.ModeID for open ModeProfile blocks
//	-5: 2026-12-30 media input capabilities and per-modality reader settings
//	-6: 2026-12-30 pinned attachment recipients and launch-provider image input
//	-7: 2026-12-30 scoped worker messages, lead inbox cursor and split chat bindings
//	-8: 2026-12-30 durable concurrent group admissions
//	-9: 2026-12-30 reviewed private Bot profile bindings
//	-10: 2026-12-30 per-member pending state in group reviews
//	-11: 2026-12-30 worker queue blocking reason in status and overview
//	-17: 2026-12-30 task-scoped supervisor relationships in Bot overview
//	-18: 2026-12-31 ConnectorsPort for live global IM connectors
const ProtocolRevision int64 = -19

// IDs are local to a protocol revision. Derive them from the port types,
// independent of which optional services happen to be installed.
var methodIDs = func() map[string]uint64 {
	ids := map[string]uint64{"Activity": 1}
	t := reflect.TypeFor[Client]()
	for i := 0; i < t.NumField(); i++ {
		f := t.Field(i)
		if f.Type.Kind() != reflect.Interface {
			continue
		}
		for j := 0; j < f.Type.NumMethod(); j++ {
			m := f.Type.Method(j)
			if m.Name != "ObserveSessionActivity" {
				ids[f.Name+"."+m.Name] = uint64(len(ids) + 1)
			}
		}
	}
	return ids
}()

// One in-flight request per socket. A subscription occupies its own socket;
// a cancellation half-closes it and never affects another request.
type pool struct {
	mu     sync.Mutex
	idle   []net.Conn
	closed bool
}

func (t *transport) take(ctx context.Context) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	t.mu.Lock()
	if t.closed {
		t.mu.Unlock()
		return nil, net.ErrClosed
	}
	if n := len(t.idle); n != 0 {
		c := t.idle[n-1]
		t.idle[n-1] = nil
		t.idle = t.idle[:n-1]
		t.mu.Unlock()
		return c, nil
	}
	t.mu.Unlock()
	return t.dial(ctx)
}
func (p *pool) put(c net.Conn) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.closed || len(p.idle) >= 8 {
		c.Close()
		return
	}
	p.idle = append(p.idle, c)
}
func (p *pool) close() {
	p.mu.Lock()
	p.closed = true
	idle := p.idle
	p.idle = nil
	p.mu.Unlock()
	for _, c := range idle {
		c.Close()
	}
}

func serveCalls(parent context.Context, conn net.Conn, methods map[uint64]reflect.Value) {
	ctx, cancel := context.WithCancel(parent)
	incoming := make(chan *codec)
	done := make(chan struct{})
	go func() {
		defer close(done)
		defer cancel()
		for {
			msg, err := receive(conn)
			if err != nil {
				return
			}
			select {
			case incoming <- msg:
			case <-ctx.Done():
				return
			}
		}
	}()
	defer func() { cancel(); conn.Close(); <-done }()
	for {
		select {
		case <-ctx.Done():
			return
		case req := <-incoming:
			m := methods[req.number(0)]
			if !m.IsValid() || ctx.Err() != nil || !dispatch(ctx, conn, req, m, incoming) {
				return
			}
		}
	}
}
