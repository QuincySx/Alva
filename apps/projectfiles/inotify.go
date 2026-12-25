package projectfiles

import (
	"bytes"
	"encoding/binary"
)

// Linux inotify_event has four native-endian 32-bit fields before the padded name.
const inotifyHeader = 16

func nextInotifyEvent(p []byte) (wd int, mask uint32, name, rest []byte, err error) {
	if len(p) < inotifyHeader {
		err = ErrChanged
		return
	}
	end := uint64(inotifyHeader) + uint64(binary.NativeEndian.Uint32(p[12:]))
	if end > uint64(len(p)) {
		err = ErrChanged
		return
	}
	return int(int32(binary.NativeEndian.Uint32(p))), binary.NativeEndian.Uint32(p[4:]), bytes.TrimRight(p[inotifyHeader:end], "\x00"), p[end:], nil
}

func collectInotify(p []byte, names map[int]string, dirty map[string]bool, overflow, lost uint32) error {
	for len(p) > 0 {
		wd, mask, _, rest, err := nextInotifyEvent(p)
		if err != nil || mask&overflow != 0 {
			return ErrChanged
		}
		if name, ok := names[wd]; ok {
			if mask&lost != 0 {
				return ErrChanged
			}
			dirty[name] = true
		}
		p = rest
	}
	return nil
}
