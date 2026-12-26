//go:build !unix

package product

import (
	"context"
	"io/fs"
	"os"
	"os/exec"
	"time"
)

func acquireGenerationSharedLock(string) (*os.File, error) { return nil, nil }
func releaseGenerationSharedLock(*os.File)                 {}
func holdGenerationExclusiveLock(context.Context, string) (*os.File, error) {
	return nil, nil
}
func drainGenerationExclusiveLock(context.Context, string) error {
	return nil
}
func isHardlinked(fs.FileInfo) bool { return false }

// PreparePluginCommand configures clean shutdown bounds for plugin children.
func PreparePluginCommand(cmd *exec.Cmd) {
	if cmd == nil {
		return
	}
	cmd.WaitDelay = 500 * time.Millisecond
}
