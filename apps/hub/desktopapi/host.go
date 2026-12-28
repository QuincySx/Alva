package desktopapi

import (
	"context"
	"crypto/rand"
	"errors"
	"io"
	"maps"
	"net"
	"reflect"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/link"
)

// Lease holds a UI lifetime independently of window, watch and command sockets.
type Lease struct {
	pool    *pool
	Client  *Client
	control net.Conn
	mu      sync.Mutex
	ended   LeaseEnd
	keep    bool
	err     error
}
type welcome struct {
	Description Description
	Key         [32]byte
	Problem     string
}

var ErrIncompatible = errors.New("后台 Hub 的版本或启动配置不同，请先用原配置关闭后台服务")
var ErrRetired = errors.New("后台 Hub 已安全退出")

var clientLeases sync.Map // *Client -> *Lease

// The socket is private to this user and profile. An additional, ephemeral
// key scopes requests to one live lease, even if a pathname gets reused.
func Connect(ctx context.Context, path string, config []byte, lost func(error)) (*Lease, error) {
	dial := func(ctx context.Context) (net.Conn, error) {
		d := net.Dialer{Timeout: 3 * time.Second}
		return d.DialContext(ctx, "unix", path)
	}
	return connectLease(ctx, config, lost, dial)
}
func connectLease(ctx context.Context, config []byte, lost func(error), dial func(context.Context) (net.Conn, error)) (*Lease, error) {
	conn, e := dial(ctx)
	if e != nil {
		return nil, e
	}
	ok := false
	defer func() {
		if !ok {
			conn.Close()
		}
	}()
	stop := context.AfterFunc(ctx, func() { conn.Close() })
	defer stop()
	req := packet(nil)
	req.number(1)
	req.raw(config)
	if e = req.send(conn); e != nil {
		return nil, e
	}
	r, e := receive(conn)
	if e != nil {
		return nil, e
	}
	var w welcome
	r.field(&w)
	if e = r.done(); e != nil {
		return nil, e
	}
	if w.Problem != "" {
		switch w.Problem {
		case ErrIncompatible.Error():
			return nil, ErrIncompatible
		case ErrRetired.Error():
			return nil, ErrRetired
		}
		return nil, errors.New(w.Problem)
	}
	if w.Key == [32]byte{} || !w.Description.Features["Operations"] {
		return nil, errPacket
	}
	if !stop() {
		return nil, ctx.Err()
	}
	t := &transport{lost: lost, dial: func(ctx context.Context) (net.Conn, error) {
		c, e := dial(ctx)
		if e != nil {
			return nil, e
		}
		a := packet(nil)
		a.number(2)
		a.raw(w.Key[:])
		if e = a.send(c); e != nil {
			c.Close()
			return nil, e
		}
		return c, nil
	}}
	ok = true
	client := newClient(t, w.Description)
	lease := &Lease{pool: &t.pool, Client: client, control: conn}
	clientLeases.Store(client, lease)
	return lease, nil
}

// LeaseEnd describes how a desktop UI lease terminated on the control socket.
type LeaseEnd uint8

const (
	// LeaseUnexpectedEOF indicates the control socket closed or failed without
	// an explicit lease-close command (e.g., abrupt UI crash or host shutdown).
	LeaseUnexpectedEOF LeaseEnd = iota
	// LeaseClose indicates an acknowledged normal UI close/detach. The host
	// retains or stops according to its retention policy.
	LeaseClose
	// LeaseRestart indicates an acknowledged UI request to drain and stop the
	// host so the next attach starts a fresh backend instance, regardless of
	// background retention preferences.
	LeaseRestart
)

func (l *Lease) Close(ctx context.Context) (bool, error) {
	return l.closeWith(ctx, LeaseClose)
}

// Restart sends an explicit restart signal on the control socket, draining
// active RPCs and shutting down the managed host even when retention is on.
func (l *Lease) Restart(ctx context.Context) error {
	keep, err := l.closeWith(ctx, LeaseRestart)
	if err != nil {
		return err
	}

	if keep {
		return errors.New("desktop host refused restart")
	}
	return nil
}

