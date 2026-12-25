// Package ghosttyvt decodes terminal output into a display-only cell grid.
// Terminal queries never have a route back to the observed application.
package ghosttyvt

type Screen struct {
	Lines             []string
	Runs              [][]Run
	CursorX, CursorY  int // Zero-based cells, valid when CursorVisible.
	CursorVisible     bool
	ApplicationCursor bool // DECCKM: arrow keys use SS3 instead of CSI.
	BracketedPaste    bool // DECSET 2004, set by the program receiving input.
	Renderer          string
}

// Run describes adjacent cells with identical styling. Colors are packed
// 0xRRGGBB, or -1 to inherit the view's default foreground or background.
type Run struct {
	Text                            string
	X, Width                        int
	FG, BG                          int
	Bold, Italic, Underline, Strike bool
}
