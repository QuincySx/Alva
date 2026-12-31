package desktopapi

import (
	"context"
	"errors"
	"io/fs"
	"net"
	"os"
	"reflect"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
)

var codes = []error{context.Canceled, context.DeadlineExceeded, engine.ErrUnsupported, fs.ErrNotExist, fs.ErrPermission, hub.ErrComposerDraftConflict, hub.ErrConnectionConflict, hub.ErrConnectionCreationConflict, hub.ErrGitReviewNotRepository, hub.ErrInvalidPluginManifest, hub.ErrLocalEnginesConflict, hub.ErrNotFound, hub.ErrPendingFull, hub.ErrPendingGone, hub.ErrPinnedBudget, hub.ErrPluginApprovalRequired, hub.ErrPluginConflict, hub.ErrPluginDigestMismatch, hub.ErrPluginNotEnabled, hub.ErrPluginNotFound, hub.ErrPluginStagingExpired, hub.ErrPreferenceConflict, hub.ErrSessionBusy, hub.ErrSessionHasWorkers, hub.ErrSessionNotRunning, hub.ErrSessionRunning, hub.ErrVersionBudget, hub.ErrVersionBusy, hub.ErrVersionUnsupported, hub.ErrWorkspaceFeaturesConflict, hub.ErrWorkspaceViewConflict, product.ErrConnectionCatalogUnavailable, product.ErrNothingToContinue, product.ErrRouteUnavailable, product.ErrRuntimeItemGone, product.ErrSubagentNotRunning, product.ErrSubagentTranscriptUnsupported, product.ErrWorkspaceReferenceChanged, projectfiles.ErrImagePreviewLimit, projectfiles.ErrMediaPreviewLimit, storage.ErrMemoryChanged, hub.ErrCompanionConflict, hub.ErrCompanionDisabled, hub.ErrConnectorUnavailable}

type failure struct {
	Message string
	Code    int
	Fields  product.FieldErrors
}

func (f failure) Error() string { return f.Message }
func (f failure) Unwrap() error {
	if f.Code > 0 && f.Code <= len(codes) {
		return codes[f.Code-1]
	}
	return nil
}
func (c *codec) result(v reflect.Value) {
	if v.Type() != reflect.TypeFor[error]() {
		c.walk(v, 0)
		return
	}
	var f failure
	if !c.read && !v.IsNil() {
		e := v.Interface().(error)
		f.Message = e.Error()
		errors.As(e, &f.Fields)
		for i, code := range codes {
			if errors.Is(e, code) {
				f.Code = i + 1
				break
			}
		}
	}
	c.field(&f)
	if c.read && f.Message != "" {
		if f.Fields != nil {
			v.Set(reflect.ValueOf(f.Fields))
		} else {
			v.Set(reflect.ValueOf(f))
		}
	}
}

// defaultNoContextTimeout bounds RPC calls whose port method does not take a
// context.Context so a stalled Hub cannot hang callers indefinitely.
var defaultNoContextTimeout = 5 * time.Second

type transport struct {
	replacement  atomic.Pointer[transport]
	description  Description
	owner        *transport
	drainTimeout time.Duration
	pool
	dial    func(context.Context) (net.Conn, error)
	lostMu  sync.Mutex
	lost    func(error)
	lastErr error
	errSeq  uint64
}

func (t *transport) current() *transport {
	if next := t.replacement.Load(); next != nil {
		return next
	}
	return t
}

func (c *Client) CurrentDescription() Description {
	if ops, ok := c.Operations.(remoteOperations); ok && ops.transport != nil {
		if next := ops.replacement.Load(); next != nil {
			return next.description
		}
	}
	return c.Description
}

func (t *transport) notifyLost(active *transport, err error) {
	if err == nil {
		return
	}
	t.lostMu.Lock()
	if active != t.current() {
		t.lostMu.Unlock()
		return
	}
	if t.lastErr == nil {
		t.lastErr = err
		t.errSeq++
	}
	fn := t.lost
	t.lostMu.Unlock()
	if fn != nil {
		fn(err)
	}
}

// SetLostHandler registers or replaces the non-fatal callback invoked when a
// remote IPC call without an error return fails at the transport layer. If a
// transport error was already observed before registration, fn is notified.
func (c *Client) SetLostHandler(fn func(error)) {
	if c == nil {
		return
	}
	ops, ok := c.Operations.(remoteOperations)
	if !ok || ops.transport == nil {
		return
	}
	t := ops.transport
	t.lostMu.Lock()
	t.lost = fn
	pending := t.lastErr
	t.lostMu.Unlock()
	if fn != nil && pending != nil {
		fn(pending)
	}
}

