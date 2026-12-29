// Code generated from design.json; DO NOT EDIT. Regenerate with: go generate ./apps/ui/kit/theme

package theme

import "time"

// Palette contains the colors and shadows for one appearance.
type Palette struct {
	Canvas          Color
	Surface         Color
	Subtle          Color
	Hover           Color
	Sidebar         Color
	ComposerSurface Color
	ComposerBorder  Color
	Text            Color
	Secondary       Color
	Border          Color
	Accent          Color
	OnAccent        Color
	AccentSoft      Color
	Brand           Color
	OnBrand         Color
	Unread          Color
	ControlBorder   Color
	Success         Color
	SuccessBg       Color
	Warning         Color
	WarningBg       Color
	Danger          Color
	DangerBg        Color
	Scrim           Color
	Transparent     Color
	Popup           Shadow
	Composer        Shadow
}

// Light is the light appearance.
var Light = Palette{
	Canvas:          Color{0xF0, 0xF2, 0xF4, 0xFF},
	Surface:         Color{0xFF, 0xFF, 0xFF, 0xFF},
	Subtle:          Color{0xEF, 0xF1, 0xF4, 0xFF},
	Hover:           Color{0xE6, 0xE9, 0xEE, 0xFF},
	Sidebar:         Color{0xF6, 0xF7, 0xF9, 0xFF},
	ComposerSurface: Color{0xFF, 0xFF, 0xFF, 0xFF},
	ComposerBorder:  Color{0xDF, 0xE3, 0xEA, 0xFF},
	Text:            Color{0x14, 0x16, 0x1A, 0xFF},
	Secondary:       Color{0x60, 0x67, 0x74, 0xFF},
	Border:          Color{0xE5, 0xE8, 0xEE, 0xFF},
	Accent:          Color{0x00, 0x6C, 0xE0, 0xFF},
	OnAccent:        Color{0xFF, 0xFF, 0xFF, 0xFF},
	AccentSoft:      Color{0xE8, 0xF1, 0xFF, 0xFF},
	Brand:           Color{0x00, 0x6C, 0xE0, 0xFF},
	OnBrand:         Color{0xFF, 0xFF, 0xFF, 0xFF},
	Unread:          Color{0x00, 0x7A, 0xFF, 0xFF},
	ControlBorder:   Color{0x8E, 0x95, 0xA4, 0xFF},
	Success:         Color{0x15, 0x80, 0x3D, 0xFF},
	SuccessBg:       Color{0xEA, 0xFB, 0xF0, 0xFF},
	Warning:         Color{0xB4, 0x53, 0x09, 0xFF},
	WarningBg:       Color{0xFF, 0xF7, 0xE6, 0xFF},
	Danger:          Color{0xDC, 0x26, 0x26, 0xFF},
	DangerBg:        Color{0xFE, 0xEF, 0xEF, 0xFF},
	Scrim:           Color{0xE3, 0xE6, 0xED, 0xFF},
	Transparent:     Color{0xFF, 0xFF, 0xFF, 0x00},
	Popup:           Shadow{X: 0, Y: 8, Blur: 30, Spread: -6, Color: Color{0x20, 0x26, 0x35, 0x1A}},
	Composer:        Shadow{X: 0, Y: 2, Blur: 10, Spread: -2, Color: Color{0x0F, 0x17, 0x2A, 0x06}},
}

