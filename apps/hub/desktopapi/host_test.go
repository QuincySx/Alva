package desktopapi

import (
	"context"
	"net"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

type stubPreferences struct {
	mu   sync.Mutex
	snap hub.Preferences
}

func (p *stubPreferences) Read(context.Context) (hub.Preferences, error) {
	return p.Snapshot(), nil
}

func (p *stubPreferences) Snapshot() hub.Preferences {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.snap
}

func (p *stubPreferences) Update(_ context.Context, update hub.PreferenceUpdate) (hub.Preferences, error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if update.SkipWorkspaceRestore != nil {
		p.snap.SkipWorkspaceRestore = *update.SkipWorkspaceRestore
	}
	if update.KeepTerminals != nil {
		p.snap.KeepTerminals = *update.KeepTerminals
	}
	return p.snap, nil
}

func (p *stubPreferences) set(prefs hub.Preferences) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.snap = prefs
}

type blockingOps struct {
	Operations
	started chan struct{}
	release chan struct{}
	exited  atomic.Bool
}

func (b *blockingOps) WatchWorkspaceFile(ctx context.Context, _, _, _ string, _ func()) error {
	close(b.started)
	select {
	case <-b.release:
	case <-ctx.Done():
	}
	b.exited.Store(true)
	return ctx.Err()
}

func listenHostTestSocket(t *testing.T) (string, net.Listener) {
	t.Helper()
	root, err := os.MkdirTemp("/tmp", "alva-host-test-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(root) })
	path := filepath.Join(root, "hub.sock")
	ln, err := net.Listen("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	return path, ln
}

type leaseEndRecord struct {
	end  LeaseEnd
	keep bool
}

func TestAutomationsPortExcludesStart(t *testing.T) {
	port := reflect.TypeFor[AutomationsPort]()
	if _, ok := port.MethodByName("Start"); ok {
		t.Fatal("AutomationsPort must not expose Start over desktop IPC")
	}
	if _, ok := methodIDs["Automations.Start"]; ok {
		t.Fatal("methodIDs must not register Automations.Start")
	}
}

func TestShouldRetainHostAlignsWithWorkspaceRecovery(t *testing.T) {
	cases := []struct {
		name  string
		prefs *hub.Preferences
		end   LeaseEnd
		want  bool
	}{
		{
			name:  "nil preferences never retains",
			prefs: nil,
			end:   LeaseClose,
			want:  false,
		},
		{
			name:  "keep terminals without skip restore retains on close",
			prefs: &hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: false},
			end:   LeaseClose,
			want:  true,
		},
		{
			name:  "keep terminals without skip restore retains on unexpected EOF",
			prefs: &hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: false},
			end:   LeaseUnexpectedEOF,
			want:  true,
		},
		{
			name:  "keep terminals with skip workspace restore does not retain on close",
			prefs: &hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: true},
			end:   LeaseClose,
			want:  false,
		},
		{
			name:  "keep terminals with skip workspace restore does not retain on unexpected EOF",
			prefs: &hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: true},
			end:   LeaseUnexpectedEOF,
			want:  false,
		},
		{
			name:  "keep terminals false does not retain",
			prefs: &hub.Preferences{KeepTerminals: false, SkipWorkspaceRestore: false},
			end:   LeaseClose,
			want:  false,
		},
		{
			name:  "explicit restart never retains even when keep terminals is true",
			prefs: &hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: false},
			end:   LeaseRestart,
			want:  false,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			client := &Client{}
			if tc.prefs != nil {
				client.Preferences = &stubPreferences{snap: *tc.prefs}
			}
			if got := ShouldRetainHost(client, tc.end); got != tc.want {
				t.Fatalf("ShouldRetainHost(%+v, %v) = %v, want %v", tc.prefs, tc.end, got, tc.want)
			}
		})
	}
}