// TransportError returns the most recent non-canceled transport failure
// observed on a remote Client, or nil for healthy/direct clients.
func (c *Client) TransportError() error {
	_, err := c.TransportErrorState()
	return err
}

// TransportErrorState returns a monotonic counter bumped on every non-canceled
// transport failure alongside the most recent unresolved transport error.
// Callers spanning multiple no-error RPCs can compare the sequence before and
// after a batch so a later succeeding RPC cannot mask a mid-batch failure.
func (c *Client) TransportErrorState() (uint64, error) {
	if c == nil {
		return 0, nil
	}
	ops, ok := c.Operations.(remoteOperations)
	if !ok || ops.transport == nil {
		return 0, nil
	}
	t := ops.transport
	t.lostMu.Lock()
	defer t.lostMu.Unlock()
	return t.errSeq, t.lastErr
}

func (p remoteOperations) ObserveSessionActivity(id string) func(context.Context) (product.SessionActivity, error) {
	return func(ctx context.Context) (a product.SessionActivity, err error) {
		p.invoke("Activity", []any{ctx, id}, []any{&a, &err})
		return
	}
}
func (t *transport) invoke(name string, args, out []any) {
	active := t.current()
	if err := active.call(name, args, out); err != nil {
		if len(out) > 0 {
			if dst, ok := out[len(out)-1].(*error); ok {
				*dst = err
				return
			}
		}
		t.notifyLost(active, err)
	}
}

// Each call owns its connection. Interrupt a canceled send immediately.
// Once sent, half-close and give the owner a bounded interval to clean up.
// Calls without a caller context use a bounded deadline and close the socket
// on timeout so a wedged Hub cannot hang the caller indefinitely.
func (t *transport) call(name string, args, out []any) error {
	ctx := context.Background()
	hasContext := false
	req := packet(nil)
	id, ok := methodIDs[name]
	if !ok {
		return errPacket
	}
	req.number(id)
	var cb reflect.Value
	for _, arg := range args {
		if x, ok := arg.(context.Context); ok {
			ctx = x
			hasContext = true
			continue
		}
		v := reflect.ValueOf(arg)
		if v.Kind() == reflect.Func {
			cb = v
			enabled := !v.IsNil()
			req.field(&enabled)
			continue
		}
		req.walk(v, 0)
	}
	if req.err != nil {
		return req.err
	}
	if !hasContext && defaultNoContextTimeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, defaultNoContextTimeout)
		defer cancel()
	}
	finishErr := func(err error) error {
		root := t
		if t.owner != nil {
			root = t.owner
		}
		root.lostMu.Lock()
		defer root.lostMu.Unlock()
		if root.current() != t {
			return err
		}
		if err == nil {
			root.lastErr = nil
			return nil
		}
		if !hasContext && ctx.Err() != nil {
			err = ctx.Err()
		}
		callerCanceled := hasContext && errors.Is(ctx.Err(), context.Canceled)
		if !callerCanceled || errors.Is(err, os.ErrDeadlineExceeded) {
			root.lastErr = err
			root.errSeq++
		}
		return err
	}
	conn, err := t.take(ctx)
	if err != nil {
		return finishErr(err)
	}
	reusable := false
	defer func() {
		if !reusable {
			conn.Close()
		}
	}()
	var stop, stopWrite func() bool
	if hasContext {
		// Interrupt a blocked send without racing a successful send's reply drain.
		stopWrite = context.AfterFunc(ctx, func() { _ = conn.SetWriteDeadline(time.Now()) })
	} else {
		stop = context.AfterFunc(ctx, func() {
			_ = conn.SetDeadline(time.Now())
			_ = conn.Close()
		})
		defer stop()
	}
	err = req.send(conn)
	if hasContext {
		stopWrite()
	}
	if err != nil {
		if hasContext && ctx.Err() != nil {
			return ctx.Err()
		}
		return finishErr(err)
	}
	if hasContext {
		stop = context.AfterFunc(ctx, func() {
			if w, ok := conn.(interface{ CloseWrite() error }); ok {
				bound := t.drainTimeout
				if bound <= 0 {
					bound = 8 * time.Second
				}
				if w.CloseWrite() != nil || conn.SetDeadline(time.Now().Add(bound)) != nil {
					conn.Close()
				}
			} else {
				conn.Close()
			}
		})
		defer stop()
	}
	for {
		rep, err := receive(conn)
		if err != nil {
			return finishErr(err)
		}
		var callback bool
		rep.field(&callback)
		if !callback {
			for _, ptr := range out {
				rep.result(reflect.ValueOf(ptr).Elem())
			}
			if e := rep.done(); e != nil {
				return finishErr(e)
			}
			if stop() && ctx.Err() == nil {
				reusable = true
				t.put(conn)
			}
			return finishErr(nil)
		}
		if !cb.IsValid() || cb.IsNil() {
			return finishErr(errPacket)
		}
		a := make([]reflect.Value, cb.Type().NumIn())
		for i := range a {
			a[i] = reflect.New(cb.Type().In(i)).Elem()
			rep.walk(a[i], 0)
		}
		if err := rep.done(); err != nil {
			return finishErr(err)
		}
		ack := packet(nil)
		for _, v := range cb.Call(a) {
			ack.result(v)
		}
		if err := ack.send(conn); err != nil && ctx.Err() == nil {
			return finishErr(err)
		}
	}
}

