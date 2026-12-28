//go:build desktop

package kit

import (
	"testing"

	"github.com/QuincySx/Alva/apps/ui/kit/internal/force"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func TestCheckboxInteractionAndPaint(t *testing.T) {
	for _, dark := range []bool{false, true} {
		on := false
		tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
			Checkbox(c, &on, "选择此项", CheckboxProps{Key: "cb"})
		}), 320, 120)
		tester.SetDark(dark)
		r, ok := tester.Find("选择此项")
		if !ok {
			t.Fatal("checkbox missing")
		}
		if r.H != theme.ControlHeight {
			t.Fatal("checkbox row is not 32px", r)
		}
		if err := tester.Click("选择此项"); err != nil || !on {
			t.Fatal("click did not check", err, on)
		}
		tester.Key(0, ui.KeyTab)
		tester.Key(0, ui.KeySpace)
		if on {
			t.Fatal("Space did not toggle the focused checkbox")
		}
	}
}

func TestCheckboxMarkPixels(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, tc := range []struct {
			name         string
			checked, mix bool
		}{{"off", false, false}, {"on", true, false}, {"mixed", false, true}} {
			on := tc.checked
			tester := ui.NewTester(func(c *ui.Context) {
				theme.Apply(c, theme.Options{})
				ui.Box(c).Fill().Padding(theme.Space6).Background(theme.UI(theme.Of(c).Surface)).Children(func() {
					Checkbox(c, &on, "标记", CheckboxProps{Mixed: tc.mix, Key: "cb"}).Label("Mark row")
				})
			}, 320, 120)
			tester.SetDark(dark)
			p := theme.For(dark)
			row, _ := tester.Find("Mark row")
			if row.H != theme.ControlHeight {
				t.Fatal("row is not 32px", row)
			}
			cy := row.Y + row.H/2
			if outside := kittest.PixelAt(tester, 320, row.X+checkBoxSize/2, cy-checkBoxSize/2+.5); !kittest.Near(outside, theme.UI(p.Surface)) {
				t.Fatal("checkbox must keep a 1px inset inside its slot", outside)
			}
			edgeColor := kittest.PixelAt(tester, 320, row.X+checkBoxSize/2, cy-checkBoxSize/2+1.5)
			inner := kittest.PixelAt(tester, 320, row.X+2, cy)
			wantEdge, wantInner := theme.UI(p.ControlBorder), theme.UI(p.Surface)
			if tc.checked || tc.mix {
				wantInner = theme.UI(p.Brand)
				wantEdge = wantInner
			}
			if !kittest.Near(edgeColor, wantEdge) || !kittest.Near(inner, wantInner) {
				t.Fatalf("%s %s: edge %v inner %v, want %v / %v", tc.name, darkName(dark), edgeColor, inner, wantEdge, wantInner)
			}
			if tc.checked {
				// The bend in the check is below the center, clear of the mixed bar.
				ink := kittest.PixelAt(tester, 320, row.X+checkBoxSize/2-1.5, cy+2.5)
				if !kittest.Within(ink, theme.UI(p.OnBrand), 12) {
					t.Fatal("check mark missing", ink)
				}
			}
			if tc.mix {
				if bar := kittest.PixelAt(tester, 320, row.X+checkBoxSize/2, cy); !kittest.Near(bar, theme.UI(p.OnBrand)) {
					t.Fatal("mixed bar missing", bar)
				}
			}
		}
	}
}

func TestHighContrastCheckboxKeepsSolidFillAndLegibleMark(t *testing.T) {
	on := true
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		Checkbox(c, &on, "高对比度", CheckboxProps{Key: "contrast"})
	}), 320, 120)
	tester.SetPreferences(ui.Preferences{HighContrast: true})
	for _, dark := range []bool{false, true} {
		tester.SetDark(dark)
		r, _ := tester.Find("高对比度")
		p := theme.For(dark)
		cy := r.Y + r.H/2
		fill := kittest.PixelAt(tester, 320, r.X+2, cy)
		tick := kittest.PixelAt(tester, 320, r.X+checkBoxSize/2-1.5, cy+2.5)
		if !kittest.Near(fill, theme.UI(p.Accent)) || !kittest.Within(tick, theme.UI(p.OnAccent), 12) {
			t.Fatal("check must remain visible at high contrast", dark, fill, tick)
		}
	}
}

func TestCheckboxMixedClickChecksAndFocusRingDraws(t *testing.T) {
	on := false
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		Checkbox(c, &on, "全选", CheckboxProps{Mixed: !on, Key: "all"})
	}), 320, 120)
	if err := tester.Click("全选"); err != nil || !on {
		t.Fatal("clicking a mixed checkbox did not set the value", on)
	}
	on = false
	forced := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		force.With(force.Focus, func() { Checkbox(c, &on, "焦点", CheckboxProps{Key: "f"}).Label("Focus row") })
	}), 320, 120)
	r, _ := forced.Find("Focus row")
	top := kittest.PixelAt(forced, 320, r.X+checkBoxSize/2, r.Y+r.H/2-checkBoxSize/2+.5)
	if !kittest.Near(top, theme.UI(theme.Light.Accent)) {
		t.Fatal("focus ring missing on the checkbox mark", top)
	}
}

func TestCheckboxDisabledIsInertAndSkipped(t *testing.T) {
	a, b := false, false
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		ui.Column(c).Children(func() {
			Checkbox(c, &a, "停用项", CheckboxProps{Disabled: true, Key: "a"})
			Checkbox(c, &b, "可用项", CheckboxProps{Key: "b"})
		})
	}), 320, 160)
	_ = tester.Click("停用项")
	tester.Key(0, ui.KeyTab)
	if a || !tester.Focused("可用项") {
		t.Fatal("disabled checkbox toggled or took focus", a)
	}
}