func TestServeRetentionStopsWhenSkipWorkspaceRestoreSet(t *testing.T) {
	path, ln := listenHostTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	prefs := &stubPreferences{snap: hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: true}}
	var closed atomic.Int32
	events := make(chan leaseEndRecord, 2)
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Operations: &fileFixture{}, Preferences: prefs},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { closed.Add(1); return nil },
				OnLeaseEnd: func(end LeaseEnd, keep bool) { events <- leaseEndRecord{end: end, keep: keep} },
			}, nil
		})
	}()

	lease, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	keep, err := lease.Close(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if keep {
		t.Fatal("expected host shutdown when SkipWorkspaceRestore is true")
	}
	if err := <-done; err != nil {
		t.Fatal(err)
	}
	if closed.Load() != 1 {
		t.Fatalf("owner close count = %d, want 1", closed.Load())
	}
	ev := <-events
	if ev.end != LeaseClose || ev.keep {
		t.Fatalf("OnLeaseEnd = %+v, want LeaseClose/false", ev)
	}
}

func TestServeLeaseCloseRestartAndUnexpectedEOF(t *testing.T) {
	t.Run("acknowledged close retains and restart drains and stops", func(t *testing.T) {
		path, ln := listenHostTestSocket(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		prefs := &stubPreferences{snap: hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: false}}
		ops := &blockingOps{started: make(chan struct{}), release: make(chan struct{})}
		var openCount, closeCount atomic.Int32
		var drainedBeforeClose atomic.Bool
		events := make(chan leaseEndRecord, 4)

		done := make(chan error, 1)
		go func() {
			done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
				openCount.Add(1)
				return &Owner{
					Client:     &Client{Operations: ops, Preferences: prefs},
					Compatible: func([]byte) bool { return true },
					Close: func(context.Context) error {
						drainedBeforeClose.Store(ops.exited.Load())
						closeCount.Add(1)
						return nil
					},
					OnLeaseEnd: func(end LeaseEnd, keep bool) {
						events <- leaseEndRecord{end: end, keep: keep}
					},
				}, nil
			})
		}()

		// First lease closes normally with KeepTerminals=true -> retained.
		l1, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		keep, err := l1.Close(ctx)
		if err != nil || !keep {
			t.Fatalf("Close() = (%v, %v), want (true, nil)", keep, err)
		}
		if err := l1.Restart(ctx); err == nil {
			t.Fatal("Restart on already-retained closed lease should report error")
		}
		ev1 := <-events
		if ev1.end != LeaseClose || !ev1.keep {
			t.Fatalf("first OnLeaseEnd = %+v, want LeaseClose/true", ev1)
		}
		if closeCount.Load() != 0 {
			t.Fatalf("owner closed prematurely: %d", closeCount.Load())
		}

		// Second lease reattaches to same owner, starts an active RPC, and requests Restart.
		l2, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		if openCount.Load() != 1 {
			t.Fatalf("openCount = %d, want 1 across reconnect", openCount.Load())
		}
		watchErr := make(chan error, 1)
		go func() {
			watchErr <- l2.Client.WatchWorkspaceFile(ctx, "s", "b", "f", func() {})
		}()
		<-ops.started

		if err := l2.Restart(ctx); err != nil {
			t.Fatalf("Restart() = %v, want nil", err)
		}
		<-watchErr
		if err := <-done; err != nil {
			t.Fatalf("Serve() = %v, want nil", err)
		}
		ev2 := <-events
		if ev2.end != LeaseRestart || ev2.keep {
			t.Fatalf("second OnLeaseEnd = %+v, want LeaseRestart/false", ev2)
		}
		if closeCount.Load() != 1 {
			t.Fatalf("closeCount = %d, want 1", closeCount.Load())
		}
		if !drainedBeforeClose.Load() {
			t.Fatal("in-flight RPC was not drained before owner Close")
		}
	})

	t.Run("unexpected EOF retains when KeepTerminals is true and stops when false", func(t *testing.T) {
		path, ln := listenHostTestSocket(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		prefs := &stubPreferences{snap: hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: false}}
		var openCount, closeCount atomic.Int32
		events := make(chan leaseEndRecord, 4)
		done := make(chan error, 1)
		go func() {
			done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
				openCount.Add(1)
				return &Owner{
					Client:     &Client{Operations: &fileFixture{}, Preferences: prefs},
					Compatible: func([]byte) bool { return true },
					Close:      func(context.Context) error { closeCount.Add(1); return nil },
					OnLeaseEnd: func(end LeaseEnd, keep bool) {
						events <- leaseEndRecord{end: end, keep: keep}
					},
				}, nil
			})
		}()

		// Abrupt UI crash (EOF on control socket) while KeepTerminals=true -> retained.
		l1, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		_ = l1.control.Close()
		l1.pool.close()
		ev1 := <-events
		if ev1.end != LeaseUnexpectedEOF || !ev1.keep {
			t.Fatalf("first crash OnLeaseEnd = %+v, want LeaseUnexpectedEOF/true", ev1)
		}
		if closeCount.Load() != 0 {
			t.Fatalf("closeCount = %d, want 0", closeCount.Load())
		}

		// Reattach, flip KeepTerminals=false, and simulate abrupt UI crash -> host stops.
		l2, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		if openCount.Load() != 1 {
			t.Fatalf("openCount = %d, want 1", openCount.Load())
		}
		prefs.set(hub.Preferences{KeepTerminals: false, SkipWorkspaceRestore: false})
		_ = l2.control.Close()
		l2.pool.close()

		ev2 := <-events
		if ev2.end != LeaseUnexpectedEOF || ev2.keep {
			t.Fatalf("second crash OnLeaseEnd = %+v, want LeaseUnexpectedEOF/false", ev2)
		}
		if err := <-done; err != nil {
			t.Fatalf("Serve() = %v, want nil", err)
		}
		if closeCount.Load() != 1 {
			t.Fatalf("closeCount = %d, want 1", closeCount.Load())
		}
	})

	t.Run("unknown control byte is treated as unexpected EOF", func(t *testing.T) {
		path, ln := listenHostTestSocket(t)
		ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
		defer cancel()

		events := make(chan leaseEndRecord, 1)
		done := make(chan error, 1)
		go func() {
			done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
				return &Owner{
					Client:     &Client{Operations: &fileFixture{}},
					Compatible: func([]byte) bool { return true },
					Close:      func(context.Context) error { return nil },
					OnLeaseEnd: func(end LeaseEnd, keep bool) { events <- leaseEndRecord{end: end, keep: keep} },
				}, nil
			})
		}()

		l, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
		if err != nil {
			t.Fatal(err)
		}
		if _, err := l.control.Write([]byte{99}); err != nil {
			t.Fatal(err)
		}
		_ = l.control.Close()
		l.pool.close()

		ev := <-events
		if ev.end != LeaseUnexpectedEOF || ev.keep {
			t.Fatalf("unknown byte OnLeaseEnd = %+v, want LeaseUnexpectedEOF/false", ev)
		}
		if err := <-done; err != nil {
			t.Fatalf("Serve() = %v, want nil", err)
		}
	})
}

