package remotedesktop

import (
	"testing"

	"github.com/QuincySx/Alva/platform/system/caffeinate"
)

func TestUnattendedPrivacyVeilVirtualDisplayAndLockEscalation(t *testing.T) {
	caff := caffeinate.NewController()
	u := NewUnattendedController(caff)
	defer u.Close()

	lockedCalls := 0
	veilShown := 0
	veilHidden := 0
	virtualStopped := 0

	u.probeFn = func() HostPowerState { return EvaluateHostPowerAdvice(true, false, false, false) }
	u.lockScreenFn = func() error { lockedCalls++; return nil }
	u.onVeilShowFn = func() error { veilShown++; return nil }
	u.onVeilHideFn = func() { veilHidden++ }
	u.spawnVirtualFn = func(spec VirtualDisplaySpec) (uint32, func(), error) {
		return 77, func() { virtualStopped++ }, nil
	}

	err := u.ApplyPolicy(UnattendedPolicy{
		KeepAwakeOnAC:      true,
		PrivacyVeilEnabled: true,
		VirtualDisplay:     VirtualDisplaySpec{Enabled: true, Width: 1440, Height: 900, HiDPI: true},
	})
	if err != nil {
		t.Fatalf("ApplyPolicy: %v", err)
	}

	// Start virtual display.
	id, err := u.EnableVirtualDisplay()
	if err != nil || id != 77 {
		t.Fatalf("EnableVirtualDisplay: id=%d err=%v", id, err)
	}

	// Enter privacy veil holds display-awake assertion.
	st, err := u.EnterPrivacyVeil()
	if err != nil || !st.VeilActive || !st.PowerAssertionActive || veilShown != 1 {
		t.Fatalf("EnterPrivacyVeil unexpected: st=%+v err=%v", st, err)
	}

	// Physical input during privacy veil immediately hides veil, drops lease, and locks screen.
	if err := u.OnPhysicalInputDuringVeil(); err != nil {
		t.Fatalf("OnPhysicalInputDuringVeil: %v", err)
	}
	if lockedCalls != 1 || veilHidden != 1 || u.Status().VeilActive {
		t.Fatalf("expected immediate lock escalation: locked=%d hidden=%d status=%+v", lockedCalls, veilHidden, u.Status())
	}

	// Close tears down virtual display cleanly.
	u.Close()
	if virtualStopped != 1 {
		t.Fatalf("expected virtual display stopped on close, count=%d", virtualStopped)
	}

	// Verify power advice matrix for screen lock and battery clamshell.
	lockedState := EvaluateHostPowerAdvice(true, false, true, false)
	if lockedState.CanCaptureGUI || lockedState.RecommendedAction == "" {
		t.Fatalf("expected locked state to report CanCaptureGUI=false: %+v", lockedState)
	}
	clamshellBat := EvaluateHostPowerAdvice(false, true, false, false)
	if clamshellBat.CanCaptureGUI {
		t.Fatalf("expected battery clamshell to warn CanCaptureGUI=false: %+v", clamshellBat)
	}
}
