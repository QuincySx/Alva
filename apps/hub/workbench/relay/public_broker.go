package relay

import (
	"bufio"
	"crypto/subtle"
	"encoding/json/v2"
	"net"
	"net/http"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

const (
	maxPublicRooms   = 32
	maxPublicSockets = 3 * maxPublicRooms // includes unauthenticated handshakes
)

// A public room exists only for the lifetime of one host connection. A new
// host for the same invitation gets new sockets and no previously sent data.
type publicRoom struct {
	id           string
	host, viewer *publicPeer
	expires      time.Time
}

type publicBroker struct {
	authority, registration string
	pingInterval            time.Duration

	mu       sync.Mutex
	rooms    map[string]*publicRoom
	sockets  map[*publicPeer]struct{} // nil once closed
	handlers sync.WaitGroup
}

func newPublicBroker(authority, registration string) *publicBroker {
	return &publicBroker{
		authority: authority, registration: registration,
		pingInterval: 15 * time.Second,
		rooms:        make(map[string]*publicRoom),
		sockets:      make(map[*publicPeer]struct{}),
	}
}

// Keep ownership of the underlying connection, including during upgrade.
// Closing it interrupts even a blocked websocket control-frame writer.
type publicPeer struct {
	http.ResponseWriter
	broker *publicBroker
	conn   net.Conn
	ws     *websocket.Conn
	write  sync.Mutex
}

func (p *publicPeer) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	c, rw, err := p.ResponseWriter.(http.Hijacker).Hijack()
	if err != nil {
		return nil, nil, err
	}
	_ = c.SetDeadline(time.Now().Add(5 * time.Second))
	b := p.broker
	b.mu.Lock()
	p.conn = c
	closing := b.sockets == nil
	b.mu.Unlock()
	if closing {
		_ = c.Close()
	}
	return c, rw, nil
}

func (b *publicBroker) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.TLS == nil || r.URL.RawPath != "" || r.ContentLength != 0 || len(r.TransferEncoding) != 0 ||
		len(r.Header.Values("Forwarded")) != 0 || len(r.Header.Values("X-Forwarded-Host")) != 0 ||
		len(r.Header.Values("X-Forwarded-Proto")) != 0 || len(r.Header.Values("X-Forwarded-Origin")) != 0 ||
		len(r.Header.Values("X-HTTP-Method-Override")) != 0 {
		w.WriteHeader(http.StatusForbidden)
		return
	}
	if !validUpgrade(w, r, b.authority, "https://"+b.authority) {
		return
	}
	p := &publicPeer{ResponseWriter: w, broker: b}
	b.mu.Lock()
	if b.sockets == nil || len(b.sockets) >= maxPublicSockets {
		b.mu.Unlock()
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	b.sockets[p] = struct{}{}
	b.handlers.Add(1)
	b.mu.Unlock()
	defer func() {
		b.mu.Lock()
		delete(b.sockets, p)
		b.mu.Unlock()
		b.handlers.Done()
	}()
	websocket.Handler(p.serve).ServeHTTP(p, r)
}

func (b *publicBroker) Close() error {
	b.mu.Lock()
	var sockets []net.Conn
	for p := range b.sockets {
		if p.conn != nil {
			sockets = append(sockets, p.conn)
		}
	}
	b.sockets = nil
	b.mu.Unlock()
	for _, conn := range sockets {
		_ = conn.Close()
	}
	b.handlers.Wait()
	return nil
}

func (p *publicPeer) send(msg []byte) error {
	p.write.Lock()
	defer p.write.Unlock()
	return sendText(p.ws, msg)
}

// Only the host may present a registration credential and choose a lifetime.
// The viewer presents the room identifier derived from its invitation.
func (p *publicPeer) join(host bool) (id string, ttl time.Duration) {
	var raw []byte
	if textFrame.Receive(p.ws, &raw) != nil {
		return "", 0
	}
	type join struct {
		Type  string `json:"type"`
		Token string `json:"token"`
	}
	strict := json.RejectUnknownMembers(true)
	if !host {
		var viewer join
		if json.Unmarshal(raw, &viewer, strict) != nil || viewer.Type != "join" || !validToken(viewer.Token) {
			return "", 0
		}
		return viewer.Token, 0
	}
	var register struct {
		join
		Room string `json:"room"`
		TTL  int    `json:"ttl"`
	}
	if json.Unmarshal(raw, &register, strict) != nil || register.Type != "join" || !validToken(register.Room) ||
		register.TTL < 1 || register.TTL > 3600 || !validToken(register.Token) ||
		subtle.ConstantTimeCompare([]byte(register.Token), []byte(p.broker.registration)) != 1 || register.Room == register.Token {
		return "", 0
	}
	return register.Room, time.Duration(register.TTL) * time.Second
}