func TestClientCanRestartHostAndRestartHostDrains(t *testing.T) {
	var nilClient *Client
	if nilClient.CanRestartHost() {
		t.Fatal("nil client must not report CanRestartHost")
	}
	if err := nilClient.RestartHost(t.Context()); err == nil {
		t.Fatal("nil client RestartHost should fail")
	}
	direct := &Client{Operations: &fileFixture{}}
	if direct.CanRestartHost() {
		t.Fatal("direct client must not report CanRestartHost")
	}
	if err := direct.RestartHost(t.Context()); err == nil {
		t.Fatal("direct client RestartHost should fail")
	}

	path, ln := listenHostTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	prefs := &stubPreferences{snap: hub.Preferences{KeepTerminals: true, SkipWorkspaceRestore: false}}
	ops := &blockingOps{started: make(chan struct{}), release: make(chan struct{})}
	var closeCount atomic.Int32
	var drainedBeforeClose atomic.Bool
	events := make(chan leaseEndRecord, 2)
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Operations: ops, Preferences: prefs},
				Compatible: func([]byte) bool { return true },
				Close: func(context.Context) error {
					drainedBeforeClose.Store(ops.exited.Load())
					closeCount.Add(1)
					return nil
				},
				OnLeaseEnd: func(end LeaseEnd, keep bool) {
					events <- leaseEndRecord{end: end, keep: keep}
				},
			}, nil
		})
	}()

	lease, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	if !lease.Client.CanRestartHost() {
		t.Fatal("connected lease client should report CanRestartHost() == true")
	}

	watchErr := make(chan error, 1)
	go func() {
		watchErr <- lease.Client.WatchWorkspaceFile(ctx, "s", "b", "f", func() {})
	}()
	<-ops.started

	if err := lease.Client.RestartHost(ctx); err != nil {
		t.Fatalf("RestartHost() = %v, want nil", err)
	}
	<-watchErr
	if err := <-done; err != nil {
		t.Fatalf("Serve() = %v, want nil", err)
	}
	if lease.Client.CanRestartHost() {
		t.Fatal("CanRestartHost() should be false after RestartHost")
	}
	// Subsequent Lease.Close (e.g. from deferred shutdown after UI quit) is idempotent.
	if keep, err := lease.Close(ctx); err != nil || keep {
		t.Fatalf("Close() after RestartHost = (%v, %v), want (false, nil)", keep, err)
	}
	ev := <-events
	if ev.end != LeaseRestart || ev.keep {
		t.Fatalf("OnLeaseEnd = %+v, want LeaseRestart/false", ev)
	}
	if closeCount.Load() != 1 || !drainedBeforeClose.Load() {
		t.Fatalf("closeCount=%d drained=%v, want 1/true", closeCount.Load(), drainedBeforeClose.Load())
	}
}

