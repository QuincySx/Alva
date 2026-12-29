package relay

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"
	"time"
)

// DeviceScope separates mobile viewer pairings from peer-computer runtime links.
type DeviceScope string

const (
	DeviceScopeMobile  DeviceScope = "mobile"
	DeviceScopeRuntime DeviceScope = "runtime"
)

// PairedDevice represents one registered remote device with single-device
// revocation and explicit desktop-control authorization boundaries.
type PairedDevice struct {
	ID                  string      `json:"id"`
	Name                string      `json:"name"`
	Scope               DeviceScope `json:"scope"`
	TokenHash           string      `json:"tokenHash"`
	AllowDesktopControl bool        `json:"allowDesktopControl"`
	PairedAt            time.Time   `json:"pairedAt"`
	LastSeenAt          time.Time   `json:"lastSeenAt"`
	Revoked             bool        `json:"revoked,omitempty"`
}

// PairingOffer is a rotatable one-time invitation code.
type PairingOffer struct {
	Code      string    `json:"code"`
	CreatedAt time.Time `json:"createdAt"`
}

// DeviceRegistry manages paired mobile/runtime devices, single-device
// revocation, offer rotation, and E2EE v2 transcript binding.
type DeviceRegistry struct {
	mu      sync.RWMutex
	devices map[string]PairedDevice
	offer   PairingOffer
}

func NewDeviceRegistry() *DeviceRegistry {
	r := &DeviceRegistry{devices: make(map[string]PairedDevice)}
	_, _ = r.RotateOffer()
	return r
}

// RotateOffer invalidates any unused pairing offer and generates a fresh random code.
func (r *DeviceRegistry) RotateOffer() (PairingOffer, error) {
	var buf [32]byte
	if _, err := io.ReadFull(rand.Reader, buf[:]); err != nil {
		return PairingOffer{}, err
	}
	offer := PairingOffer{
		Code:      base64.RawURLEncoding.EncodeToString(buf[:]),
		CreatedAt: time.Now().UTC(),
	}
	r.mu.Lock()
	r.offer = offer
	r.mu.Unlock()
	return offer, nil
}

// CurrentOffer returns the active pairing offer.
func (r *DeviceRegistry) CurrentOffer() PairingOffer {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.offer
}

// Pair validates offerCode, registers a new device, rotates the offer, and
// returns the paired device metadata plus its one-time device token.
func (r *DeviceRegistry) Pair(offerCode, name string, scope DeviceScope) (PairedDevice, string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if strings.TrimSpace(offerCode) == "" || offerCode != r.offer.Code {
		return PairedDevice{}, "", errors.New("invalid or expired pairing offer")
	}
	var idBuf [8]byte
	var tokBuf [32]byte
	if _, err := io.ReadFull(rand.Reader, idBuf[:]); err != nil {
		return PairedDevice{}, "", err
	}
	if _, err := io.ReadFull(rand.Reader, tokBuf[:]); err != nil {
		return PairedDevice{}, "", err
	}
	token := base64.RawURLEncoding.EncodeToString(tokBuf[:])
	sum := sha256.Sum256([]byte(token))
	now := time.Now().UTC()
	if strings.TrimSpace(name) == "" {
		name = string(scope) + "-device"
	}
	if scope == "" {
		scope = DeviceScopeMobile
	}
	dev := PairedDevice{
		ID:                  "dev-" + hex.EncodeToString(idBuf[:]),
		Name:                strings.TrimSpace(name),
		Scope:               scope,
		TokenHash:           hex.EncodeToString(sum[:]),
		AllowDesktopControl: false, // always view-only / disabled until host explicitly enables
		PairedAt:            now,
		LastSeenAt:          now,
	}
	r.devices[dev.ID] = dev

	// Immediately rotate offer so a scanned QR cannot be reused.
	var nextBuf [32]byte
	if _, err := io.ReadFull(rand.Reader, nextBuf[:]); err == nil {
		r.offer = PairingOffer{
			Code:      base64.RawURLEncoding.EncodeToString(nextBuf[:]),
			CreatedAt: now,
		}
	}
	return dev, token, nil
}

// Authorize verifies a device's bearer token and updates LastSeenAt.
func (r *DeviceRegistry) Authorize(deviceID, token string) (PairedDevice, error) {
	sum := sha256.Sum256([]byte(token))
	gotHash := hex.EncodeToString(sum[:])

	r.mu.Lock()
	defer r.mu.Unlock()
	dev, ok := r.devices[strings.TrimSpace(deviceID)]
	if !ok {
		return PairedDevice{}, errors.New("unknown device")
	}
	if dev.Revoked {
		return PairedDevice{}, errors.New("device access revoked")
	}
	if dev.TokenHash != gotHash {
		return PairedDevice{}, errors.New("invalid device token")
	}
	dev.LastSeenAt = time.Now().UTC()
	r.devices[dev.ID] = dev
	return dev, nil
}

// Revoke immediately blocks a single device without affecting other paired devices.
func (r *DeviceRegistry) Revoke(deviceID string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	dev, ok := r.devices[strings.TrimSpace(deviceID)]
	if !ok {
		return fmt.Errorf("device %q not found", deviceID)
	}
	dev.Revoked = true
	dev.AllowDesktopControl = false
	r.devices[dev.ID] = dev
	return nil
}

// List returns active (non-revoked) devices sorted by PairedAt.
func (r *DeviceRegistry) List(includeRevoked bool) []PairedDevice {
	r.mu.RLock()
	defer r.mu.RUnlock()
	out := make([]PairedDevice, 0, len(r.devices))
	for _, d := range r.devices {
		if !includeRevoked && d.Revoked {
			continue
		}
		out = append(out, d)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].PairedAt.Before(out[j].PairedAt) })
	return out
}

// DeriveE2EETranscriptDigest binds both endpoint public keys, client nonce,
// and exact transport ("direct" vs "relay") into a canonical v2 handshake
// transcript hash preventing MITM downgrade or cross-transport replay.
func DeriveE2EETranscriptDigest(hostPub, clientPub, clientNonce []byte, transport, relayHostID string) string {
	h := sha256.New()
	writeField := func(tag string, b []byte) {
		_, _ = fmt.Fprintf(h, "%s:%d:", tag, len(b))
		_, _ = h.Write(b)
		_, _ = h.Write([]byte{'\n'})
	}
	writeField("proto", []byte("alva-relay-e2ee/v2"))
	writeField("host", hostPub)
	writeField("client", clientPub)
	writeField("nonce", clientNonce)
	writeField("transport", []byte(strings.TrimSpace(transport)))
	writeField("relay", []byte(strings.TrimSpace(relayHostID)))
	return hex.EncodeToString(h.Sum(nil))
}
