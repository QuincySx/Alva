//go:build desktop && !unix

package main

import (
	"errors"
	"os"
)

func lockDesktop(path string) (*os.File, error) {
	return nil, errors.New("Hub hosting requires Unix domain sockets")
}
