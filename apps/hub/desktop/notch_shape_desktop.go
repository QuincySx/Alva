//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"

	"github.com/egoist/mygo/ui"
)

// NotchStyle selects the silhouette of the macOS notch overlay.
type NotchStyle string

const (
	NotchStyleNotch   NotchStyle = "notch"
	NotchStyleCapsule NotchStyle = "capsule"
)

func parseNotchStyle(s string) NotchStyle {
	if s == string(NotchStyleCapsule) {
		return NotchStyleCapsule
	}
	return NotchStyleNotch
}

// NotchConfig stores the desktop-local macOS notch HUD settings.
type NotchConfig struct {
	Enabled bool       `json:"enabled"`
	Style   NotchStyle `json:"style"`
}

func defaultNotchConfig() NotchConfig {
	return NotchConfig{
		Enabled: true,
		Style:   NotchStyleNotch,
	}
}

func notchConfigPath(dataDir string) string {
	if dataDir == "" {
		return ""
	}
	return filepath.Join(dataDir, "desktop-core", "notch.json")
}

func loadNotchConfig(dataDir string) NotchConfig {
	cfg := defaultNotchConfig()
	path := notchConfigPath(dataDir)
	if path == "" {
		return cfg
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return cfg
	}
	var disk struct {
		Enabled *bool  `json:"enabled"`
		Style   string `json:"style"`
	}
	if err := json.Unmarshal(raw, &disk); err != nil {
		return cfg
	}
	if disk.Enabled != nil {
		cfg.Enabled = *disk.Enabled
	}
	if disk.Style != "" {
		cfg.Style = parseNotchStyle(disk.Style)
	}
	return cfg
}

