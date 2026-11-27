// INPUT: JumpToLatest and the MyGo headless pointer and keyboard inputs.
// OUTPUT: Capsule geometry, neutral states, focus ring and real activation checks in both appearances.
// POS: [L7 Kit tests] Exercises the live control independently of the gallery and chat placement.
//go:build desktop

package kit

import (
	"testing"

	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func TestJumpToLatestPointerKeyboardAndAppearance(t *testing.T) {
	if err := theme.RegisterFonts(); err != nil {
		t.Fatal(err)
	}
	for _, sample := range []struct {
		name    string
		dark    bool
		palette theme.Palette
	}{
		{"light", false, theme.Light},
		{"dark", true, theme.Dark},
	} {
		t.Run(sample.name, func(t *testing.T) {
			const width = 260
			const label = "跳到最新消息"
			const buttonName = "Capsule test target"
			calls := 0
			var measuredText float32
			tester := ui.NewTester(kittest.Centered(func(c *ui.Context) {
				measuredText, _ = c.MeasureText(0, ui.Span{Text: label, Size: theme.FontSizeBody, Weight: theme.FontWeightStrong})
				// Rename the button in this harness to measure the text element itself.
				JumpToLatest(c, func() { calls++ }).Label(buttonName)
			}), width, 120)
			tester.SetDark(sample.dark)
			chip, ok := tester.Find(buttonName)
			if !ok || chip.W != jumpToLatestWidth || chip.H != theme.ControlHeight {
				t.Fatal("the capsule does not have its design dimensions", chip)
			}
			caption, ok := tester.Find(label)
			if !ok || caption.W+.5 < measuredText {
				t.Fatal("the complete caption does not fit the capsule", caption, measuredText)
			}
			center, middle := chip.X+chip.W/2, chip.Y+chip.H/2
			pixel := func(y float32) ui.Color { return kittest.PixelAt(tester, width, center, y) }
			if got := pixel(chip.Y + 4); !kittest.Near(got, theme.UI(sample.palette.Hover)) {
				t.Fatal("default fill differs from the neutral design token", got)
			}
			tester.Move(center, middle)
			if got := pixel(chip.Y + 4); !kittest.Near(got, theme.UI(sample.palette.Border)) {
				t.Fatal("hover did not change the capsule fill", got)
			}
			tester.Press(center, middle)
			if got := pixel(chip.Y + .5); !kittest.Within(got, theme.UI(sample.palette.ControlBorder), 20) {
				t.Fatal("pressed state did not draw the control border", got)
			}
			tester.Release(center, middle)
			if calls != 1 {
				t.Fatal("pointer activation was not invoked once", calls)
			}
			tester.Move(0, 0)
			tester.Key(0, ui.KeyTab)
			if !tester.Focused(buttonName) || !kittest.Within(pixel(chip.Y+.5), theme.UI(sample.palette.Accent), 20) {
				t.Fatal("the capsule lacks a keyboard focus stop or ring")
			}
			tester.Key(0, ui.KeyEnter)
			tester.Key(0, ui.KeySpace)
			if calls != 3 {
				t.Fatal("Enter and Space did not each activate the capsule", calls)
			}
		})
	}
}
