//go:build !unix

package process

import (
	"errors"
	"os"
)

func validateReadFile(*os.File) error {
	return errors.New("read-only inherited descriptors are unsupported on this platform")
}
