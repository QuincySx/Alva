package relay

import (
	"context"
	"crypto/tls"
	"errors"
	"net"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"golang.org/x/net/websocket"
)

// Only authenticated replacements can interrupt a session. Wait for the old
// observer, input owner and command journal to drain before reusing the host.
type routeOwner struct {
	mu     sync.Mutex
	active *websocket.Conn
	done   chan struct{}
}

func (h host) paired(ctx context.Context, s *publicStream, path link.Path) {
	if o := h.routes; o != nil {
		o.mu.Lock()
		if o.active != nil {
			interrupt(o.active)
			<-o.done
		}
		o.active = s.ws
		o.done = make(chan struct{})
		defer close(o.done)
		o.mu.Unlock()
	}
	if ctx.Err() != nil {
		return
	}
	h.path = path
	h.channels = s.channels
	h.vt = h.vt && s.vt
	h.session(ctx, s.ws, func() ([]byte, error) { return s.decrypt(time.Time{}) }, s.encrypt)
}

func directAuthority(path string) string {
	addr, ok := strings.CutPrefix(path, "/direct/")
	a, err := netip.ParseAddrPort(addr)
	ip := a.Addr()
	if !ok || err != nil || a.Port() == 0 || a.String() != addr || ip.Zone() != "" || ip.Is4In6() || !(ip.IsLoopback() || ip.IsPrivate() || netip.MustParsePrefix("100.64.0.0/10").Contains(ip)) {
		return ""
	}
	return addr
}

// This listener has no HTML, terminal discovery, registration or generic
// forwarding routes. The browser stays on the original HTTPS viewer origin.
func (c *connector) direct(ctx context.Context, h host, secret []byte) (string, func(), error) {
	return c.directAddr(ctx, h, secret, c.listen, link.LAN)
}

func (c *connector) directAddr(ctx context.Context, h host, secret []byte, listenAddr string, routePath link.Path) (string, func(), error) {
	ln, err := net.Listen("tcp", listenAddr)
	if err != nil {
		return "", nil, err
	}
	addr := ln.Addr().String()
	if directAuthority("/direct/"+addr) == "" {
		ln.Close()
		return "", nil, errors.New("invalid direct address")
	}
	origin := c.dial.Origin.String()
	authority := strings.TrimSuffix(addr, ":443")
	var mu sync.Mutex
	var closed bool
	var wg sync.WaitGroup
	slots := make(chan struct{}, 8)
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/viewer" || r.URL.RawPath != "" || r.Host != authority || r.Header.Get("Origin") != origin || r.TLS == nil {
			http.NotFound(w, r)
			return
		}
		// Browser Fetch Metadata is cross-site for a public page dialing a private IP.
		r.Header.Del("Sec-Fetch-Site")
		if !validUpgrade(w, r, authority, origin) {
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			w.WriteHeader(503)
			return
		}
		mu.Lock()
		if closed {
			mu.Unlock()
			return
		}
		wg.Add(1)
		mu.Unlock()
		defer wg.Done()
		websocket.Handler(func(ws *websocket.Conn) {
			defer interrupt(ws)
			stop := context.AfterFunc(ctx, func() { interrupt(ws) })
			defer stop()
			ws.MaxPayloadBytes = 1024
			_ = ws.SetReadDeadline(time.Now().Add(5 * time.Second))
			p := publicPeer{ws: ws}
			id, _ := p.join(false)
			if id != roomID(secret) {
				return
			}
			ws.MaxPayloadBytes = 96 << 10
			s := &publicStream{ws: ws}
			if s.send(map[string]any{"type": "connected", "activity": len(h.tabs) > 0}) != nil || s.handshake(secret, false) != nil {
				return
			}
			s.directHeartbeat = true
			done := make(chan struct{})
			var heart sync.WaitGroup
			defer heart.Wait()
			defer close(done)
			heart.Go(func() {
				tick := time.NewTicker(15 * time.Second)
				defer tick.Stop()
				for {
					select {
					case <-done:
						return
					case <-tick.C:
						if s.send(packet{Type: "ping"}) != nil {
							interrupt(ws)
							return
						}
					}
				}
			})
			h.paired(ctx, s, routePath)
		}).ServeHTTP(w, r)
	})
	life, cancel := context.WithCancel(ctx)
	stopped := runServer(life, cancel, tls.NewListener(ln, c.directTLS), handler)
	return "/direct/" + addr, func() {
		cancel()
		<-stopped
		mu.Lock()
		closed = true
		mu.Unlock()
		wg.Wait()
	}, nil
}
