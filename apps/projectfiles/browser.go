// INPUT: An explicit canonical project directory and the shared read-only path guard.
// OUTPUT: A retained Browser with owned handles for project metadata and file reads.
// POS: Shared application file browsing, independent of Hub session and branch identity.
package projectfiles

import (
	"errors"
	"os"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
	"github.com/QuincySx/Alva/platform/host/workspace"
	"github.com/QuincySx/Alva/sdk/agent/security"
)

// Browser observes one explicitly opened project. Its caller closes it after
// all file operations finish.
type Browser struct {
	directory string
	guard     *security.Guard
	root      *os.Root
	workspace *workspace.Workspace
}

// Open pins the caller's canonical project directory and creates its guard.
func Open(directory string) (*Browser, error) {
	w, guard, root, err := projectpath.Open(directory)
	if err != nil {
		return nil, err
	}
	return &Browser{directory: directory, guard: guard, root: root, workspace: w}, nil
}

// Close releases both owned filesystem handles.
func (b *Browser) Close() error {
	return errors.Join(b.root.Close(), b.workspace.Close())
}
