//go:build !darwin && !linux

package localpty

import (
	"context"
	"errors"
	"os/exec"
)

const Supported = false

func Run(context.Context, *exec.Cmd, Size, <-chan Size, <-chan []byte, func(), func([]byte) error) error {
	return errors.ErrUnsupported
}
