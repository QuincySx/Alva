package relay

import (
	"bufio"
	"context"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httputil"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/platform/system/loopback"
	"github.com/hashicorp/yamux"
	"golang.org/x/net/websocket"
)

// The tunnel transports HTTP streams, never a target address. The host
// parses each request again and owns the one allowed destination.
func ShareDevPort(ctx context.Context, cfg Config, port int, announce func(string) error) error {
	if port < 1 || port > 65535 || cfg.Server == "" || cfg.Listen != "" || cfg.AutoRoute || cfg.AllowInput || cfg.VTStream || cfg.FilesRoot != "" || cfg.Backend != "" || cfg.TerminalID != "" || cfg.Lifetime <= 0 || cfg.Lifetime > time.Hour || announce == nil {
		return errors.New("choose one development port and a dedicated relay invitation")
	}
	c, err := cfg.remote(ctx)
	if err != nil {
		return err
	}
	target := fmt.Sprintf("127.0.0.1:%d", port)
	return c.share(ctx, host{dev: func(ctx context.Context, s *publicStream) {
		mux, e := yamux.Server(&devStream{s: s}, devMuxConfig())
		if e != nil {
			return
		}
		defer mux.Close()
		serveDev(ctx, mux, mux, "", target, nil)
	}}, cfg.Lifetime, func(raw string) error { return announce(strings.Replace(raw, "/#v1.", "/#dev1.", 1)) })
}

// Prefix every encrypted record, including one-byte writes, with the dev
// protocol version. WebSocket messages are bounded independently of HTTP.
type devStream struct {
	s    *publicStream
	rest []byte
}

func (d *devStream) Close() error { interrupt(d.s.ws); return nil }
func (d *devStream) Read(p []byte) (int, error) {
	if len(d.rest) == 0 {
		b, err := d.s.decrypt(time.Time{})
		if err != nil {
			return 0, err
		}
		if len(b) < 2 || b[0] != 1 {
			return 0, errWire
		}
		d.rest = b[1:]
	}
	n := copy(p, d.rest)
	d.rest = d.rest[n:]
	return n, nil
}
func (d *devStream) Write(p []byte) (int, error) {
	n := 0
	for len(p) > 0 {
		size := min(len(p), 65535)
		if err := d.s.encrypt(append([]byte{1}, p[:size]...)); err != nil {
			return n, err
		}
		n += size
		p = p[size:]
	}
	return n, nil
}
func devMuxConfig() *yamux.Config {
	c := yamux.DefaultConfig()
	c.LogOutput = io.Discard
	c.AcceptBacklog = 16
	c.StreamOpenTimeout = 8 * time.Second
	c.StreamCloseTimeout = 5 * time.Second
	return c
}

