package projectfiles

import (
	"context"
	"os"

	"golang.org/x/sys/unix"
)

// Watch directory vnodes or one explicitly selected file. A wide directory costs one descriptor regardless
// of the number of children. Never open a child to subscribe to its parent.
func (b *Browser) watchNative(ctx context.Context, dirs []string, single bool, notify func([]string)) error {
	q, err := unix.Kqueue()
	if err != nil {
		return err
	}
	unix.CloseOnExec(q)
	defer unix.Close(q)
	files := map[uint64]*os.File{}
	names := map[uint64]string{}
	defer func() {
		for _, f := range files {
			f.Close()
		}
	}()
	flags := unix.O_EVTONLY | unix.O_NOFOLLOW
	if !single {
		flags |= unix.O_DIRECTORY
	}
	for _, dir := range dirs {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, err := b.watchFile(ctx, dir, flags, single)
		if err != nil {
			return err
		}
		id := uint64(f.Fd())
		change := unix.Kevent_t{Ident: id, Filter: unix.EVFILT_VNODE, Flags: unix.EV_ADD | unix.EV_CLEAR, Fflags: unix.NOTE_WRITE | unix.NOTE_DELETE | unix.NOTE_RENAME | unix.NOTE_REVOKE | unix.NOTE_ATTRIB}
		if _, err = unix.Kevent(q, []unix.Kevent_t{change}, nil, nil); err != nil || !b.registeredPath(f, dir) {
			f.Close()
			return ErrChanged
		}
		files[id], names[id] = f, dir
	}
	if len(files) == 0 {
		return ErrChanged
	}
	events := make([]unix.Kevent_t, len(files))
	return watchBatches(ctx, func(dirty map[string]bool) error {
		n, err := unix.Kevent(q, nil, events, &unix.Timespec{})
		if err == unix.EINTR {
			return nil
		}
		if err != nil {
			return err
		}
		for _, e := range events[:n] {
			if e.Flags&unix.EV_ERROR != 0 || e.Fflags&(unix.NOTE_DELETE|unix.NOTE_RENAME|unix.NOTE_REVOKE) != 0 {
				return ErrChanged
			}
			name, ok := names[e.Ident]
			if !ok {
				return ErrChanged
			}
			dirty[name] = true
		}
		return nil
	}, notify)
}