func (l *Lease) closeWith(ctx context.Context, command LeaseEnd) (bool, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ended != LeaseUnexpectedEOF {
		if command == LeaseRestart && l.ended != LeaseRestart {
			return l.keep, errors.New("desktop lease already closed")
		}
		return l.keep, l.err
	}
	if err := ctx.Err(); err != nil {
		return true, err
	}
	stop := context.AfterFunc(ctx, func() { l.control.Close() })
	defer stop()
	var problem string
	_, err := l.control.Write([]byte{byte(command)})
	if err == nil {
		r, e := receive(l.control)
		err = e
		if err == nil {
			r.field(&l.keep)
			r.field(&problem)
			err = r.done()
		}
	}
	if err == nil && command == LeaseRestart && l.keep && problem != "" {
		// The owner refused before invalidating the lease key. Retry on this socket.
		l.keep = false
		return true, errors.New(problem)
	}
	if problem != "" {
		err = errors.New(problem)
	}
	l.err = err
	l.ended = command
	clientLeases.Delete(l.Client)
	l.pool.close()
	l.control.Close()
	return l.keep, l.err
}

// ShouldRetainHost decides preference-based retention. Serve separately
// protects active turns on close or disconnect and rejects a busy restart.
func ShouldRetainHost(client *Client, end LeaseEnd) bool {
	if end == LeaseRestart || client == nil || client.Preferences == nil {
		return false
	}
	prefs := client.Preferences.Snapshot()
	return prefs.KeepTerminals && !prefs.SkipWorkspaceRestore
}

type Owner struct {
	Client     *Client
	Close      func(context.Context) error
	Compatible func([]byte) bool
	// Retire checks the launcher capability and active work on mismatch.
	// A nil hook never authorizes replacing an owner.
	Retire func([]byte) error
	// Retain overrides the preference check. It must be a bounded, read-only
	// probe: a detached host repeats it and a client can reattach during it.
	Retain func(context.Context, LeaseEnd) bool
	// OnLeaseEnd, if non-nil, runs after active calls drain and before the host
	// releases the lease or begins shutdown.
	OnLeaseEnd func(end LeaseEnd, keep bool)
}

func (o *Owner) activeTurn() bool { return o.Client.Turns != nil && o.Client.Turns.AnyActive() }

func (o *Owner) retain(ctx context.Context, end LeaseEnd) bool {
	if end == LeaseRestart {
		return false
	}
	if o.activeTurn() {
		return true
	}
	if o.Retain != nil {
		return o.Retain(ctx, end) || o.activeTurn()
	}
	return ShouldRetainHost(o.Client, end)
}

type host struct {
	mu               sync.Mutex
	owner            *Owner
	key              [32]byte
	lease            context.Context
	active           sync.WaitGroup
	methods          map[uint64]reflect.Value
	description      Description
	opening, closing bool
	handshakes       int
	cancelDetached   context.CancelFunc
}

// Reattachment invalidates this particular detached period under the same
// lock as shutdown, even if another detach occurs while the probe runs.
func (h *host) watchDetached(ctx context.Context, stop context.CancelFunc, owner *Owner, end LeaseEnd, interval time.Duration) {
	timer := time.NewTimer(interval)
	defer timer.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-timer.C:
		}
		// Storage checks must never hold the connection lock.
		if !owner.retain(ctx, end) {
			h.mu.Lock()
			if ctx.Err() == nil && !h.closing && h.lease == nil && h.handshakes == 0 {
				h.closing = true
				stop()
			}
			h.mu.Unlock()
		}
		timer.Reset(interval)
	}
}