// A separate, unguessable localhost origin isolates preview scripts from
// the relay viewer, Hub, and other local apps. The listener is loopback only.
func OpenDevPort(ctx context.Context, server, ca string, in io.Reader, announce func(string) error) error {
	authority, err := PublicAuthority(server)
	if err != nil || announce == nil || in == nil {
		return errors.New("expected trusted relay origin and invitation on stdin")
	}
	raw, err := bufio.NewReader(io.LimitReader(in, 2048)).ReadString('\n')
	if err != nil && err != io.EOF {
		return err
	}
	token, ok := strings.CutPrefix(strings.TrimSpace(raw), "https://"+authority+"/#dev1.")
	if !ok || !validToken(token) {
		return errors.New("invalid development invitation for this relay")
	}
	secret, _ := base64.RawURLEncoding.DecodeString(token)
	address := authority
	if strings.HasSuffix(address, "]") {
		address += ":443"
	}
	cfg, err := websocket.NewConfig("wss://"+address+"/viewer", "https://"+authority)
	if err != nil {
		return err
	}
	cfg.TlsConfig, err = relayTLS(cfg.Location.Hostname(), ca)
	if err != nil {
		return err
	}
	dial, stop := context.WithTimeout(ctx, 10*time.Second)
	ws, err := cfg.DialContext(dial)
	stop()
	if err != nil {
		return err
	}
	defer interrupt(ws)
	cancel := context.AfterFunc(ctx, func() { interrupt(ws) })
	defer cancel()
	ws.MaxPayloadBytes = 96 << 10
	v := &publicStream{ws: ws}
	if err = v.send(map[string]string{"type": "join", "token": roomID(secret)}); err != nil {
		return err
	}
	end := time.Now().Add(10 * time.Second)
	state, err := v.receive(end)
	if err != nil || state.Type != "connected" {
		return errors.New("development share unavailable")
	}
	hello, err := v.receive(end)
	if err != nil || hello.Type != "hello" || !validToken(hello.Nonce) {
		return errWire
	}
	nonce, err := loopback.NewToken()
	if err != nil {
		return err
	}
	hn, _ := base64.RawURLEncoding.DecodeString(hello.Nonce)
	vn, _ := base64.RawURLEncoding.DecodeString(nonce)
	salt := append(hn, vn...)
	v.tx, err = trafficKey(secret, salt, "viewer")
	if err != nil {
		return err
	}
	v.rx, err = trafficKey(secret, salt, "host")
	if err != nil {
		return err
	}
	if err = v.send(packet{Type: "hello", Nonce: nonce}); err != nil {
		return err
	}
	if err = v.encrypt(map[string]string{"type": "dev"}); err != nil {
		return err
	}
	ready, err := v.decrypt(end)
	if err != nil || string(ready) != "dev1" {
		return errWire
	}
	mux, err := yamux.Client(&devStream{s: v}, devMuxConfig())
	if err != nil {
		return err
	}
	defer mux.Close()
	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		return err
	}
	defer ln.Close()
	name, err := loopback.NewToken()
	if err != nil {
		return err
	}
	key, _ := base64.RawURLEncoding.DecodeString(name)
	addr := fmt.Sprintf("%x.localhost:%d", key[:16], ln.Addr().(*net.TCPAddr).Port)
	if err = announce("http://" + addr + "/"); err != nil {
		return err
	}
	return serveDev(ctx, ln, mux, addr, "dev.invalid", mux.Open)
}

// net/http can begin a dial after its request has returned. Seal admission
// before waiting so late dials and handlers cannot race the final Wait.
type devWorkers struct {
	mu      sync.Mutex
	closing bool
	wg      sync.WaitGroup
}

func (g *devWorkers) start() bool {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.closing {
		return false
	}
	g.wg.Add(1)
	return true
}
func (g *devWorkers) wait() {
	g.mu.Lock()
	g.closing = true
	g.mu.Unlock()
	g.wg.Wait()
}

// yamux.Open has no context. The session owns abandoned opens until shutdown.
func (g *devWorkers) dial(ctx context.Context, open func() (net.Conn, error)) (net.Conn, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !g.start() {
		return nil, net.ErrClosed
	}
	type result struct {
		c   net.Conn
		err error
	}
	ready := make(chan result)
	go func() {
		defer g.wg.Done()
		c, err := open()
		select {
		case ready <- result{c, err}:
		case <-ctx.Done():
			if c != nil {
				c.Close()
			}
		}
	}()
	select {
	case r := <-ready:
		return r.c, r.err
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

func serveDev(ctx context.Context, ln net.Listener, mux *yamux.Session, origin, target string, open func() (net.Conn, error)) error {
	var workers devWorkers
	tr := &http.Transport{DisableKeepAlives: true, ResponseHeaderTimeout: 30 * time.Second, MaxResponseHeaderBytes: 65536}
	defer tr.CloseIdleConnections()
	if open == nil {
		tr.DialContext = func(ctx context.Context, _, _ string) (net.Conn, error) {
			return (&net.Dialer{Timeout: 4 * time.Second}).DialContext(ctx, "tcp4", target)
		}
	}
	life, cancel := context.WithCancel(ctx)
	defer cancel()
	type requestKey struct{}
	if open != nil {
		tr.DialContext = func(call context.Context, _, _ string) (net.Conn, error) {
			dial, stop := context.WithTimeout(call, 8*time.Second)
			defer stop()
			// Transport detaches its dial context from request cancellation.
			request := call.Value(requestKey{}).(context.Context)
			interrupt := context.AfterFunc(request, stop)
			defer interrupt()
			return workers.dial(dial, open)
		}
	}
	type connKey struct{}
	proxy := devHandler(origin, target, tr)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !workers.start() {
			return
		}
		defer workers.wg.Done()
		// Server.Close does not close hijacked WebSocket clients.
		conn := r.Context().Value(connKey{}).(net.Conn)
		interrupt := context.AfterFunc(life, func() { conn.Close() })
		defer interrupt()
		proxy.ServeHTTP(w, r.WithContext(context.WithValue(r.Context(), requestKey{}, r.Context())))
	})
	srv := &http.Server{Handler: handler, ConnContext: func(ctx context.Context, c net.Conn) context.Context { return context.WithValue(ctx, connKey{}, c) }, ReadHeaderTimeout: 8 * time.Second, IdleTimeout: 30 * time.Second, MaxHeaderBytes: 65536, BaseContext: func(net.Listener) context.Context { return life }}
	done := make(chan struct{})
	go func() {
		defer close(done)
		select {
		case <-life.Done():
		case <-mux.CloseChan():
		}
		cancel()
		srv.Close()
		mux.Close()
	}()
	err := srv.Serve(ln)
	cancel()
	<-done
	workers.wait()
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, http.ErrServerClosed) || errors.Is(err, yamux.ErrSessionShutdown) {
		return nil
	}
	return err
}

