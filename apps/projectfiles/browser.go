package projectfiles

import (
	"os"
)

// Browser observes one explicitly opened project. Its caller closes it after
// all file operations finish.
type Browser struct {
	directory string
	guard     PathGuard
	root      *os.Root
}

// Open pins the caller's canonical project directory and creates its guard.
func Open(directory string) (*Browser, error) {
	root, err := openPinnedRoot(directory)
	if err != nil {
		return nil, err
	}
	return &Browser{directory: directory, guard: newRootPathGuard(directory, root), root: root}, nil
}

// Close releases the owned root filesystem handle.
func (b *Browser) Close() error {
	return b.root.Close()
}