func Serve(ctx context.Context, ln net.Listener, open func(context.Context, []byte) (*Owner, error)) error {
	return serveWithIdle(ctx, ln, open, 30*time.Second)
}
func serveWithIdle(ctx context.Context, ln net.Listener, open func(context.Context, []byte) (*Owner, error), timeout time.Duration) error {
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	defer ln.Close()
	var h host
	var all sync.WaitGroup
	// The initial connection deadline is distinct from detached retention.
	// An obsolete callback cannot expire a subsequent handshake.
	var idle *time.Timer
	var epoch uint64
	arm := func() {
		epoch++
		ticket := epoch
		idle = time.AfterFunc(timeout, func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			if ticket == epoch && h.owner == nil && h.handshakes == 0 && !h.opening {
				h.closing = true
				stop()
			}
		})
	}
	arm()
	defer func() { idle.Stop() }()
	retiring := false
	end := context.AfterFunc(ctx, func() { ln.Close() })
	defer end()
	var reply net.Conn
	var acceptErr error
	for {
		conn, e := ln.Accept()
		if e != nil {
			if ctx.Err() == nil {
				acceptErr = e
			}
			stop()
			break
		}
		h.mu.Lock()
		if h.closing || ctx.Err() != nil {
			h.mu.Unlock()
			conn.Close()
			break
		}
		h.handshakes++
		epoch++
		idle.Stop()
		h.mu.Unlock()
		all.Go(func() {
			defer func() {
				h.mu.Lock()
				h.handshakes--
				if h.handshakes == 0 && h.owner == nil && !h.closing && ctx.Err() == nil {
					arm()
				}
				retained := reply == conn
				h.mu.Unlock()
				if !retained {
					conn.Close()
				}
			}()
			conn.SetReadDeadline(time.Now().Add(5 * time.Second))
			initial, e := receive(conn)
			if e != nil {
				return
			}
			switch initial.number(0) {
			case 1:
				config := initial.raw(nil)
				if initial.done() != nil {
					return
				}
				h.mu.Lock()
				if h.opening || h.closing || h.lease != nil {
					h.mu.Unlock()
					sendWelcome(conn, welcome{Problem: "此工作台已有桌面连接或正在关闭"})
					return
				}
				h.opening = true
				current := h.owner
				h.mu.Unlock()
				if current == nil {
					current, e = open(ctx, config)
				} else if !current.Compatible(config) {
					e = ErrIncompatible
					if current.Retire != nil {
						e = current.Retire(config)
						if e == nil {
							h.mu.Lock()
							h.opening = false
							h.closing = true
							retiring = true
							reply = conn
							h.mu.Unlock()
							stop()
							return
						}
					}
				}
				h.mu.Lock()
				h.opening = false
				if e != nil {
					if h.owner == nil {
						h.closing = true
						stop()
					}
					h.mu.Unlock()
					sendWelcome(conn, welcome{Problem: e.Error()})
					return
				}
				if h.owner == nil {
					h.owner = current
					desc, methods := routes(current.Client)
					h.description = desc
					h.methods = make(map[uint64]reflect.Value, len(methods))
					for name, m := range methods {
						if id := methodIDs[name]; id != 0 {
							h.methods[id] = m
						}
					}
				}
				if h.cancelDetached != nil {
					h.cancelDetached()
					h.cancelDetached = nil
				}
				lease, cancel := context.WithCancel(ctx)
				h.lease = lease
				rand.Read(h.key[:])
				w := welcome{Key: h.key, Description: h.description}
				h.mu.Unlock()
				conn.SetReadDeadline(time.Time{})
				interrupt := context.AfterFunc(ctx, func() { conn.SetReadDeadline(time.Now()) })
				reason := LeaseUnexpectedEOF
				var b [1]byte
				if sendWelcome(conn, w) == nil {
					for {
						if _, e = io.ReadFull(conn, b[:]); e != nil {
							break
						}
						if LeaseEnd(b[0]) == LeaseRestart && current.activeTurn() {
							finish(conn, true, errors.New("还有任务在运行"))
							continue
						}
						switch LeaseEnd(b[0]) {
						case LeaseClose, LeaseRestart:
							reason = LeaseEnd(b[0])
						}
						break
					}
				}
				interrupt()
				cancel()
				h.mu.Lock()
				h.key = [32]byte{}
				h.mu.Unlock()
				h.active.Wait()
				keep := ctx.Err() == nil && current.retain(ctx, reason)
				if current.OnLeaseEnd != nil {
					current.OnLeaseEnd(reason, keep)
				}
				acknowledged := reason == LeaseClose || reason == LeaseRestart
				h.mu.Lock()
				h.lease = nil
				if keep {
					detached, cancelDetached := context.WithCancel(ctx)
					h.cancelDetached = cancelDetached
					all.Go(func() { h.watchDetached(detached, stop, current, reason, timeout) })
				} else {
					h.closing = true
					if acknowledged {
						reply = conn
					}
					stop()
				}
				h.mu.Unlock()
				if keep && acknowledged {
					finish(conn, true, nil)
				}
			case 2:
				key := initial.raw(nil)
				if initial.done() != nil || len(key) != 32 {
					return
				}
				h.mu.Lock()
				lease := h.lease
				if lease == nil || lease.Err() != nil || h.key != [32]byte(key) {
					h.mu.Unlock()
					return
				}
				h.active.Add(1)
				h.mu.Unlock()
				defer h.active.Done()
				conn.SetReadDeadline(time.Time{})
				interrupt := context.AfterFunc(lease, func() { conn.SetDeadline(time.Now()) })
				defer interrupt()
				serveCalls(lease, conn, h.methods)
			}
		})
	}
	all.Wait()
	if h.owner != nil {
		shutdown, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		acceptErr = errors.Join(acceptErr, h.owner.Close(shutdown))
	}
	if reply != nil {
		if retiring {
			problem := ErrRetired.Error()
			if acceptErr != nil {
				problem = acceptErr.Error()
			}
			sendWelcome(reply, welcome{Problem: problem})
		} else {
			finish(reply, false, acceptErr)
		}
		reply.Close()
	}
	return acceptErr
}
func sendWelcome(conn net.Conn, w welcome) error { b := packet(nil); b.field(&w); return b.send(conn) }
func finish(conn net.Conn, keep bool, err error) {
	problem := ""
	if err != nil {
		problem = err.Error()
	}
	b := packet(nil)
	b.field(&keep)
	b.field(&problem)
	_ = b.send(conn)
}

