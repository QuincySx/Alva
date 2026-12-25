package projectfiles

import (
	"context"
	"strconv"

	"golang.org/x/sys/unix"
)

func (b *Browser) watchNative(ctx context.Context, dirs []string, single bool, notify func([]string)) error {
	fd, err := unix.InotifyInit1(unix.IN_CLOEXEC | unix.IN_NONBLOCK)
	if err != nil {
		return err
	}
	defer unix.Close(fd)
	names := map[int]string{}
	mask := uint32(unix.IN_MOVE_SELF | unix.IN_DELETE_SELF | unix.IN_ATTRIB)
	if single {
		mask |= unix.IN_CLOSE_WRITE | unix.IN_MODIFY
	} else {
		mask |= unix.IN_ONLYDIR | unix.IN_CREATE | unix.IN_DELETE | unix.IN_MOVED_FROM | unix.IN_MOVED_TO
	}
	flags := unix.O_PATH | unix.O_NOFOLLOW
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
		id, err := unix.InotifyAddWatch(fd, "/proc/self/fd/"+strconv.FormatUint(uint64(f.Fd()), 10), mask)
		ok := err == nil && b.registeredPath(f, dir)
		f.Close()
		if !ok {
			return ErrChanged
		}
		names[id] = dir
	}
	if len(names) == 0 {
		return ErrChanged
	}
	buf := make([]byte, 64<<10)
	return watchBatches(ctx, func(dirty map[string]bool) error {
		for range 8 {
			n, err := unix.Read(fd, buf)
			if err == unix.EAGAIN || err == unix.EINTR {
				return nil
			}
			if err != nil {
				return err
			}
			if n == 0 {
				return ErrChanged
			}
			if err := collectInotify(buf[:n], names, dirty, unix.IN_Q_OVERFLOW, unix.IN_IGNORED|unix.IN_DELETE_SELF|unix.IN_MOVE_SELF); err != nil {
				return err
			}
		}
		return nil
	}, notify)
}
