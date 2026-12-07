//go:build !darwin

package speech

import "context"

func Supported() bool { return false }
func runNative(context.Context, Options, <-chan struct{}, func(State, string) error) error {
	return ErrUnsupported
}
