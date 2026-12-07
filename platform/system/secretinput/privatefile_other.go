//go:build !darwin && !linux && !windows

package secretinput

import (
	"errors"
	"os"
)

func OpenPrivateFile(string) (*os.File, error) {
	return nil, errors.New("private input file ownership is unsupported on this platform")
}
