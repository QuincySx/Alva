// INPUT: Explicit API key flags, borrowed stdin, granted Unix descriptor or private file, cancellation and byte limit
// OUTPUT: APIKeySource validates and reads a single selected credential
// POS: Command startup helper for credentials without discovery, persistence or product dependencies
package cliutil

import (
	"context"
	"errors"
	"io"
	"os"
	"runtime"

	"github.com/QuincySx/Alva/platform/system/secretinput"
)

type APIKeySource struct {
	Stdin bool
	FD    int
	File  string
}

func (s APIKeySource) Validate() error {
	if s.File != "" && (s.Stdin || s.FD != 0) || s.Stdin && s.FD != 0 {
		return errors.New("choose one explicit API key source")
	}
	if s.FD != 0 {
		if runtime.GOOS == "windows" {
			return errors.New("Unix api-key-fd is unsupported on Windows; use explicit --api-key-file")
		}
		if s.FD < 3 || s.FD > 10 {
			return errors.New("explicit API key fd must be 3..10")
		}
	}
	return nil
}

// Read leaves whitespace handling to the command. It closes the explicitly
// granted descriptor or opened file, while stdin stays with its owner.
func (s APIKeySource) Read(ctx context.Context, stdin io.Reader, limit int) (string, error) {
	if err := s.Validate(); err != nil {
		return "", err
	}
	var file *os.File
	switch {
	case s.File != "":
		var err error
		file, err = secretinput.OpenPrivateFile(s.File)
		if err != nil {
			return "", errors.New("explicit private API key file unavailable")
		}
	case s.FD != 0:
		file = os.NewFile(uintptr(s.FD), "explicit-api-key")
		if file == nil {
			return "", errors.New("key descriptor unavailable")
		}
	case !s.Stdin:
		return "", nil
	}
	if file != nil {
		defer file.Close()
		stdin = file
	}
	data, err := secretinput.Read(ctx, stdin, limit)
	return string(data), err
}
