// Package localpty owns a local process and its interactive controlling terminal.
package localpty

// Size is the visible terminal grid in character cells.
type Size struct {
	Cols, Rows int
}