func TestRestartAfterNonRetainedCloseErrors(t *testing.T) {
	path, ln := listenHostTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	prefs := &stubPreferences{snap: hub.Preferences{KeepTerminals: false, SkipWorkspaceRestore: false}}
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

	lease, err := Connect(ctx, path, nil, func(err error) { t.Error(err) })
	if err != nil {
		t.Fatal(err)
	}
	keep, err := lease.Close(ctx)
	if err != nil || keep {
		t.Fatalf("Close() = (%v, %v), want (false, nil)", keep, err)
	}
	if err := <-done; err != nil {
		t.Fatalf("Serve() = %v, want nil", err)
	}
	if err := lease.Restart(ctx); err == nil {
		t.Fatal("Restart() after ordinary Close() must return an error even when keep==false")
	}
}

func TestHandshakeSurvivesInitialIdleAndRearms(t *testing.T) {
	path, ln := listenHostTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 4*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		done <- serveWithIdle(ctx, ln, func(context.Context, []byte) (*Owner, error) { panic("invalid handshake should never open") }, 200*time.Millisecond)
	}()
	c, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	defer c.Close()
	time.Sleep(350 * time.Millisecond)
	// Once the invalid handshake finishes the host must allow a fresh one.
	c.Close()
	next, err := net.Dial("unix", path)
	if err != nil {
		t.Fatal(err)
	}
	next.Close()
	select {
	case e := <-done:
		if e != nil {
			t.Fatal(e)
		}
	case <-time.After(time.Second):
		t.Fatal("idle timer not rearmed")
	}
}

type activeHostTurns struct {
	TurnsPort
	active atomic.Bool
}

func (t *activeHostTurns) AnyActive() bool { return t.active.Load() }

