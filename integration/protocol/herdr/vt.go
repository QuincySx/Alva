package herdr

import "github.com/QuincySx/Alva/platform/system/ghosttyvt"

type vtScreen interface {
	Feed([]byte) error
	Resize(cols, rows int) error
	Screen() (Screen, error)
	Close()
}

func vtEnabled() bool                        { return ghosttyvt.Enabled }
func newVT(cols, rows int) (vtScreen, error) { return ghosttyvt.New(cols, rows) }
