//go:build unix

package artideck

import (
	"os"
	"syscall"
)

func lockDeckFile(absRoot string) (func(), error) {
	deck, _, err := openDeckRoot(absRoot, true)
	if err != nil {
		return nil, err
	}
	defer deck.Close()
	f, err := deck.OpenFile(".lock", os.O_CREATE|os.O_RDWR, 0o644)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		_ = f.Close()
		return nil, err
	}
	return func() {
		_ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		_ = f.Close()
	}, nil
}
