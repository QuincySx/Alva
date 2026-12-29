package remotedesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"sync"
	"time"
)

// AccessMode controls whether a remote desktop viewer can only view frames
// (default: zero input, zero clipboard sync, zero display mutation) or also
// inject mouse/keyboard events after explicit host approval.
type AccessMode string

const (
	AccessViewOnly AccessMode = "view_only"
	AccessControl  AccessMode = "control"
)

// CaptureTarget identifies which screen surface the remote desktop captures.
type CaptureTarget string

const (
	TargetMainDisplay    CaptureTarget = "main_display"
	TargetWindow         CaptureTarget = "window"
	TargetVirtualDisplay CaptureTarget = "virtual_display"
)

// TransportTier tracks V1 (adaptive JPEG frames over Relay/LAN WS) vs V2
// (WebRTC H.264 video + DataChannel input) with automatic fallback to V1.
type TransportTier string

const (
	TransportAdaptiveFrames TransportTier = "v1_adaptive_frames"
	TransportWebRTCH264     TransportTier = "v2_webrtc_h264"
)

var (
	ErrViewOnlyMode    = errors.New("remote desktop is in view-only mode; control input refused")
	ErrNotRunning      = errors.New("remote desktop session is not active")
	ErrScreenLocked    = errors.New("host macOS screen is locked (LoginWindow); GUI capture unavailable")
	ErrInvalidCoords   = errors.New("normalized coordinates must be within [0, 1]")
	ErrWebRTCFallback  = errors.New("webrtc unavailable; downgraded to adaptive frame transport")
)

// Frame represents one encoded screen frame ready to stream over Relay/LAN.
type Frame struct {
	Seq        uint64        `json:"seq"`
	Target     CaptureTarget `json:"target"`
	MIMEType   string        `json:"mimeType"`
	Width      int           `json:"width"`
	Height     int           `json:"height"`
	Quality    int           `json:"quality"`
	Digest     string        `json:"digest"`
	Bytes      []byte        `json:"bytes"`
	CapturedAt time.Time     `json:"capturedAt"`
}

// InputEvent is a normalized touch/pointer/keyboard event from a mobile or remote client.
type InputEvent struct {
	Kind   string  `json:"kind"` // click | double_click | right_click | move | scroll | key | text
	NormX  float64 `json:"normX,omitempty"`
	NormY  float64 `json:"normY,omitempty"`
	DeltaX float64 `json:"deltaX,omitempty"`
	DeltaY float64 `json:"deltaY,omitempty"`
	Key    string  `json:"key,omitempty"`
	Text   string  `json:"text,omitempty"`
}

// CaptureFunc abstracts OS frame capture so tests run deterministically without a GUI.
type CaptureFunc func(ctx context.Context, target CaptureTarget, displayID uint32, quality int) ([]byte, int, int, error)

// InputFunc abstracts OS input injection.
type InputFunc func(ctx context.Context, ev InputEvent) error

// LockProbeFunc reports whether the host OS screen is currently hard-locked (LoginWindow).
type LockProbeFunc func() bool

// SessionStatus is projected to Desktop top bar, macOS Notch HUD, and Mobile viewer.
type SessionStatus struct {
	Active         bool          `json:"active"`
	Mode           AccessMode    `json:"mode"`
	Target         CaptureTarget `json:"target"`
	Transport      TransportTier `json:"transport"`
	DisplayID      uint32        `json:"displayId,omitempty"`
	FramesSent     uint64        `json:"framesSent"`
	FramesSkipped  uint64        `json:"framesSkipped"`
	ScreenLocked   bool          `json:"screenLocked"`
	Quality        int           `json:"quality"`
	LastError      string        `json:"lastError,omitempty"`
}

// Session manages one explicit, revocable remote desktop stream with diff-gated
// adaptive frame transmission, strict view-only default, and V2->V1 fallback.
type Session struct {
	mu            sync.Mutex
	active        bool
	mode          AccessMode
	target        CaptureTarget
	transport     TransportTier
	displayID     uint32
	quality       int
	seq           uint64
	framesSent    uint64
	framesSkipped uint64
	lastDigest    string
	lastError     string

	captureFn   CaptureFunc
	inputFn     InputFunc
	lockProbeFn LockProbeFunc
}

func NewSession() *Session {
	return &Session{
		mode:        AccessViewOnly,
		target:      TargetMainDisplay,
		transport:   TransportAdaptiveFrames,
		quality:     72,
		captureFn:   platformCaptureFrame,
		inputFn:     platformInjectInput,
		lockProbeFn: platformIsScreenLocked,
	}
}

// Start activates remote desktop streaming. Always starts in AccessViewOnly
// unless the host explicitly upgrades via SetAccessMode(AccessControl).
func (s *Session) Start(target CaptureTarget, displayID uint32) SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if target == "" {
		target = TargetMainDisplay
	}
	s.active = true
	s.mode = AccessViewOnly
	s.target = target
	s.displayID = displayID
	s.transport = TransportAdaptiveFrames
	s.lastDigest = ""
	s.lastError = ""
	return s.statusLocked()
}