var contextType = reflect.TypeFor[context.Context]()

// Register methods from the narrow port interfaces only. Never perform
// reflection by a peer-supplied name on the underlying product service.
func routes(c *Client) (Description, map[string]reflect.Value) {
	d := c.Description
	d.Features = map[string]bool{}
	methods := map[string]reflect.Value{}
	v := reflect.ValueOf(c).Elem()
	for i := 0; i < v.NumField(); i++ {
		f := v.Field(i)
		if f.Kind() != reflect.Interface || f.IsNil() {
			continue
		}
		group := v.Type().Field(i).Name
		d.Features[group] = true
		for j := 0; j < f.NumMethod(); j++ {
			m := f.Type().Method(j)
			if m.Name != "ObserveSessionActivity" {
				methods[group+"."+m.Name] = f.Method(j)
			}
		}
	}

	// Keep the incremental observation cache in the owner. A desktop can
	// open at most eight windows and never needs a full history rescan per poll.
	var observers sync.Mutex
	readers := map[string]func(context.Context) (product.SessionActivity, error){}
	methods["Activity"] = reflect.ValueOf(func(ctx context.Context, id string) (product.SessionActivity, error) {
		observers.Lock()
		read := readers[id]
		if read == nil {
			if len(readers) >= 8 {
				for key := range readers {
					delete(readers, key)
					break
				}
			}
			read = c.ObserveSessionActivity(id)
			readers[id] = read
		}
		observers.Unlock()
		return read(ctx)
	})
	return d, methods
}

func dispatch(parent context.Context, conn net.Conn, request *codec, method reflect.Value, replies <-chan *codec) bool {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	var mu sync.Mutex
	typ := method.Type()
	args := make([]reflect.Value, typ.NumIn())
	for i := range args {
		t := typ.In(i)
		switch {
		case t == contextType:
			args[i] = reflect.ValueOf(ctx)
		case t.Kind() == reflect.Func:
			var enabled bool
			request.field(&enabled)
			if !enabled {
				args[i] = reflect.Zero(t)
				continue
			}
			args[i] = reflect.MakeFunc(t, func(in []reflect.Value) []reflect.Value {
				mu.Lock()
				defer mu.Unlock()
				q := packet(nil)
				callback := true
				q.field(&callback)
				for _, a := range in {
					q.walk(a, 0)
				}
				var err error
				if err = q.send(conn); err == nil {
					select {
					case r := <-replies:
						if t.NumOut() > 0 {
							r.result(reflect.ValueOf(&err).Elem())
						}
						if e := r.done(); e != nil {
							err = e
							cancel()
						}
					case <-ctx.Done():
						err = ctx.Err()
					}
				} else {
					cancel()
				}
				if t.NumOut() == 0 {
					return nil
				}
				return []reflect.Value{reflect.ValueOf(&err).Elem()}
			})
		default:
			args[i] = reflect.New(t).Elem()
			request.walk(args[i], 0)
		}
	}
	if request.done() != nil {
		return false
	}
	var values []reflect.Value
	if typ.IsVariadic() {
		values = method.CallSlice(args)
	} else {
		values = method.Call(args)
	}
	mu.Lock()
	defer mu.Unlock()
	resp := packet(nil)
	callback := false
	resp.field(&callback)
	for _, v := range values {
		resp.result(v)
	}
	return resp.send(conn) == nil && ctx.Err() == nil
}
