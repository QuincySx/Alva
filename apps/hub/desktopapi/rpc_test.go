package desktopapi

import (
	"context"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

type stalledPreferences struct {
	mu      sync.Mutex
	block   bool
	entered chan struct{}
	release chan struct{}
	snap    hub.Preferences
}

func (p *stalledPreferences) Read(ctx context.Context) (hub.Preferences, error) {
	return p.Snapshot(), ctx.Err()
}

func (p *stalledPreferences) Snapshot() hub.Preferences {
	p.mu.Lock()
	block := p.block
	entered := p.entered
	release := p.release
	snap := p.snap
	p.mu.Unlock()
	if block {
		select {
		case entered <- struct{}{}:
		default:
		}
		<-release
	}
	return snap
}

func (p *stalledPreferences) Update(context.Context, hub.PreferenceUpdate) (hub.Preferences, error) {
	return p.Snapshot(), nil
}

func listenRPCTestSocket(t *testing.T) (string, net.Listener) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "alva-rpc-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	path := filepath.Join(root, "rpc.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return path, ln
}

func TestNoContextRPCTimeoutUnblocksStalledHost(t *testing.T) {
	prevTimeout := defaultNoContextTimeout
	defaultNoContextTimeout = 120 * time.Millisecond
	t.Cleanup(func() { defaultNoContextTimeout = prevTimeout })

	path, ln := listenRPCTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	prefs := &stalledPreferences{
		block:   true,
		entered: make(chan struct{}, 1),
		release: make(chan struct{}),
		snap:    hub.Preferences{Theme: "dark", FontSize: 16},
	}
	var releaseOnce sync.Once
	unblock := func() { releaseOnce.Do(func() { close(prefs.release) }) }
	defer unblock()

	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Operations: &fileFixture{}, Preferences: prefs},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return nil },
			}, nil
		})
	}()

	lostCh := make(chan error, 1)
	lease, err := Connect(ctx, path, nil, func(err error) {
		select {
		case lostCh <- err:
		default:
		}
	})
	if err != nil {
		t.Fatal(err)
	}

	start := time.Now()
	got := lease.Client.Preferences.Snapshot()
	elapsed := time.Since(start)
	if elapsed > 2*time.Second {
		t.Fatalf("no-context RPC hung for %v, want bounded timeout", elapsed)
	}
	if got.Theme != "" {
		t.Fatalf("expected zero value on timed-out Snapshot, got %+v", got)
	}
	select {
	case lostErr := <-lostCh:
		if !errors.Is(lostErr, context.DeadlineExceeded) {
			t.Fatalf("lost error = %v, want DeadlineExceeded", lostErr)
		}
	case <-time.After(time.Second):
		t.Fatal("lost handler was not notified on timeout")
	}
	if err := lease.Client.TransportError(); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("TransportError() = %v, want DeadlineExceeded", err)
	}
	seqAfterTimeout, errAfterTimeout := lease.Client.TransportErrorState()
	if seqAfterTimeout == 0 || !errors.Is(errAfterTimeout, context.DeadlineExceeded) {
		t.Fatalf("TransportErrorState() after timeout = (%d, %v), want (>0, DeadlineExceeded)", seqAfterTimeout, errAfterTimeout)
	}

	// Unblock the stalled server handler, then verify a healthy call clears
	// TransportError while keeping the monotonic error sequence incremented.
	prefs.mu.Lock()
	prefs.block = false
	prefs.mu.Unlock()
	unblock()
	if snap := lease.Client.Preferences.Snapshot(); snap.Theme != "dark" || snap.FontSize != 16 {
		t.Fatalf("recovered Snapshot = %+v, want dark/16", snap)
	}
	if err := lease.Client.TransportError(); err != nil {
		t.Fatalf("TransportError() after healthy call = %v, want nil", err)
	}
	seqAfterRecovery, errAfterRecovery := lease.Client.TransportErrorState()
	if seqAfterRecovery != seqAfterTimeout || errAfterRecovery != nil {
		t.Fatalf("TransportErrorState() after recovery = (%d, %v), want (%d, nil)", seqAfterRecovery, errAfterRecovery, seqAfterTimeout)
	}

	if _, err := lease.Close(ctx); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}

