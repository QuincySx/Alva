//go:build !darwin && !linux

package projectfiles

import (
	"context"
	"errors"
)

func (b *Browser) watchNative(context.Context, []string, bool, func([]string)) error {
	return errors.ErrUnsupported
}
