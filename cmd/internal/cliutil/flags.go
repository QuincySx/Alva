// INPUT: Standard flag parsing result
// OUTPUT: FlagError maps a printed help request to successful completion
// POS: Shared command exit behavior after a flag set stops parsing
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
