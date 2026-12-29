package product

import (
	"context"
	"os"
	"path/filepath"
	"sync"
	"time"
)

// The desktop and its hosted Hub may open different snapshots. Serialize
// short read-modify-write operations, including independent local windows.
var modeWriteMu sync.Mutex

func updateModeFile(dir string, update func() error) error {
	modeWriteMu.Lock()
	defer modeWriteMu.Unlock()
	if err := os.MkdirAll(dir, 0700); err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 250*time.Millisecond)
	defer cancel()
	lock, err := holdExclusiveFileLock(ctx, filepath.Join(dir, ".write.lock"))
	if err != nil {
		return err
	}
	if lock != nil {
		defer lock.Close()
	}
	return update()
}

func writeModeFile(dir, name string, data []byte) error {
	f, err := os.CreateTemp(dir, ".mode-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		return err
	}
	return os.Rename(f.Name(), filepath.Join(dir, name))
}
