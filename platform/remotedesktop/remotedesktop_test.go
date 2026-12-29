package remotedesktop

import (
	"context"
	"errors"
	"testing"
)

func TestRemoteDesktopViewOnlyDiffGateLockGuardAndFallback(t *testing.T) {
	sess := NewSession()
	locked := false
	frameData := []byte("frame-A")
	var injected []InputEvent

	sess.lockProbeFn = func() bool { return locked }
	sess.captureFn = func(_ context.Context, _ CaptureTarget, _ uint32, _ int) ([]byte, int, int, error) {
		return frameData, 1440, 900, nil
	}
	sess.inputFn = func(_ context.Context, ev InputEvent) error {
		injected = append(injected, ev)
		return nil
	}

	st := sess.Start(TargetMainDisplay, 0)
	if !st.Active || st.Mode != AccessViewOnly || st.Transport != TransportAdaptiveFrames {
		t.Fatalf("unexpected start status: %+v", st)
	}

	// First capture sends frame; identical second capture is skipped by diff gate.
	f1, changed1, err := sess.CaptureNext(context.Background())
	if err != nil || !changed1 || f1.Seq != 1 || f1.Width != 1440 {
		t.Fatalf("first capture failed: f=%+v changed=%v err=%v", f1, changed1, err)
	}
	_, changed2, err := sess.CaptureNext(context.Background())
	if err != nil || changed2 {
		t.Fatalf("expected identical frame skipped: changed=%v err=%v", changed2, err)
	}
	if sess.Status().FramesSkipped != 1 {
		t.Fatalf("expected FramesSkipped=1, got %+v", sess.Status())
	}

	// Input is strictly refused in View-Only mode.
	if err := sess.HandleInput(context.Background(), InputEvent{Kind: "click", NormX: 0.5, NormY: 0.5}); !errors.Is(err, ErrViewOnlyMode) {
		t.Fatalf("expected ErrViewOnlyMode, got %v", err)
	}

	// Explicit host upgrade enables control input, validating coordinates.
	sess.SetAccessMode(AccessControl)
	if err := sess.HandleInput(context.Background(), InputEvent{Kind: "click", NormX: 1.5, NormY: 0.5}); !errors.Is(err, ErrInvalidCoords) {
		t.Fatalf("expected ErrInvalidCoords, got %v", err)
	}
	if err := sess.HandleInput(context.Background(), InputEvent{Kind: "click", NormX: 0.25, NormY: 0.75}); err != nil || len(injected) != 1 {
		t.Fatalf("expected click injected, err=%v injected=%v", err, injected)
	}

	// Hard macOS screen lock stops capture and input honestly.
	locked = true
	if _, _, err := sess.CaptureNext(context.Background()); !errors.Is(err, ErrScreenLocked) {
		t.Fatalf("expected ErrScreenLocked on capture, got %v", err)
	}
	if err := sess.HandleInput(context.Background(), InputEvent{Kind: "key", Key: "Return"}); !errors.Is(err, ErrScreenLocked) {
		t.Fatalf("expected ErrScreenLocked on input, got %v", err)
	}
	locked = false

	// V2 WebRTC negotiation upgrades cleanly, and failure falls back to V1 without dropping session.
	tier, err := sess.NegotiateTransport(func() error { return errors.New("ice timeout") })
	if !errors.Is(err, ErrWebRTCFallback) || tier != TransportAdaptiveFrames || !sess.Status().Active {
		t.Fatalf("expected graceful fallback to V1: tier=%v err=%v status=%+v", tier, err, sess.Status())
	}
	tier, err = sess.NegotiateTransport(func() error { return nil })
	if err != nil || tier != TransportWebRTCH264 {
		t.Fatalf("expected upgrade to V2 WebRTC: tier=%v err=%v", tier, err)
	}

	// Stopping resets back to View-Only.
	stopped := sess.Stop()
	if stopped.Active || stopped.Mode != AccessViewOnly {
		t.Fatalf("expected stopped & view-only reset: %+v", stopped)
	}
}