func devHandler(origin, target string, tr http.RoundTripper) http.Handler {
	upstream := &url.URL{Scheme: "http", Host: target}
	proxy := &httputil.ReverseProxy{Transport: tr, Rewrite: func(r *httputil.ProxyRequest) {
		r.SetURL(upstream)
		r.Out.Host = target
		for key := range r.Out.Header {
			switch strings.ToLower(key) {
			case "cookie", "authorization", "proxy-authorization", "referer", "forwarded", "x-real-ip", "x-http-method-override":
				r.Out.Header.Del(key)
			}
			if strings.HasPrefix(strings.ToLower(key), "x-forwarded-") {
				r.Out.Header.Del(key)
			}
		}
		if r.Out.Header.Get("Origin") != "" {
			r.Out.Header.Set("Origin", upstream.String())
		}
	}, ModifyResponse: func(r *http.Response) error {
		for _, h := range []string{"Set-Cookie", "Clear-Site-Data", "Alt-Svc", "Access-Control-Allow-Origin", "Access-Control-Allow-Credentials", "Service-Worker-Allowed"} {
			r.Header.Del(h)
		}
		r.Header.Set("Referrer-Policy", "no-referrer")
		r.Header.Set("X-Frame-Options", "DENY")
		if loc, err := url.Parse(r.Header.Get("Location")); err == nil && loc.Host == target && loc.Scheme == "http" {
			r.Header.Set("Location", loc.RequestURI())
		}
		return nil
	}, ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) {
		http.Error(w, "development service unavailable", 502)
	}}
	limit := make(chan struct{}, 32)
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == "CONNECT" || r.Method == "TRACE" || r.URL.IsAbs() || r.URL.Host != "" || !strings.HasPrefix(r.RequestURI, "/") || strings.HasPrefix(r.RequestURI, "//") || r.Header.Get("Service-Worker") != "" || len(r.Trailer) > 0 ||
			(r.Header.Get("Upgrade") != "" && !strings.EqualFold(r.Header.Get("Upgrade"), "websocket")) {
			http.Error(w, "unsupported request", 400)
			return
		}
		if origin != "" {
			site := r.Header.Get("Sec-Fetch-Site")
			if r.Host != origin || len(r.Header.Values("Origin")) > 1 || r.Header.Get("Origin") != "" && r.Header.Get("Origin") != "http://"+origin || site != "" && site != "same-origin" && site != "none" {
				http.Error(w, "forbidden", 403)
				return
			}
		}
		select {
		case limit <- struct{}{}:
			defer func() { <-limit }()
		default:
			http.Error(w, "busy", 503)
			return
		}
		proxy.ServeHTTP(w, r)
	})
}
