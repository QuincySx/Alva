package cliutil

import (
	"errors"
	"flag"
)

func FlagError(err error) error {
	if errors.Is(err, flag.ErrHelp) {
		return nil
	}
	return err
}