func TestStaleIdleLeaseProtectsActiveHost(t *testing.T) {
	ln := &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()
	turns := &activeHostTurns{}
	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{Client: &Client{Turns: turns, Operations: &blockingOps{}}, Compatible: func([]byte) bool { return true }, Close: func(context.Context) error { return nil }}, nil
		})
	}()
	connect := func() *Lease {
		l, e := connectLease(ctx, nil, nil, ln.dial)
		if e != nil {
			t.Fatal(e)
		}
		return l
	}
	l := connect()
	if l.Client.Turns.AnyActive() {
		t.Fatal("expected idle")
	}
	turns.active.Swap(true)
	if l.Client.RestartHost(ctx) == nil || !l.Client.CanRestartHost() || !l.Client.Turns.AnyActive() {
		t.Fatal("lost live lease")
	}
	if keep, e := l.Close(ctx); !keep || e != nil {
		t.Fatal(keep, e)
	}
	l = connect()
	turns.active.Swap(false)
	if e := l.Restart(ctx); e != nil {
		t.Fatal(e)
	}
	if e := <-done; e != nil {
		t.Fatal(e)
	}
}

type pipeListener struct {
	net.Listener
	conns  chan net.Conn
	closed chan struct{}
	once   sync.Once
}

func (l *pipeListener) Close() error { l.once.Do(func() { close(l.closed) }); return nil }
func (l *pipeListener) Accept() (net.Conn, error) {
	select {
	case c := <-l.conns:
		return c, nil
	case <-l.closed:
		return nil, net.ErrClosed
	}
}
func (l *pipeListener) dial(ctx context.Context) (net.Conn, error) {
	c, p := net.Pipe()
	select {
	case l.conns <- p:
		return c, nil
	case <-ctx.Done():
		c.Close()
		p.Close()
		return nil, ctx.Err()
	}
}

func TestRebindAfterHostDeath(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 6*time.Second)
	defer cancel()
	spawn := func(name string, revision uint64) (*Lease, func()) {
		ln := &pipeListener{conns: make(chan net.Conn), closed: make(chan struct{})}
		owner, stop := context.WithCancel(ctx)
		done := make(chan error, 1)
		go func() {
			done <- Serve(owner, ln, func(context.Context, []byte) (*Owner, error) {
				return &Owner{Client: &Client{Description: Description{LaunchEngine: name}, Operations: &blockingOps{}, Preferences: &stubPreferences{snap: hub.Preferences{Revision: revision}}}, Close: func(context.Context) error { return nil }}, nil
			})
		}()
		l, err := connectLease(ctx, nil, nil, func(ctx context.Context) (net.Conn, error) {
			if owner.Err() != nil {
				return nil, net.ErrClosed
			}
			return ln.dial(ctx)
		})
		if err != nil {
			t.Fatal(err)
		}
		return l, func() {
			stop()
			if err := <-done; err != nil {
				t.Error(err)
			}
		}
	}
	l, kill := spawn("first", 1)
	cached := l.Client.Preferences
	if v, err := cached.Read(ctx); err != nil || v.Revision != 1 {
		t.Fatal(err)
	}
	kill()
	if _, err := cached.Read(ctx); err == nil {
		t.Fatal("expected dead host")
	}
	next, stop := spawn("second", 2)
	defer stop()
	if err := l.Rebind(next); err != nil {
		t.Fatal(err)
	}
	if v, err := cached.Read(ctx); err != nil || v.Revision != 2 || l.Client.CurrentDescription().LaunchEngine != "second" || l.Client.TransportError() != nil {
		t.Fatalf("rebind failed: %v", err)
	}
	if !l.Client.CanRestartHost() || next.Client.CanRestartHost() {
		t.Fatal("wrong lease owner")
	}
	if err := l.Client.RestartHost(ctx); err != nil {
		t.Fatal(err)
	}
}
