package relay

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json/v2"
	"errors"
	"sync"
	"time"

	"golang.org/x/net/websocket"
)

var errWire = errors.New("invalid relay handshake or message")

// The browser and the connector share a random invitation via the URL
// fragment. The relay sees only an opaque room ID, never that fragment.
func roomID(secret []byte) string {
	id := sha256.Sum256(append([]byte("alva-relay-v1:"), secret...))
	return base64.RawURLEncoding.EncodeToString(id[:])
}

// Each pair derives independent keys for both ordered streams using fresh
// contributions from both ends. Every authentication failure ends the stream.
type direction struct {
	aead cipher.AEAD
	seq  uint64
}

func trafficKey(secret, salt []byte, sender string) (*direction, error) {
	key, err := hkdf.Key(sha256.New, secret, salt, "alva-relay-v1/"+sender, 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &direction{aead: aead}, nil
}

func (d *direction) next() ([]byte, error) {
	if d.seq >= 1<<32 {
		return nil, errWire
	}
	iv := make([]byte, 12)
	binary.BigEndian.PutUint64(iv[4:], d.seq)
	d.seq++
	return iv, nil
}

// JSON encodes the byte slice as padded standard base64, matching Web Crypto.
type packet struct {
	Type  string `json:"type"`
	Nonce string `json:"nonce,omitempty"`
	Data  []byte `json:"data,omitempty"`
}

type publicStream struct {
	directHeartbeat bool
	vt              bool
	channels        bool
	ws              *websocket.Conn
	mu              sync.Mutex // serialize heartbeat acknowledgments and application writes
	tx, rx          *direction
}

func (s *publicStream) send(p any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.sendLocked(p)
}

func (s *publicStream) sendLocked(p any) error {
	b, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return sendText(s.ws, b)
}

// Heartbeats never extend the deadline for a pending handshake.
func (s *publicStream) receive(until time.Time) (packet, error) {
	for {
		deadline := until
		if deadline.IsZero() {
			deadline = time.Now().Add(50 * time.Second)
		}
		if err := s.ws.SetReadDeadline(deadline); err != nil {
			return packet{}, err
		}
		var f wireFrame
		if err := applicationFrame.Receive(s.ws, &f); err != nil {
			return packet{}, err
		}
		if f.binary {
			return packet{Type: "binary", Data: f.data}, nil
		}
		var p packet
		if json.Unmarshal(f.data, &p, json.RejectUnknownMembers(true)) != nil {
			return packet{}, errWire
		}
		// Only a paired direct host sends heartbeats itself. Its pong
		// belongs to the transport, never to the encrypted payload decoder.
		if s.directHeartbeat && p.Type == "pong" && p.Nonce == "" && len(p.Data) == 0 {
			continue
		}
		if p.Type != "ping" {
			return p, nil
		}
		if err := s.send(packet{Type: "pong"}); err != nil {
			return packet{}, err
		}
	}
}

// No terminal observation is started until the viewer proves possession of
// the invitation for this connection. Knowing the room ID is insufficient.
func (s *publicStream) handshake(secret []byte, dev bool) error {
	var hostNonce [32]byte
	if _, err := rand.Read(hostNonce[:]); err != nil {
		return err
	}
	if err := s.send(packet{Type: "hello", Nonce: base64.RawURLEncoding.EncodeToString(hostNonce[:])}); err != nil {
		return err
	}
	until := time.Now().Add(10 * time.Second)
	p, err := s.receive(until)
	if err != nil || p.Type != "hello" || !validToken(p.Nonce) || len(p.Data) != 0 {
		return errWire
	}
	viewerNonce, _ := base64.RawURLEncoding.DecodeString(p.Nonce)
	salt := append(hostNonce[:], viewerNonce...)
	s.tx, err = trafficKey(secret, salt, "host")
	if err != nil {
		return err
	}
	s.rx, err = trafficKey(secret, salt, "viewer")
	if err != nil {
		return err
	}
	b, err := s.decrypt(until)
	var open struct {
		VT       bool   `json:"vt"`
		Channels bool   `json:"channels"`
		Type     string `json:"type"`
	}
	want := "open"
	if dev {
		want = "dev"
	}
	if err != nil || json.Unmarshal(b, &open, json.RejectUnknownMembers(true)) != nil || open.Type != want {
		return errWire
	}
	s.channels = open.Channels
	s.vt = open.VT
	return nil
}

func (s *publicStream) decrypt(until time.Time) ([]byte, error) {
	p, err := s.receive(until)
	if err != nil {
		return nil, err
	}
	if (p.Type != "box" && p.Type != "binary") || p.Nonce != "" || len(p.Data) > (64<<10)+s.rx.aead.Overhead() {
		return nil, errWire
	}
	iv, err := s.rx.next()
	if err != nil {
		return nil, err
	}
	return s.rx.aead.Open(nil, iv, p.Data, nil)
}

func (s *publicStream) encrypt(msg any) error {
	// Allocate nonces in wire order, under the same lock as the frame deadline.
	s.mu.Lock()
	defer s.mu.Unlock()
	if data, ok := msg.([]byte); ok {
		if len(data) > 64<<10 {
			return errWire
		}
		iv, err := s.tx.next()
		if err != nil {
			return err
		}
		sealed := s.tx.aead.Seal(nil, iv, data, nil)
		return (wireFrame{sealed, true}).send(s.ws)
	}
	b, err := json.Marshal(msg)
	if err != nil || len(b) > 2<<20 {
		return errWire
	}
	iv, err := s.tx.next()
	if err != nil {
		return err
	}
	return s.sendLocked(packet{Type: "box", Data: s.tx.aead.Seal(nil, iv, b, nil)})
}
