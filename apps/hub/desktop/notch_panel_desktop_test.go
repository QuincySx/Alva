//go:build desktop

package hubdesktop

import (
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestNotchOutlineGeometryAndSprings(t *testing.T) {
	spec := defaultNotchShapeSpec()
	for _, style := range []NotchStyle{NotchStyleNotch, NotchStyleCapsule} {
		for _, drop := range []float32{0, 48, notchCardDropHeight} {
			path := buildNotchOutlinePath(spec, style, 10, 0, 384, 32+drop, 32)
			bounds := path.Bounds()
			if bounds.W < 380 || bounds.H < 31 {
				t.Fatalf("style=%s drop=%v unexpected bounds %+v", style, drop, bounds)
			}
		}
	}

	// Verify spring convergence and zero overshoot on close.
	for _, sp := range []NotchSpring{notchSpringOpen, notchSpringClose, notchSpringAppear} {
		v := newNotchAnimatedValue(0, sp)
		v.setTarget(300, sp)
		for range 300 {
			v.step(1.0 / 60.0)
		}
		if v.value != 300 {
			t.Fatalf("spring %+v did not converge: %v", sp, v.value)
		}
	}
	closing := newNotchAnimatedValue(notchCardDropHeight, notchSpringClose)
	closing.setTarget(0, notchSpringClose)
	for closing.step(1.0 / 60.0) {
		if closing.value < -0.01 {
			t.Fatalf("close spring overshot below zero: %v", closing.value)
		}
	}
}

func TestNotchConfigPersistence(t *testing.T) {
	dir := t.TempDir()
	def := loadNotchConfig(dir)
	if !def.Enabled || def.Style != NotchStyleNotch {
		t.Fatalf("unexpected default notch config: %+v", def)
	}
	want := NotchConfig{Enabled: false, Style: NotchStyleCapsule}
	if err := saveNotchConfig(dir, want); err != nil {
		t.Fatal(err)
	}
	got := loadNotchConfig(dir)
	if got != want {
		t.Fatalf("loaded notch config %+v, want %+v", got, want)
	}
}

func TestNotchHUDStateChoreographyAndPreviewRender(t *testing.T) {
	dir := t.TempDir()
	openedSession := ""
	hud := newNotchHUD(nil, dir, func(id string) { openedSession = id })

	// 1. Running session -> Compact state.
	hud.UpdateSnapshot(notchSnapshot{RunningCount: 2})
	hud.recomputeTarget()
	if hud.target != notchCompact {
		t.Fatalf("expected compact target for running sessions, got %v", hud.target)
	}
	for range 120 {
		hud.lastTick = time.Now().Add(-16 * time.Millisecond)
		if !hud.stepAnimation() {
			break
		}
	}
	w, h := hud.nativeFrameSize()
	compactTester := ui.NewTester(hud.Build, int(w), int(h))
	compactTester.Frame()
	if !compactTester.HasText("Alva") || !compactTester.HasText("2 运行中") {
		t.Fatalf("compact notch missing running wing labels: %v", compactTester.Texts())
	}
	saveSessionScreenshot(t, compactTester, "notch-compact.png")

	// 2. Pending approval -> Expanded state with allow/deny/open controls.
	hud.UpdateSnapshot(notchSnapshot{
		RunningCount: 1,
		Pending: []notchPendingItem{{
			Kind:         notchPendingApproval,
			SessionID:    "sess-42",
			SessionTitle: "修打包脚本",
			RequestID:    "req-1",
			Title:        "execute_shell",
			Detail:       "go test ./apps/hub/desktop",
		}},
	})
	hud.recomputeTarget()
	if hud.target != notchExpanded {
		t.Fatalf("expected expanded target for pending approval, got %v", hud.target)
	}
	for range 200 {
		hud.lastTick = time.Now().Add(-16 * time.Millisecond)
		if !hud.stepAnimation() {
			break
		}
	}
	w, h = hud.nativeFrameSize()
	expTester := ui.NewTester(hud.Build, int(w), int(h))
	expTester.Frame()
	for _, want := range []string{"待审批", "execute_shell", "go test ./apps/hub/desktop", "允许一次", "拒绝"} {
		if !expTester.HasText(want) {
			t.Fatalf("expanded notch missing %q; texts=%v", want, expTester.Texts())
		}
	}
	saveSessionScreenshot(t, expTester, "notch-expanded-approval.png")

	if err := expTester.Click("Notch open session"); err != nil {
		t.Fatalf("click Notch open session: %v", err)
	}
	if openedSession != "sess-42" {
		t.Fatalf("expected openSession(%q), got %q", "sess-42", openedSession)
	}

	// 3. Switch to Capsule style and capture screenshot.
	hud.cfg.Style = NotchStyleCapsule
	hud.recomputeTarget()
	for range 200 {
		hud.lastTick = time.Now().Add(-16 * time.Millisecond)
		if !hud.stepAnimation() {
			break
		}
	}
	w, h = hud.nativeFrameSize()
	capTester := ui.NewTester(hud.Build, int(w), int(h))
	capTester.Frame()
	saveSessionScreenshot(t, capTester, "notch-capsule-approval.png")

	// 4. Clearing snapshot collapses back to Hidden (1x1).
	hud.UpdateSnapshot(notchSnapshot{})
	hud.recomputeTarget()
	if hud.target != notchHidden {
		t.Fatalf("expected hidden target when idle, got %v", hud.target)
	}
	for range 240 {
		hud.lastTick = time.Now().Add(-16 * time.Millisecond)
		if !hud.stepAnimation() {
			break
		}
	}
	w, h = hud.nativeFrameSize()
	if w != 1 || h != 1 {
		t.Fatalf("expected 1x1 idle frame, got %.0fx%.0f", w, h)
	}
}
