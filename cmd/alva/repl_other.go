//go:build !darwin && !linux && !windows

package main

import (
	"context"
	"errors"
	"os"
)

func readREPLFile(context.Context, *os.File) (string, error) {
	return "", errors.New("direct REPL file input unsupported on this platform")
}
