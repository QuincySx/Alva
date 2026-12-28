//go:build desktop

// Package blocks defines the document scope shared by Markdown renderers.
package blocks

import (
	"strings"
	"unicode"

	"github.com/egoist/mygo/ui"
)

type Surface uint8

const (
	SurfaceTranscript Surface = 1 << iota
	SurfaceResourceMarkdown
)

type Scope struct {
	Surface                                   Surface
	SessionID, BranchID, ChildID, RowID, Text string
	Generation                                uint64
	Streaming                                 bool
}

// UnclosedAtEnd reports whether an open data block's code (chart or
// table, named by language) already ends the message's complete text, so no
// closing fence can follow. Right after a reply completes, the reveal animation
// may still show a prefix: the block then looks open only because the rest has
// not been shown, and its code is not yet the end of the text. Whitespace is
// ignored so indented (list) fences compare too.
func UnclosedAtEnd(code, text, language string) bool {
	squeeze := func(s string) string {
		return strings.Map(func(r rune) rune {
			if unicode.IsSpace(r) {
				return -1
			}
			return r
		}, s)
	}
	code, text = squeeze(code), squeeze(text)
	if code == "" {
		// An opening fence with nothing after it.
		return strings.HasSuffix(text, "```"+language) || strings.HasSuffix(text, "~~~"+language)
	}
	return strings.HasSuffix(text, code)
}

// The categorical slots and their order are the validated reference palette
// (adjacent-pair CVD ΔE ≥ 8.4, normal-vision ΔE ≥ 19.3 on the Hub light and
// dark paper surfaces). Status colors stay reserved for state, never a series.
var (
	chartPaletteLight = [...]ui.Color{ui.Hex("#2a78d6"), ui.Hex("#eb6834"), ui.Hex("#1baf7a"), ui.Hex("#eda100"), ui.Hex("#e87ba4"), ui.Hex("#008300"), ui.Hex("#6250d6"), ui.Hex("#e34948")}
	chartPaletteDark  = [...]ui.Color{ui.Hex("#3987e5"), ui.Hex("#d95926"), ui.Hex("#199e70"), ui.Hex("#c98500"), ui.Hex("#d55181"), ui.Hex("#008300"), ui.Hex("#9085e9"), ui.Hex("#e66767")}
)

// Colors returns the shared read-only categorical palette for the current theme.
func Colors(dark bool) []ui.Color {
	if dark {
		return chartPaletteDark[:]
	}
	return chartPaletteLight[:]
}