// Admission never waits on a socket under the broker lock. The joining peer's
// write lock preserves waiting -> connected -> data ordering for both roles.
func (p *publicPeer) reserve(id string, ttl time.Duration) *publicRoom {
	b := p.broker
	b.mu.Lock()
	defer b.mu.Unlock()
	if b.sockets == nil {
		return nil
	}
	room := b.rooms[id]
	if ttl > 0 {
		if room != nil || len(b.rooms) >= maxPublicRooms {
			return nil
		}
		room = &publicRoom{id: id, host: p, expires: time.Now().Add(ttl)}
		b.rooms[id] = room
	} else {
		if room == nil || room.viewer != nil || !time.Now().Before(room.expires) {
			return nil
		}
		room.viewer = p
	}
	return room
}

func (b *publicBroker) remove(room *publicRoom) {
	b.mu.Lock()
	if b.rooms[room.id] != room {
		b.mu.Unlock()
		return
	}
	delete(b.rooms, room.id)
	b.mu.Unlock()
	_ = room.host.conn.Close()
	if room.viewer != nil {
		_ = room.viewer.conn.Close()
	}
}

func (p *publicPeer) serve(ws *websocket.Conn) {
	p.ws = ws
	ws.MaxPayloadBytes = 1024
	host := ws.Request().URL.Path == "/host"
	id, ttl := p.join(host)
	if id == "" {
		_ = p.send([]byte(`{"type":"denied"}`))
		return
	}
	if ws.SetReadDeadline(time.Time{}) != nil {
		return
	}
	ws.MaxPayloadBytes = 96 << 10
	if host {
		ws.MaxPayloadBytes = 3 << 20
	}
	p.write.Lock()
	room := p.reserve(id, ttl)
	if room == nil {
		p.write.Unlock()
		_ = p.send([]byte(`{"type":"busy"}`))
		return
	}
	// A stalled peer must not postpone expiry or idle cleanup. Monitor timers
	// separately from reads and writes, join all workers before dropping a slot.
	done := make(chan struct{})
	pong := make(chan struct{}, 1)
	var tasks sync.WaitGroup
	tasks.Go(func() { p.monitor(room, done, pong) })
	defer tasks.Wait()
	defer close(done)
	defer p.broker.remove(room)
	var err error
	if host {
		err = sendText(ws, []byte(`{"type":"waiting"}`))
	} else {
		connected := []byte(`{"type":"connected"}`)
		if err = room.host.send(connected); err == nil {
			if room.host.ws.Request().Header.Get(activityHeader) == "1" {
				connected = []byte(`{"type":"connected","activity":true}`)
			}
			err = sendText(ws, connected)
		}
	}
	p.write.Unlock()
	if err != nil {
		return
	}
	tasks.Go(func() { p.ping(room, done) })
	p.forward(room, pong)
}

func (p *publicPeer) forward(room *publicRoom, pong chan<- struct{}) {
	hello := false
	for {
		var f wireFrame
		if applicationFrame.Receive(p.ws, &f) != nil {
			return
		}
		kind := "box"
		if f.binary {
			if len(f.data) < 18 || len(f.data) > (64<<10)+16 {
				return
			}
		} else {
			kind = publicEnvelope(f.data)
		}
		switch kind {
		case "pong":
			select {
			case pong <- struct{}{}:
			default:
			}
			continue
		case "hello":
			if hello {
				return
			}
			hello = true
		case "box":
			if !hello {
				return
			}
		default:
			return
		}
		b := p.broker
		b.mu.Lock()
		peer := room.host
		if p == room.host {
			peer = room.viewer
		}
		live := b.rooms[room.id] == room && b.sockets != nil && time.Now().Before(room.expires)
		b.mu.Unlock()
		if !live || peer == nil {
			return
		}
		peer.write.Lock()
		err := f.send(peer.ws)
		peer.write.Unlock()
		if err != nil {
			return
		}
	}
}

// The relay only inspects the outer framing. It never opens the payload.
func publicEnvelope(raw []byte) string {
	var msg packet
	if json.Unmarshal(raw, &msg, json.RejectUnknownMembers(true)) != nil {
		return ""
	}
	switch msg.Type {
	case "pong":
		if msg.Nonce == "" && msg.Data == nil {
			return msg.Type
		}
	case "hello":
		if msg.Data == nil && validToken(msg.Nonce) {
			return msg.Type
		}
	case "box":
		if msg.Nonce == "" && len(msg.Data) >= 16 {
			return msg.Type
		}
	}
	return ""
}

func (p *publicPeer) monitor(room *publicRoom, done, pong <-chan struct{}) {
	expiry := time.NewTimer(time.Until(room.expires))
	defer expiry.Stop()
	idle := time.NewTimer(3 * p.broker.pingInterval)
	defer idle.Stop()
	for {
		select {
		case <-done:
			return
		case <-pong:
			idle.Reset(3 * p.broker.pingInterval)
			continue
		case <-idle.C:
		case <-expiry.C:
		}
		p.broker.remove(room)
		return
	}
}

func (p *publicPeer) ping(room *publicRoom, done <-chan struct{}) {
	tick := time.NewTicker(p.broker.pingInterval)
	defer tick.Stop()
	for {
		select {
		case <-done:
			return
		case <-tick.C:
			if p.send([]byte(`{"type":"ping"}`)) != nil {
				p.broker.remove(room)
				return
			}
		}
	}
}
