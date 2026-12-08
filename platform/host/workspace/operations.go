package workspace

import (
	"context"
	"errors"
	"io"
	"os"

	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// ErrTarget marks an operation refused because of what the target is (symlink,
// directory, non-regular or oversized file): a model-correctable condition, not
// a host fault.
var ErrTarget = security.ErrTarget

type targetError string

func (err targetError) Error() string    { return string(err) }
func (targetError) Is(target error) bool { return target == ErrTarget }

var ErrDirectoryUnavailable = errors.New("directory is unavailable")

type DirectoryEntry struct {
	Name      string `json:"name"`
	Directory bool   `json:"directory"`
	Symlink   bool   `json:"symlink"`
	Bytes     *int64 `json:"bytes,omitempty"`
}

type DirectoryListing struct {
	Entries        []DirectoryEntry `json:"entries"`
	Truncated      bool             `json:"truncated"`
	ContentsOpened bool             `json:"contents_opened"`
}

func (w *Workspace) authorize(ctx context.Context, path string, access abi.Access, guard *security.Guard) (string, error) {
	if guard == nil {
		return "", errors.New("filesystem operation requires security guard")
	}
	return guard.CheckPath(ctx, path, access)
}

func (w *Workspace) ReadFile(ctx context.Context, path string, guard *security.Guard) ([]byte, error) {
	absolute, err := w.authorize(ctx, path, abi.AccessRead, guard)
	if err != nil {
		return nil, err
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return nil, os.ErrClosed
	}
	root, relative, err := w.locate(absolute, abi.AccessRead)
	if err != nil {
		return nil, err
	}
	return readFile(ctx, root.root, relative)
}

func (w *Workspace) ListDirectory(ctx context.Context, path string, guard *security.Guard) (DirectoryListing, error) {
	absolute, err := w.authorize(ctx, path, abi.AccessRead, guard)
	if err != nil {
		return DirectoryListing{}, err
	}
	w.mu.RLock()
	defer w.mu.RUnlock()
	if w.closed {
		return DirectoryListing{}, os.ErrClosed
	}
	root, relative, err := w.locate(absolute, abi.AccessRead)
	if err != nil {
		return DirectoryListing{}, err
	}
	f, err := root.root.Open(relative)
	if err != nil {
		return DirectoryListing{}, errors.Join(ErrDirectoryUnavailable, err)
	}
	defer f.Close()
	entries, err := f.ReadDir(257)
	if err != nil && !errors.Is(err, io.EOF) {
		return DirectoryListing{}, err
	}
	result := DirectoryListing{Truncated: len(entries) > 256}
	if result.Truncated {
		entries = entries[:256]
	}
	for _, entry := range entries {
		if err := ctx.Err(); err != nil {
			return DirectoryListing{}, err
		}
		item := DirectoryEntry{Name: entry.Name(), Directory: entry.IsDir(), Symlink: entry.Type()&os.ModeSymlink != 0}
		if entry.Type().IsRegular() && !(security.SensitivePathFilter{}).IsSensitive(entry.Name()) {
			// ReadDir on a file opened via os.Root supplies no-follow entry metadata.
			info, err := entry.Info()
			if err != nil && !errors.Is(err, os.ErrNotExist) && !errors.Is(err, os.ErrPermission) {
				return DirectoryListing{}, err
			}
			if err == nil && info.Mode().IsRegular() {
				size := info.Size()
				item.Bytes = &size
			}
		}
		result.Entries = append(result.Entries, item)
	}
	return result, nil
}

// Update keeps the current read, caller transformation and atomic replacement
// serialized with this Workspace's other operations. The callback may persist a
// backup before returning new bytes; any callback error prevents the write.
// The callback must not call another method on the same Workspace. This is not
// an OS compare-and-swap against noncooperating external filesystem writers.
func (w *Workspace) Update(ctx context.Context, path string, guard *security.Guard, transform func(previous []byte, exists bool) ([]byte, error)) error {
	if transform == nil {
		return errors.New("filesystem update requires transformation")
	}
	absolute, err := w.authorize(ctx, path, abi.AccessWrite, guard)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.closed {
		return os.ErrClosed
	}
	root, relative, err := w.locate(absolute, abi.AccessWrite)
	if err != nil {
		return err
	}
	parent, name, err := pinParent(root.root, relative)
	if err != nil {
		return err
	}
	defer parent.Close()
	previous, before, err := readPinned(ctx, parent, name)
	exists := true
	if errors.Is(err, os.ErrNotExist) {
		exists = false
		before = nil
		previous = nil
		err = nil
	}
	if err != nil {
		return err
	}
	data, err := transform(previous, exists)
	if err != nil {
		return err
	}
	if len(data) > maxFileBytes {
		return errors.New("filesystem update exceeds 20 MiB")
	}
	return atomicWrite(ctx, parent, name, data, before)
}
