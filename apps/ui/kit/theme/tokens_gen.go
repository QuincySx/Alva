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
	Canvas:          Color{0xF3, 0xF4, 0xF6, 0xFF},
	Surface:         Color{0xFF, 0xFF, 0xFF, 0xFF},
	Subtle:          Color{0xF1, 0xF2, 0xF4, 0xFF},
	Hover:           Color{0xE6, 0xE8, 0xEC, 0xFF},
	Sidebar:         Color{0xF8, 0xF8, 0xFA, 0xFF},
	ComposerSurface: Color{0xFF, 0xFF, 0xFF, 0xFF},
	ComposerBorder:  Color{0xD4, 0xD7, 0xDF, 0xFF},
	Text:            Color{0x18, 0x18, 0x1B, 0xFF},
	Secondary:       Color{0x63, 0x68, 0x74, 0xFF},
	Border:          Color{0xE4, 0xE6, 0xEB, 0xFF},
	Accent:          Color{0x24, 0x57, 0xD6, 0xFF},
	OnAccent:        Color{0xFF, 0xFF, 0xFF, 0xFF},
	AccentSoft:      Color{0xEC, 0xF0, 0xF6, 0xFF},
	Brand:           Color{0x18, 0x18, 0x1B, 0xFF},
	OnBrand:         Color{0xFF, 0xFF, 0xFF, 0xFF},
	Unread:          Color{0x25, 0x63, 0xEB, 0xFF},
	ControlBorder:   Color{0x8A, 0x90, 0x9E, 0xFF},
	Success:         Color{0x16, 0x65, 0x34, 0xFF},
	SuccessBg:       Color{0xEC, 0xFD, 0xF3, 0xFF},
	Warning:         Color{0x92, 0x40, 0x0E, 0xFF},
	WarningBg:       Color{0xFE, 0xF9, 0xEC, 0xFF},
	Danger:          Color{0xB9, 0x1C, 0x1C, 0xFF},
	DangerBg:        Color{0xFE, 0xF2, 0xF2, 0xFF},
	Scrim:           Color{0xE3, 0xE6, 0xED, 0xFF},
	Transparent:     Color{0xFF, 0xFF, 0xFF, 0x00},
	Popup:           Shadow{X: 0, Y: 8, Blur: 30, Spread: -6, Color: Color{0x20, 0x26, 0x35, 0x1A}},
	Composer:        Shadow{X: 0, Y: 2, Blur: 10, Spread: -2, Color: Color{0x0F, 0x17, 0x2A, 0x06}},
}

// Dark is the dark appearance.
var Dark = Palette{
	Canvas:          Color{0x0E, 0x0F, 0x12, 0xFF},
	Surface:         Color{0x16, 0x17, 0x1B, 0xFF},
	Subtle:          Color{0x1E, 0x20, 0x26, 0xFF},
	Hover:           Color{0x27, 0x2A, 0x32, 0xFF},
	Sidebar:         Color{0x12, 0x13, 0x17, 0xFF},
	ComposerSurface: Color{0x1B, 0x1D, 0x23, 0xFF},
	ComposerBorder:  Color{0x2E, 0x31, 0x3B, 0xFF},
	Text:            Color{0xF1, 0xF2, 0xF4, 0xFF},
	Secondary:       Color{0x9E, 0xA3, 0xB0, 0xFF},
	Border:          Color{0x27, 0x2A, 0x33, 0xFF},
	Accent:          Color{0x7E, 0xB6, 0xFF, 0xFF},
	OnAccent:        Color{0x0D, 0x14, 0x24, 0xFF},
	AccentSoft:      Color{0x24, 0x28, 0x34, 0xFF},
	Brand:           Color{0x2F, 0x63, 0xE0, 0xFF},
	OnBrand:         Color{0xFF, 0xFF, 0xFF, 0xFF},
	Unread:          Color{0x60, 0xA5, 0xFA, 0xFF},
	ControlBorder:   Color{0x6B, 0x71, 0x80, 0xFF},
	Success:         Color{0x86, 0xEF, 0xAC, 0xFF},
	SuccessBg:       Color{0x16, 0x2B, 0x20, 0xFF},
	Warning:         Color{0xFC, 0xD3, 0x4D, 0xFF},
	WarningBg:       Color{0x2E, 0x25, 0x14, 0xFF},
	Danger:          Color{0xFC, 0xA5, 0xA5, 0xFF},
	DangerBg:        Color{0x33, 0x1B, 0x1F, 0xFF},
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