// NegotiateTransport attempts to upgrade to V2 WebRTC H.264 via negotiateFn;
// on failure it stays connected on V1 adaptive frames without dropping the session.
func (s *Session) NegotiateTransport(negotiateFn func() error) (TransportTier, error) {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return "", ErrNotRunning
	}
	s.mu.Unlock()

	if negotiateFn == nil {
		return TransportAdaptiveFrames, ErrWebRTCFallback
	}
	if err := negotiateFn(); err != nil {
		s.mu.Lock()
		s.transport = TransportAdaptiveFrames
		s.lastError = err.Error()
		s.mu.Unlock()
		return TransportAdaptiveFrames, fmt.Errorf("%w: %v", ErrWebRTCFallback, err)
	}
	s.mu.Lock()
	s.transport = TransportWebRTCH264
	s.lastError = ""
	s.mu.Unlock()
	return TransportWebRTCH264, nil
}

// SetAccessMode explicitly switches between View-Only and Control on the host.
func (s *Session) SetAccessMode(mode AccessMode) SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	if mode != AccessControl {
		mode = AccessViewOnly
	}
	s.mode = mode
	return s.statusLocked()
}

// SetQuality clamps adaptive JPEG quality to [25, 95] for slow/fast links.
func (s *Session) SetQuality(q int) {
	if q < 25 {
		q = 25
	}
	if q > 95 {
		q = 95
	}
	s.mu.Lock()
	s.quality = q
	s.mu.Unlock()
}

// Stop immediately terminates streaming and resets access back to View-Only.
func (s *Session) Stop() SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.active = false
	s.mode = AccessViewOnly
	s.transport = TransportAdaptiveFrames
	s.lastDigest = ""
	return s.statusLocked()
}

// CaptureNext captures a frame and suppresses transmission (changed=false) when
// the screen is identical to the previous frame, saving mobile bandwidth.
func (s *Session) CaptureNext(ctx context.Context) (frame Frame, changed bool, err error) {
	s.mu.Lock()
	if !s.active {
		s.mu.Unlock()
		return Frame{}, false, ErrNotRunning
	}
	target, displayID, quality := s.target, s.displayID, s.quality
	capFn, lockFn := s.captureFn, s.lockProbeFn
	s.mu.Unlock()

	if lockFn != nil && lockFn() {
		s.mu.Lock()
		s.lastError = ErrScreenLocked.Error()
		s.mu.Unlock()
		return Frame{}, false, ErrScreenLocked
	}
	raw, w, h, err := capFn(ctx, target, displayID, quality)
	if err != nil {
		s.mu.Lock()
		s.lastError = err.Error()
		s.mu.Unlock()
		return Frame{}, false, err
	}
	sum := sha256.Sum256(raw)
	digest := hex.EncodeToString(sum[:12])

	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.active {
		return Frame{}, false, ErrNotRunning
	}
	if digest == s.lastDigest {
		s.framesSkipped++
		return Frame{}, false, nil
	}
	s.lastDigest = digest
	s.seq++
	s.framesSent++
	s.lastError = ""
	return Frame{
		Seq:        s.seq,
		Target:     target,
		MIMEType:   "image/jpeg",
		Width:      w,
		Height:     h,
		Quality:    quality,
		Digest:     digest,
		Bytes:      raw,
		CapturedAt: time.Now().UTC(),
	}, true, nil
}

// HandleInput validates normalized coordinates and enforces AccessControl before
// injecting pointer/keyboard events on the host.
func (s *Session) HandleInput(ctx context.Context, ev InputEvent) error {
	s.mu.Lock()
	active, mode, inFn, lockFn := s.active, s.mode, s.inputFn, s.lockProbeFn
	s.mu.Unlock()

	if !active {
		return ErrNotRunning
	}
	if mode != AccessControl {
		return ErrViewOnlyMode
	}
	if lockFn != nil && lockFn() {
		return ErrScreenLocked
	}
	switch ev.Kind {
	case "click", "double_click", "right_click", "move", "scroll":
		if ev.NormX < 0 || ev.NormX > 1 || ev.NormY < 0 || ev.NormY > 1 {
			return ErrInvalidCoords
		}
	case "key", "text":
	default:
		return fmt.Errorf("unsupported input kind %q", ev.Kind)
	}
	return inFn(ctx, ev)
}

// Status returns a snapshot for UI/Notch/Mobile status projection.
func (s *Session) Status() SessionStatus {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.statusLocked()
}

func (s *Session) statusLocked() SessionStatus {
	locked := false
	if s.lockProbeFn != nil {
		locked = s.lockProbeFn()
	}
	return SessionStatus{
		Active:        s.active,
		Mode:          s.mode,
		Target:        s.target,
		Transport:     s.transport,
		DisplayID:     s.displayID,
		FramesSent:    s.framesSent,
		FramesSkipped: s.framesSkipped,
		ScreenLocked:  locked,
		Quality:       s.quality,
		LastError:     s.lastError,
	}
}
