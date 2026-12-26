// Package projectguard pins a canonical project directory with the SDK
// security guard and host workspace handle for product-layer callers.
package projectguard

import (
	"errors"
	"os"
	"path/filepath"

	"github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
)

// Open pins the explicitly supplied canonical directory. The caller closes both
// the workspace and the root when it finishes its reads.
func Open(directory string) (*workspace.Workspace, *security.Guard, *os.Root, error) {
	canonical, err := filepath.EvalSymlinks(directory)
	if err != nil || canonical != directory {
		return nil, nil, nil, errors.New("saved workspace must remain a canonical real directory")
	}
	observed, err := os.Lstat(directory)
	if err != nil {
		return nil, nil, nil, err
	}
	w, err := workspace.OpenWorkspace(directory)
	if err != nil {
		return nil, nil, nil, err
	}
	guard, err := security.NewGuard(directory, nil, w, nil)
	if err != nil {
		w.Close()
		return nil, nil, nil, err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		w.Close()
		return nil, nil, nil, err
	}
	pinned, err := root.Stat(".")
	if err != nil || !os.SameFile(observed, pinned) {
		return nil, nil, nil, errors.Join(errors.New("project directory changed while opening"), err, root.Close(), w.Close())
	}
	return w, guard, root, nil
}
