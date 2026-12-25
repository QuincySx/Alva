// Package relay pairs one local terminal host with one invited browser.
package relay

import (
	"bytes"
	"crypto/subtle"
	"encoding/json/v2"
	"net/http"
	"net/netip"
	"strings"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

// Broker owns upgraded connections, including clients that have not joined
// yet. HTTP server shutdown alone does not close hijacked connections.
type Broker struct {
	authority string

	mu                     sync.Mutex
	hostToken, viewerToken string
	sockets                map[*websocket.Conn]struct{} // nil after shutdown
	handlers               sync.WaitGroup

	// Serialize admission and the small status messages separately from
	// socket lifetime, so Close can always interrupt a pending read or write.
	viewerWrite  sync.Mutex
	pairMu       sync.Mutex
	host, viewer *websocket.Conn
}

func NewBroker(authority, hostToken, viewerToken string) *Broker {
	b := &Broker{authority: authority}
	addr, err := netip.ParseAddrPort(authority)
	if err == nil && addr.Addr().String() == "127.0.0.1" && addr.Port() != 0 && addr.String() == authority &&
		hostToken != "" && viewerToken != "" && hostToken != viewerToken {
		b.hostToken, b.viewerToken = hostToken, viewerToken
		b.sockets = make(map[*websocket.Conn]struct{})
	}
	return b
}

func (b *Broker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	b.upgrade(w, r, b.authority, "http://"+b.authority)
}

func validUpgrade(w http.ResponseWriter, r *http.Request, authority, origin string) bool {
	if r.URL.Path != "/host" && r.URL.Path != "/viewer" {
		http.NotFound(w, r)
		return false
	}
	origins, sites := r.Header.Values("Origin"), r.Header.Values("Sec-Fetch-Site")
	if r.Host != authority || r.URL.IsAbs() || r.URL.User != nil || r.URL.RawQuery != "" || r.URL.ForceQuery ||
		len(origins) != 1 || origins[0] != origin ||
		len(sites) > 1 || len(sites) == 1 && sites[0] != "same-origin" && sites[0] != "none" {
		w.WriteHeader(http.StatusForbidden)
		return false
	}
	if _, ok := w.(http.Hijacker); !ok || r.Method != http.MethodGet || !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") ||
		len(r.Header.Values("Sec-WebSocket-Protocol")) != 0 {
		w.WriteHeader(http.StatusBadRequest)
		return false
	}
	return true
}

func (b *Broker) upgrade(w http.ResponseWriter, r *http.Request, authority, origin string) {
	if !validUpgrade(w, r, authority, origin) {
		return
	}
	b.mu.Lock()
	if b.sockets == nil || len(b.sockets) >= 16 {
		b.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	b.handlers.Add(1)
	b.mu.Unlock()
	defer b.handlers.Done()
	websocket.Handler(b.serve).ServeHTTP(w, r)
}

// The stock Message codec treats binary frames as text when receiving into
// a string. Accept only one complete JSON document per text frame.
var textFrame = websocket.Codec{
	Unmarshal: func(data []byte, kind byte, out any) error {
		if kind != websocket.TextFrame {
			return websocket.ErrNotSupported
		}
		*out.(*[]byte) = data
		return nil
	},
}

func sendText(ws *websocket.Conn, data []byte) error {
	if err := ws.SetWriteDeadline(time.Now().Add(4 * time.Second)); err != nil {
		return err
	}
	_, err := ws.Write(data) // server connections default to text frames
	if err != nil {
		return err
	}
	return ws.SetWriteDeadline(time.Time{})
}

func (b *Broker) serve(ws *websocket.Conn) {
	host := ws.Request().URL.Path == "/host"
	b.mu.Lock()
	if b.sockets == nil {
		b.mu.Unlock()
		return
	}
	b.sockets[ws] = struct{}{}
	token := b.viewerToken
	if host {
		token = b.hostToken
	}
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.sockets, ws)
		b.mu.Unlock()
	}()

	ws.MaxPayloadBytes = 1024
	if err := ws.SetReadDeadline(time.Now().Add(5 * time.Second)); err != nil {
		return
	}
	var data []byte
	var join struct {
		VT       bool   `json:"vt"`
		Channels bool   `json:"channels"`
		Type     string `json:"type"`
		Token    string `json:"token"`
	}
	if textFrame.Receive(ws, &data) != nil || json.Unmarshal(data, &join, json.RejectUnknownMembers(true)) != nil ||
		join.Type != "join" || subtle.ConstantTimeCompare([]byte(join.Token), []byte(token)) != 1 {
		_ = sendText(ws, []byte(`{"type":"denied"}`))
		return
	}
	if err := ws.SetReadDeadline(time.Time{}); err != nil {
		return
	}
	ws.MaxPayloadBytes = 64 << 10
	if host {
		ws.MaxPayloadBytes = 2 << 20
	}
	defer b.leave(ws)
	if !b.admit(ws, host, join.Channels, join.VT) {
		return
	}

	// Local viewers have no public broker to generate application pings.
	if !host {
		done := make(chan struct{})
		var heart sync.WaitGroup
		defer heart.Wait()
		defer close(done)
		heart.Go(func() {
			tick := time.NewTicker(15 * time.Second)
			defer tick.Stop()
			if !localHeartbeat(done, tick.C, func() error { return b.sendViewer(ws, wireFrame{data: []byte(`{"type":"ping"}`)}) }) {
				interrupt(ws)
			}
		})
	}
	// No delivery queue, history or redial. A slow peer applies backpressure
	// only to this direction and a failed transfer ends this pair.
	for {
		// Release half-open browser slots even if TCP still accepts writes.
		if !host && join.Channels && ws.SetReadDeadline(time.Now().Add(75*time.Second)) != nil {
			return
		}
		var f wireFrame
		if applicationFrame.Receive(ws, &f) != nil || (f.binary && (len(f.data) < 2 || len(f.data) > 64<<10 || f.data[0] != 1)) || (!f.binary && !applicationMessage(f.data)) {
			return
		}
		if !host && !f.binary && bytes.Equal(f.data, []byte(`{"type":"pong"}`)) {
			continue
		}
		peer := b.peer(ws)
		if peer == nil || host && b.sendViewer(peer, f) != nil || !host && f.send(peer) != nil {
			return
		}
	}
}