func TestSetLostHandlerNonFatalAndCallerCancelIsolation(t *testing.T) {
	path, ln := listenRPCTestSocket(t)
	serveCtx, serveCancel := context.WithCancel(t.Context())
	defer serveCancel()

	fixture := &fileFixture{stopped: make(chan struct{})}
	prefs := &stalledPreferences{snap: hub.Preferences{Theme: "light", FontSize: 14}}
	done := make(chan error, 1)
	go func() {
		done <- Serve(serveCtx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Operations: fixture, Preferences: prefs},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return nil },
			}, nil
		})
	}()

	connectCtx, connectCancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer connectCancel()

	// Connect with nil lost handler: must never panic.
	lease, err := Connect(connectCtx, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() {
		lease.pool.close()
		_ = lease.control.Close()
	}()

	// Caller-initiated context.Canceled on an error-returning RPC must not
	// mark TransportError or invoke lost.
	watchCtx, watchCancel := context.WithCancel(connectCtx)
	if err := lease.Client.WatchWorkspaceFile(watchCtx, "s", "b", "p", watchCancel); !errors.Is(err, context.Canceled) {
		t.Fatalf("WatchWorkspaceFile error = %v, want context.Canceled", err)
	}
	if err := lease.Client.TransportError(); err != nil {
		t.Fatalf("TransportError() after caller cancel = %v, want nil", err)
	}

	// Shut down the server abruptly so subsequent calls hit transport loss.
	serveCancel()
	if err := <-done; err != nil {
		t.Fatalf("Serve error = %v, want nil", err)
	}

	// Calling a no-error RPC with nil lost handler must not panic and must record TransportError.
	_ = lease.Client.Preferences.Snapshot()
	if err := lease.Client.TransportError(); err == nil {
		t.Fatal("expected non-nil TransportError after host shutdown")
	}

	// Registering SetLostHandler replays the pending transport error immediately.
	replayed := make(chan error, 1)
	lease.Client.SetLostHandler(func(err error) {
		select {
		case replayed <- err:
		default:
		}
	})
	select {
	case err := <-replayed:
		if err == nil {
			t.Fatal("expected non-nil replayed transport error")
		}
	case <-time.After(time.Second):
		t.Fatal("SetLostHandler did not replay pending transport error")
	}

	// Subsequent no-error calls invoke the registered handler non-fatally.
	nextErr := make(chan error, 1)
	lease.Client.SetLostHandler(func(err error) {
		select {
		case nextErr <- err:
		default:
		}
	})
	// Drain the immediate replay from SetLostHandler.
	<-nextErr
	_ = lease.Client.Preferences.Snapshot()
	select {
	case err := <-nextErr:
		if err == nil {
			t.Fatal("expected non-nil lost callback error")
		}
	case <-time.After(time.Second):
		t.Fatal("registered lost handler was not invoked")
	}
}

func TestCancelBlockedSendAndWedgedDrain(t *testing.T) {
	for _, send := range []bool{true, false} {
		client, peer := net.Pipe()
		reader, writer := io.Pipe()
		defer reader.Close()
		defer writer.Close()
		half := &halfPipe{Conn: client, writer: writer}
		if !send {
			half.usePipe = true
		}
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		tr := &transport{drainTimeout: 50 * time.Millisecond, dial: func(ctx context.Context) (net.Conn, error) { return half, nil }}
		done := make(chan error, 1)
		go func() { done <- tr.call("Activity", []any{ctx, strings.Repeat("x", 2<<20)}, nil) }()
		var err error
		defer peer.Close()
		peer.SetReadDeadline(time.Now().Add(3 * time.Second))
		if send {
			_, err = io.ReadFull(peer, make([]byte, 5))
		} else {
			_, err = receive(reader)
		}
		if err != nil {
			t.Fatal(err)
		}
		cancel()
		if !send {
			if _, err = reader.Read(make([]byte, 1)); err != io.EOF {
				t.Fatal(err)
			}
		}
		select {
		case err := <-done:
			if err == nil || len(tr.idle) != 0 || !send && tr.lastErr == nil {
				t.Fatal(err, tr.lastErr)
			}
		case <-time.After(2 * time.Second):
			t.Fatal("stuck", send)
		}
	}
}

// Separate request pipe delivers EOF while the reply socket remains open.
type halfPipe struct {
	net.Conn
	writer  *io.PipeWriter
	usePipe bool
}

func (c *halfPipe) Write(p []byte) (int, error) {
	if c.usePipe {
		return c.writer.Write(p)
	}
	return c.Conn.Write(p)
}
func (c *halfPipe) CloseWrite() error { return c.writer.Close() }
