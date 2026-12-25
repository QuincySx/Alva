//go:build novt

package ghosttyvt

import "errors"

const Enabled = false

type Terminal struct{}

var errDisabled = errors.New("libghostty-vt 未编入此版本")

func New(int, int) (*Terminal, error)     { return nil, errDisabled }
func (*Terminal) Feed([]byte) error       { return errDisabled }
func (*Terminal) Resize(int, int) error   { return errDisabled }
func (*Terminal) Screen() (Screen, error) { return Screen{}, errDisabled }
func (*Terminal) Close()                  {}

func ModuleAvailable() bool { return false }
func Module() []byte        { return nil }