func (b *Broker) sendViewer(ws *websocket.Conn, f wireFrame) error {
	b.viewerWrite.Lock()
	defer b.viewerWrite.Unlock()
	return f.send(ws)
}

func localHeartbeat(done <-chan struct{}, ticks <-chan time.Time, ping func() error) bool {
	for {
		select {
		case <-done:
			return true
		case <-ticks:
			if ping() != nil {
				return false
			}
		}
	}
}

func applicationMessage(data []byte) bool {
	data = bytes.Trim(data, " \t\r\n")
	var header struct {
		Type string `json:"type,case:ignore"`
	}
	// json/v2 also rejects duplicate object names and invalid Unicode.
	if len(data) == 0 || data[0] != '{' || json.Unmarshal(data, &header) != nil {
		return false
	}
	switch strings.ToLower(header.Type) {
	case "join", "waiting", "connected", "denied", "busy":
		return false
	}
	return true
}

func (b *Broker) admit(ws *websocket.Conn, host, channels, vt bool) bool {
	b.pairMu.Lock()
	defer b.pairMu.Unlock()
	if host && b.host != nil || !host && (b.host == nil || b.viewer != nil) {
		_ = sendText(ws, []byte(`{"type":"busy"}`))
		return false
	}
	if host {
		b.host = ws
		return sendText(ws, []byte(`{"type":"waiting"}`)) == nil
	}
	b.viewer = ws
	connected := []byte(`{"type":"connected"}`)
	if vt && channels {
		connected = []byte(`{"type":"connected","channels":true,"vt":true}`)
	} else if channels {
		connected = []byte(`{"type":"connected","channels":true}`)
	}
	if sendText(b.host, connected) != nil {
		return false
	}
	if channels && b.host.Request().Header.Get(activityHeader) == "1" {
		connected = []byte(`{"type":"connected","channels":true,"activity":true}`)
	}
	return sendText(ws, connected) == nil
}

func (b *Broker) peer(ws *websocket.Conn) *websocket.Conn {
	b.pairMu.Lock()
	defer b.pairMu.Unlock()
	switch ws {
	case b.host:
		return b.viewer
	case b.viewer:
		return b.host
	}
	return nil
}

func (b *Broker) leave(ws *websocket.Conn) {
	b.pairMu.Lock()
	var peer *websocket.Conn
	switch ws {
	case b.host:
		peer = b.viewer
	case b.viewer:
		peer = b.host
	default:
		b.pairMu.Unlock()
		return
	}
	b.host, b.viewer = nil, nil
	b.pairMu.Unlock()
	if peer != nil {
		interrupt(peer)
	}
}

// Close may itself write a WebSocket close frame. Expire both directions
// first, including any in-progress write to a peer that stopped reading.
func interrupt(ws *websocket.Conn) {
	_ = ws.SetDeadline(time.Now())
	_ = ws.Close()
}

func (b *Broker) Close() error {
	b.mu.Lock()
	sockets := b.sockets
	b.sockets = nil
	b.hostToken, b.viewerToken = "", ""
	b.mu.Unlock()
	for ws := range sockets {
		interrupt(ws)
	}
	b.handlers.Wait()
	return nil
}