func TestSwitchInteractionAndPaint(t *testing.T) {
	for _, dark := range []bool{false, true} {
		on := false
		tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
			Switch(c, &on, "启用", SwitchProps{Key: "sw"})
		}), 240, 120)
		tester.SetDark(dark)
		p := theme.For(dark)
		r, ok := tester.Find("启用")
		if !ok || r.W != switchWidth || r.H != switchHeight {
			t.Fatal("switch is not 38x24", r)
		}
		cy := r.Y + r.H/2
		thumbOff := kittest.PixelAt(tester, 240, r.X+switchInset+switchThumb/2, cy)
		offTrack := kittest.PixelAt(tester, 240, r.X+switchWidth-switchInset-switchThumb/2, cy)
		if !kittest.Near(thumbOff, theme.UI(p.OnBrand)) || !kittest.Near(offTrack, theme.UI(p.Border).Mix(theme.UI(p.ControlBorder), .35)) {
			t.Fatalf("off switch: thumb %v, track %v", thumbOff, offTrack)
		}
		tester.Key(0, ui.KeyTab)
		tester.Key(0, ui.KeySpace)
		if !on {
			t.Fatal("Space did not turn the switch on")
		}
		track := kittest.PixelAt(tester, 240, r.X+switchInset+switchThumb/2, cy)
		thumbOn := kittest.PixelAt(tester, 240, r.X+switchWidth-switchInset-switchThumb/2, cy)
		wantTrack := theme.UI(p.Brand)
		if !kittest.Near(track, wantTrack) || !kittest.Near(thumbOn, theme.UI(p.OnBrand)) {
			t.Fatalf("on track %v thumb %v, want %v / %v", track, thumbOn, wantTrack, p.OnBrand)
		}
		// Focus ring: accent line just outside the track top edge row.
		if ring := kittest.PixelAt(tester, 240, r.X+r.W/2, r.Y+.5); !kittest.Near(ring, theme.UI(p.Accent)) {
			t.Fatal("focus ring missing", ring)
		}
	}
}

func TestSwitchDisabledStaysQuiet(t *testing.T) {
	on := true
	tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
		Switch(c, &on, "停用开关", SwitchProps{Disabled: true, Key: "sw"})
	}), 240, 120)
	r, _ := tester.Find("停用开关")
	_ = tester.Click("停用开关")
	if !on {
		t.Fatal("disabled switch changed")
	}
	// A disabled "on" switch does not use the accent track.
	track := kittest.PixelAt(tester, 240, r.X+switchInset+switchThumb/2, r.Y+r.H/2)
	if kittest.Within(track, theme.UI(theme.Light.Accent), 8) {
		t.Fatal("disabled switch painted the active accent track", track)
	}
}

func TestCheckboxAndSwitchShowHoverAndPress(t *testing.T) {
	for _, dark := range []bool{false, true} {
		var previousBox, previousTrack ui.Color
		for _, state := range []force.State{force.None, force.Hover, force.Pressed} {
			on := true
			tt := ui.NewTester(kittest.Row(func(c *ui.Context) {
				force.With(state, func() { Checkbox(c, &on, "choice", CheckboxProps{Key: "choice"}) })
				force.With(state, func() { Switch(c, &on, "toggle", SwitchProps{Key: "switch"}) })
			}), 320, 120)
			tt.SetDark(dark)
			checkbox, _ := tt.Find("choice")
			toggle, _ := tt.Find("toggle")
			box := kittest.PixelAt(tt, 320, checkbox.X+2, checkbox.Y+checkbox.H/2)
			track := kittest.PixelAt(tt, 320, toggle.X+10, toggle.Y+toggle.H/2)
			if state != force.None && (kittest.Near(box, previousBox) || kittest.Near(track, previousTrack)) {
				t.Fatalf("dark=%t state=%v: checkbox %v -> %v, switch %v -> %v", dark, state, previousBox, box, previousTrack, track)
			}
			previousBox, previousTrack = box, track
		}
	}
}

// Every device-pixel column along each arm must contain foreground ink.
// Sampling just the three vertices misses disconnected dots on some renderers.
func TestCheckboxCheckHasContinuousArms(t *testing.T) {
	for _, dark := range []bool{false, true} {
		for _, scale := range []float32{1, 2} {
			on := true
			tt := ui.NewTester(kittest.Centered(func(c *ui.Context) {
				Checkbox(c, &on, "checked", CheckboxProps{Key: "checked"})
			}), 320, 120)
			tt.SetDark(dark)
			tt.SetScale(scale)
			tt.Frame()
			r, _ := tt.Find("checked")
			ink := theme.UI(theme.For(dark).OnBrand)
			step := 1 / scale
			for dx := 5 + step/2; dx < 13.5; dx += step {
				// The short arm descends to (7.75, 12); the long arm rises to (13.5, 6).
				dy := dx - 7.75
				if dy > 0 {
					dy = -dy * 6 / 5.75
				}
				y := r.Y + r.H/2 + 3 + dy
				if !kittest.Within(kittest.PixelAt(tt, 320, r.X+dx, y), ink, 80) {
					t.Fatalf("disconnected check at x=%.2f, dark=%t, scale=%g", dx, dark, scale)
				}
			}
		}
	}
}