func saveNotchConfig(dataDir string, cfg NotchConfig) error {
	path := notchConfigPath(dataDir)
	if path == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	cfg.Style = parseNotchStyle(string(cfg.Style))
	raw, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := path + ".tmp"
	if err := os.WriteFile(tmp, raw, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

// NotchShapeSpec mirrors k9-pad / notchkit-core geometry constants so the
// silhouette attaches seamlessly to the physical MacBook notch.
type NotchShapeSpec struct {
	CompactTopRadius       float32
	CompactBottomRadius    float32
	ExpandedTopRadius      float32
	ExpandedBottomRadius   float32
	ExpandedDropHeight     float32
	ContinuousCornerFactor float32
}

const (
	notchCardContentWidth float32 = 348.0
	notchCardPadding      float32 = 18.0
	notchCardDropHeight   float32 = 136.0
	notchCompactSideExtra float32 = 136.0
	notchCompactMinWidth  float32 = 316.0
	notchTopBleed         float64 = 0.5
	notchBottomOverlap    float32 = 0.5
)

func defaultNotchShapeSpec() NotchShapeSpec {
	return NotchShapeSpec{
		CompactTopRadius:       6.0,
		CompactBottomRadius:    14.0,
		ExpandedTopRadius:      12.0,
		ExpandedBottomRadius:   22.0,
		ExpandedDropHeight:     notchCardDropHeight,
		ContinuousCornerFactor: 0.62,
	}
}

func notchLerp(a, b, t float32) float32 { return a + (b-a)*t }

func notchClamp(v, lo, hi float32) float32 {
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func notchQuadToCube(p *ui.Path, sx, sy, cx, cy, ex, ey float32) {
	c1x := sx + (2.0/3.0)*(cx-sx)
	c1y := sy + (2.0/3.0)*(cy-sy)
	c2x := ex + (2.0/3.0)*(cx-ex)
	c2y := ey + (2.0/3.0)*(cy-ey)
	p.CubeTo(c1x, c1y, c2x, c2y, ex, ey)
}

// buildNotchOutlinePath builds the clockwise closed outline of the notch or
// capsule shape translated by (ox, oy) in MyGo content coordinates.
func buildNotchOutlinePath(spec NotchShapeSpec, style NotchStyle, ox, oy, width, height, barHeight float32) *ui.Path {
	width = max(width, 0)
	height = max(height, 0)
	barHeight = notchClamp(barHeight, 0, height)
	k := notchClamp(spec.ContinuousCornerFactor, 0, 1)

	path := &ui.Path{}
	if width <= 0 || height <= 0 {
		return path
	}

	if style == NotchStyleCapsule {
		r := min(barHeight/2.0, width/2.0)
		r = min(r, height/2.0)
		path.MoveTo(ox+r, oy)
		path.LineTo(ox+width-r, oy)
		path.CubeTo(ox+width-r*(1-k), oy, ox+width, oy+r*(1-k), ox+width, oy+r)
		path.LineTo(ox+width, oy+height-r)
		path.CubeTo(ox+width, oy+height-r*(1-k), ox+width-r*(1-k), oy+height, ox+width-r, oy+height)
		path.LineTo(ox+r, oy+height)
		path.CubeTo(ox+r*(1-k), oy+height, ox, oy+height-r*(1-k), ox, oy+height-r)
		path.LineTo(ox, oy+r)
		path.CubeTo(ox, oy+r*(1-k), ox+r*(1-k), oy, ox+r, oy)
		path.Close()
		return path
	}

	scale := max(barHeight/32.0, 0.5)
	drop := max(height-barHeight, 0)
	progress := float32(1.0)
	if spec.ExpandedDropHeight > 0 {
		progress = notchClamp(drop/spec.ExpandedDropHeight, 0, 1)
	}
	topBase := notchLerp(spec.CompactTopRadius, spec.ExpandedTopRadius, progress)
	botBase := notchLerp(spec.CompactBottomRadius, spec.ExpandedBottomRadius, progress)
	topR := notchClamp(topBase*scale, 0, width/4.0)
	botR := notchClamp(botBase*scale, 0, min(width/4.0, max(height-topR, 0)))

	left := ox + topR
	right := ox + width - topR
	bottom := oy + height

	// Start at top-left ear tip (ox, oy) -> concave top-left ear -> straight side ->
	// squircle-like bottom-left -> bottom -> bottom-right -> straight right side ->
	// concave top-right ear -> close along top edge.
	path.MoveTo(ox, oy)
	notchQuadToCube(path, ox, oy, left, oy, left, oy+topR)
	path.LineTo(left, bottom-botR)
	notchQuadToCube(path, left, bottom-botR, left, bottom, left+botR, bottom)
	path.LineTo(right-botR, bottom)
	notchQuadToCube(path, right-botR, bottom, right, bottom, right, bottom-botR)
	path.LineTo(right, oy+topR)
	notchQuadToCube(path, right, oy+topR, right, oy, ox+width, oy)
	path.Close()
	return path
}

// NotchSpring models critically/under-damped spring motion matching notchkit-core's
// MotionPreset::ELEGANT.
type NotchSpring struct {
	Response float32
	Damping  float32
}

var (
	notchSpringOpen   = NotchSpring{Response: 0.42, Damping: 0.82}
	notchSpringClose  = NotchSpring{Response: 0.38, Damping: 1.00}
	notchSpringAppear = NotchSpring{Response: 0.30, Damping: 0.78}
)

type notchAnimatedValue struct {
	value    float32
	velocity float32
	target   float32
	spring   NotchSpring
}

func newNotchAnimatedValue(v float32, sp NotchSpring) notchAnimatedValue {
	return notchAnimatedValue{value: v, target: v, spring: sp}
}

func (a *notchAnimatedValue) setTarget(target float32, sp NotchSpring) {
	a.target = target
	a.spring = sp
}

func (a *notchAnimatedValue) settled() bool {
	return math.Abs(float64(a.target-a.value)) < 0.5 && math.Abs(float64(a.velocity)) < 5.0
}

func (a *notchAnimatedValue) step(dt float32) bool {
	if a.settled() {
		a.value = a.target
		a.velocity = 0
		return false
	}
	resp := max(a.spring.Response, 0.001)
	omega := float32(2.0*math.Pi) / resp
	stiffness := omega * omega
	damping := 2.0 * max(a.spring.Damping, 0) * omega

	rem := notchClamp(dt, 0, 0.05)
	const maxSubstep float32 = 1.0 / 120.0
	for rem > 0 {
		h := min(rem, maxSubstep)
		rem -= h
		acc := -stiffness*(a.value-a.target) - damping*a.velocity
		a.velocity += acc * h
		a.value += a.velocity * h
	}
	if a.settled() {
		a.value = a.target
		a.velocity = 0
		return false
	}
	return true
}