// Dark is the dark appearance.
var Dark = Palette{
	Canvas:          Color{0x11, 0x13, 0x15, 0xFF},
	Surface:         Color{0x1B, 0x1E, 0x22, 0xFF},
	Subtle:          Color{0x24, 0x28, 0x2E, 0xFF},
	Hover:           Color{0x2C, 0x31, 0x39, 0xFF},
	Sidebar:         Color{0x16, 0x19, 0x1D, 0xFF},
	ComposerSurface: Color{0x1E, 0x22, 0x28, 0xFF},
	ComposerBorder:  Color{0x2E, 0x34, 0x3E, 0xFF},
	Text:            Color{0xF2, 0xF4, 0xF7, 0xFF},
	Secondary:       Color{0x9B, 0xA3, 0xB0, 0xFF},
	Border:          Color{0x29, 0x2E, 0x36, 0xFF},
	Accent:          Color{0x4D, 0xA3, 0xFF, 0xFF},
	OnAccent:        Color{0x09, 0x18, 0x2D, 0xFF},
	AccentSoft:      Color{0x1A, 0x2B, 0x42, 0xFF},
	Brand:           Color{0x0A, 0x7A, 0xFF, 0xFF},
	OnBrand:         Color{0xFF, 0xFF, 0xFF, 0xFF},
	Unread:          Color{0x4D, 0xA3, 0xFF, 0xFF},
	ControlBorder:   Color{0x6B, 0x72, 0x80, 0xFF},
	Success:         Color{0x4A, 0xDE, 0x80, 0xFF},
	SuccessBg:       Color{0x15, 0x2E, 0x22, 0xFF},
	Warning:         Color{0xFB, 0xBF, 0x24, 0xFF},
	WarningBg:       Color{0x31, 0x26, 0x14, 0xFF},
	Danger:          Color{0xF8, 0x71, 0x71, 0xFF},
	DangerBg:        Color{0x35, 0x1C, 0x20, 0xFF},
	Scrim:           Color{0x10, 0x12, 0x16, 0xFF},
	Transparent:     Color{0xFF, 0xFF, 0xFF, 0x00},
	Popup:           Shadow{X: 0, Y: 8, Blur: 30, Spread: -6, Color: Color{0x00, 0x00, 0x00, 0x66}},
	Composer:        Shadow{X: 0, Y: 4, Blur: 20, Spread: -4, Color: Color{0x00, 0x00, 0x00, 0x1B}},
}

// Font families.
const (
	FontFamily = "Alva UI Sans SC"
	FontIcons  = "Alva Interface Icons"
	FontMono   = "JetBrains Mono"
)

// Scale values: font sizes and weights, line heights, spacing, radii, strokes, control sizes and motion.
const (
	FontSizeCaption    = 11
	FontSizeBody       = 13
	FontSizeSubtitle   = 14
	FontSizeHeading    = 20
	FontSizeDisplay    = 28
	FontSizeIcon       = 16
	FontSizeIconSmall  = 14
	FontWeightRegular  = 400
	FontWeightStrong   = 600
	LineNormal         = 1.5
	LineReading        = 1.6
	Space1             = 4
	Space2             = 8
	Space3             = 12
	Space4             = 16
	Space6             = 24
	Space8             = 32
	SpaceSidebarX      = 9
	SpaceSidebarY      = 10
	RadiusSmall        = 4
	RadiusCtrl         = 8
	RadiusPane         = 14
	RadiusCard         = 16
	RadiusComposer     = 18
	RadiusPill         = 99
	BorderFocus        = 2
	ControlHeight      = 32
	ControlIcon        = 28
	ControlRow         = 28
	IconSize           = 16
	IconSmall          = 14
	SizeSidebar        = 220
	SizeNavigation     = 208
	SizeViewportHeight = 960
	SizeHeader         = 36
	SizePanelHeader    = 52
	MotionNormal       = 160 * time.Millisecond
	MotionSpinner      = 840 * time.Millisecond
)

// Flags.
const (
	MotionReduced = false
)

// SizePanel is design token size.panel; narrow selects the Viewport/Narrow mode.
func SizePanel(narrow bool) float32 {
	if narrow {
		return 320
	}
	return 432
}

// SizeViewportWidth is design token size.viewport.width; narrow selects the Viewport/Narrow mode.
func SizeViewportWidth(narrow bool) float32 {
	if narrow {
		return 1024
	}
	return 1440
}
