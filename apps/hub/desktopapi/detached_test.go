package desktopapi

import (
	"context"
	"sync/atomic"
	"testing"
	"time"
)

func TestDetachedHostStopsAfterLastTurn(t *testing.T) {
	for _, end := range []LeaseEnd{LeaseClose, LeaseUnexpectedEOF} {
		t.Run(map[LeaseEnd]string{LeaseClose: "close", LeaseUnexpectedEOF: "lost"}[end], func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
			defer cancel()
			path, ln := listenHostTestSocket(t)
			turns := &activeHostTurns{}
			turns.active.Store(true)
			ended := make(chan leaseEndRecord, 2)
			var closed atomic.Int32
			done := make(chan error, 1)
			go func() {
				done <- serveWithIdle(ctx, ln, func(context.Context, []byte) (*Owner, error) {
					return &Owner{
						Client:     &Client{Turns: turns, Operations: &blockingOps{}},
						Close:      func(context.Context) error { closed.Add(1); return nil },
						OnLeaseEnd: func(reason LeaseEnd, keep bool) { ended <- leaseEndRecord{reason, keep} },
					}, nil
				}, 40*time.Millisecond)
			}()
			l, err := Connect(ctx, path, nil, nil)
			if err != nil {
				t.Fatal(err)
			}
			if end == LeaseUnexpectedEOF {
				l.control.Close()
				l.pool.close()
			} else if keep, err := l.Close(ctx); !keep || err != nil {
				t.Fatal(keep, err)
			}
			select {
			case event := <-ended:
				if event != (leaseEndRecord{end, true}) {
					t.Fatal(event)
				}
			case <-ctx.Done():
				t.Fatal(ctx.Err())
			}
			select {
			case <-done:
				t.Fatal("owner stopped during active turn")
			case <-time.After(100 * time.Millisecond):
			}
			turns.active.Store(false)
			select {
			case err := <-done:
				if err != nil || closed.Load() != 1 || len(ended) != 0 {
					t.Fatal(err, closed.Load(), len(ended))
				}
			case <-time.After(time.Second):
				t.Fatal("detached host did not stop after the last turn")
			}
		})
	}
}

func TestReattachDuringIdleProbeKeepsNewLease(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 3*time.Second)
	defer cancel()
	path, ln := listenHostTestSocket(t)
	probing, release := make(chan struct{}), make(chan struct{})
	var calls atomic.Int32
	done := make(chan error, 1)
	go func() {
		done <- serveWithIdle(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Turns: &activeHostTurns{}, Operations: &blockingOps{}},
				Close:      func(context.Context) error { return nil },
				Compatible: func([]byte) bool { return true },
				Retain: func(context.Context, LeaseEnd) bool {
					switch calls.Add(1) {
					case 1:
						return true
					case 2:
						close(probing)
						select {
						case <-release:
						case <-ctx.Done():
						}
					}
					return false
				},
			}, nil
		}, 50*time.Millisecond)
	}()
	connect := func() *Lease {
		t.Helper()
		l, err := Connect(ctx, path, nil, nil)
		if err != nil {
			t.Fatal(err)
		}
		return l
	}
	if keep, err := connect().Close(ctx); !keep || err != nil {
		t.Fatal(keep, err)
	}
	select {
	case <-probing:
	case <-time.After(time.Second):
		t.Fatal("no follow-up retention check")
	}
	l := connect()
	close(release)
	select {
	case <-done:
		t.Fatal("stale idle result stopped the new lease")
	case <-time.After(120 * time.Millisecond):
	}
	if calls.Load() != 2 {
		t.Fatal("unexpected probe while attached")
	}
	if keep, err := l.Close(ctx); keep || err != nil {
		t.Fatal(keep, err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