func (c *Client) Path() link.Path {
	if _, ok := c.Operations.(remoteOperations); ok {
		return link.Unix
	}
	return link.Direct
}

// CanRestartHost reports whether this client is backed by a live managed
// desktop host lease that supports an explicit drained restart.
func (c *Client) CanRestartHost() bool {
	if c == nil {
		return false
	}
	_, ok := clientLeases.Load(c)
	return ok
}

// RestartHost leaves the lease connected on an active-turn refusal.
// An accepted restart drains RPCs regardless of retention preferences.
func (c *Client) RestartHost(ctx context.Context) error {
	if c == nil {
		return errors.New("desktop host unavailable")
	}
	v, ok := clientLeases.Load(c)
	if !ok {
		return errors.New("desktop host unavailable")
	}
	return v.(*Lease).Restart(ctx)
}

// Rebind consumes a fresh lease while keeping all previously distributed ports
// and the original control owner stable. In-flight calls retain their old pool.
func (l *Lease) Rebind(next *Lease) error {
	l.mu.Lock()
	defer l.mu.Unlock()
	clientLeases.Delete(next.Client)
	if l.ended != LeaseUnexpectedEOF || !maps.Equal(l.Client.Features, next.Client.Features) {
		next.pool.close()
		next.control.Close()
		return ErrIncompatible
	}
	root := l.Client.Operations.(remoteOperations).transport
	fresh := next.Client.Operations.(remoteOperations).transport
	fresh.description = next.Client.Description
	fresh.owner = root
	oldPool, oldControl := l.pool, l.control
	l.pool, l.control = next.pool, next.control
	root.lostMu.Lock()
	root.replacement.Swap(fresh)
	root.lastErr = nil
	root.errSeq++
	root.lostMu.Unlock()
	oldPool.close()
	oldControl.Close()
	return nil
}
