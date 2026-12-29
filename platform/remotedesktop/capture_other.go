//go:build !darwin

package remotedesktop

import (
	"context"
	"errors"
)

func platformCaptureFrame(_ context.Context, _ CaptureTarget, _ uint32, _ int) ([]byte, int, int, error) {
	return nil, 0, 0, errors.New("remote desktop capture is only implemented on darwin")
}

func platformInjectInput(_ context.Context, _ InputEvent) error {
	return errors.New("remote desktop input injection is only implemented on darwin")
}

func platformIsScreenLocked() bool { return false }
