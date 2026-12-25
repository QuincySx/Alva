package projectfiles

import (
	"context"
	"os"
	"time"
)

// WatchLimit bounds descriptors even on platforms with a descriptor per directory.
// Native events are hints. The caller keeps reconciling revisions independently.
const WatchLimit = 192

// Watch observes only validated directories. Return signals lost coverage.
// The callback runs serially and must not block. All handles close before return.
func (b *Browser) Watch(ctx context.Context, dirs []string, notify func([]string)) error {
	if len(dirs) > WatchLimit {
		return ErrChanged
	}
	valid := make([]string, 0, len(dirs))
	for _, dir := range dirs {
		if _, err := b.DirectoryRevision(ctx, dir); err == nil {
			valid = append(valid, dir)
		} else {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return ErrChanged
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(valid) == 0 {
		return ErrChanged
	}
	return b.watchNative(ctx, valid, false, notify)
}

// WatchFile observes the active regular file, including writes that leave the
// parent directory unchanged. Revalidate the pin on each hint and resubscribe
// on replacement. Events do not carry file contents or grant read access.
func (b *Browser) WatchFile(ctx context.Context, relative string, notify func()) error {
	pin, err := b.Pin(ctx, relative)
	if err != nil {
		return err
	}
	if pin.Path != relative {
		return ErrChanged
	}
	return b.watchNative(ctx, []string{relative}, true, func([]string) { notify() })
}

// Deliver at most one batch per interval, even under a continuous event storm.
func watchBatches(ctx context.Context, read func(map[string]bool) error, notify func([]string)) error {
	tick := time.NewTicker(120 * time.Millisecond)
	defer tick.Stop()
	dirty := map[string]bool{}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-tick.C:
			if err := read(dirty); err != nil {
				return err
			}
			if len(dirty) > 0 {
				batch := make([]string, 0, len(dirty))
				for dir := range dirty {
					batch = append(batch, dir)
				}
				clear(dirty)
				notify(batch)
			}
		}
	}
}

// os.Root resolves internal symlinks even with O_NOFOLLOW. Check both the
// descriptor and the path after opening, including every parent component.
func (b *Browser) watchFile(ctx context.Context, name string, flags int, single bool) (*os.File, error) {
	before, e := b.root.Lstat(name)
	if e != nil || (single && !before.Mode().IsRegular()) || (!single && !before.IsDir()) {
		return nil, ErrChanged
	}
	f, e := b.root.OpenFile(name, flags, 0)
	if e != nil {
		return nil, ErrChanged
	}
	st, e := f.Stat()
	if e == nil && os.SameFile(before, st) {
		if single {
			e = b.checkFilePath(ctx, name)
		} else {
			_, e = b.DirectoryRevision(ctx, name)
		}
		if e == nil {
			after, err := b.root.Lstat(name)
			if err == nil && os.SameFile(st, after) && st.Mode().Type() == after.Mode().Type() {
				return f, nil
			}
		}
	}
	f.Close()
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	return nil, ErrChanged
}

// Registration is descriptor-based. A rename before registration produces no hint.
func (b *Browser) registeredPath(f *os.File, name string) bool {
	st, err := f.Stat()
	if err != nil {
		return false
	}
	current, err := b.root.Lstat(name)
	return err == nil && os.SameFile(st, current)
}
