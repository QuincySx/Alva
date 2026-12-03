// INPUT: A pinned media file, its guarded snapshot and standalone container headers.
// OUTPUT: ReadMedia, IsPreviewMedia and the media preview byte limit error.
// POS: Admits bounded local playback inputs without opening links or starting players.
package projectfiles

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"math/bits"
	"path/filepath"
	"strings"
)

// MaxMediaPreviewBytes bounds one local playback snapshot.
const MaxMediaPreviewBytes = 128 << 20

// ErrMediaPreviewLimit reports that the complete file exceeds its playback budget.
var ErrMediaPreviewLimit = errors.New("media exceeds playback preview budget")

type mediaKind string

const (
	mediaGIF  mediaKind = "image/gif"
	mediaWAV  mediaKind = "audio/wav"
	mediaAVI  mediaKind = "video/x-msvideo"
	mediaMP4  mediaKind = "video/mp4"
	mediaMOV  mediaKind = "video/quicktime"
	mediaM4A  mediaKind = "audio/mp4"
	mediaWebM mediaKind = "video/webm"
	mediaOgg  mediaKind = "application/ogg"
	mediaFLAC mediaKind = "audio/flac"
	mediaMP3  mediaKind = "audio/mpeg"
	mediaAAC  mediaKind = "audio/aac"
)

// IsPreviewMedia identifies filename or content-type candidates for local
// playback. ReadMedia verifies the content of the actual pinned file.
func IsPreviewMedia(name, mediaType string) bool {
	media, _, _ := strings.Cut(mediaType, ";")
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".m3u" || ext == ".m3u8" || ext == ".pls" || ext == ".url" {
		return false
	}
	switch mediaKind(strings.ToLower(strings.TrimSpace(media))) {
	case mediaGIF, mediaWAV, mediaAVI, mediaMP4, mediaMOV, mediaM4A, mediaWebM, mediaOgg, mediaFLAC, mediaMP3, mediaAAC,
		"audio/wave", "audio/x-wav", "video/avi", "audio/x-m4a", "audio/mp4a-latm", "video/x-m4v", "audio/webm", "audio/ogg", "video/ogg", "audio/x-flac", "audio/aacp", "audio/x-aac":
		return true
	case "", "application/octet-stream":
		switch ext {
		case ".gif", ".wav", ".avi", ".mp4", ".m4v", ".mov", ".m4a", ".webm", ".ogg", ".oga", ".ogv", ".opus", ".flac", ".mp3", ".aac":
			return true
		}
	}
	return false
}

// ReadMedia returns the complete verified snapshot for local playback. The
// general media limit is 128 MiB. GIF retains the 20 MiB image input limit.
func (b *Browser) ReadMedia(ctx context.Context, file File) ([]byte, error) {
	var snapshot []byte
	err := b.withPinnedSource(ctx, file, func(source io.Reader, size int64) error {
		if size > MaxMediaPreviewBytes {
			return fmt.Errorf("%w: encoded media exceeds 128 MiB", ErrMediaPreviewLimit)
		}
		head := make([]byte, min(size, FilePageBytes))
		if err := readPreviewBytes(source, head); err != nil {
			return err
		}
		kind := detectMediaHeader(head, size)
		if kind == "" {
			return errors.New("unsupported or invalid local media header")
		}
		if kind == mediaGIF && size > maxImageSourceBytes {
			return fmt.Errorf("%w: encoded GIF exceeds 20 MiB", ErrMediaPreviewLimit)
		}
		data, err := readPreviewSnapshot(source, size, head)
		if err != nil {
			return err
		}
		if err := verifyLocalMedia(ctx, kind, data); err != nil {
			return err
		}
		snapshot = data
		return nil
	})
	if err != nil {
		return nil, err
	}
	return snapshot, nil
}

// ValidateVideoPreview admits only bounded, self-contained local videos before
// a captured attachment is handed to a native player.
func ValidateVideoPreview(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) > MaxMediaPreviewBytes {
		return ErrMediaPreviewLimit
	}
	switch detectMediaHeader(data[:min(len(data), FilePageBytes)], int64(len(data))) {
	case mediaMP4, mediaMOV:
		return verifyLocalMovie(ctx, data)
	case mediaAVI, mediaWebM, mediaOgg:
		return nil
	default:
		return errors.New("unsupported local video container")
	}
}

// ValidateAudioPreview checks a complete captured audio file before local playback.
func ValidateAudioPreview(ctx context.Context, data []byte) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(data) > MaxMediaPreviewBytes {
		return ErrMediaPreviewLimit
	}
	kind := detectMediaHeader(data[:min(len(data), FilePageBytes)], int64(len(data)))
	switch kind {
	case mediaM4A, mediaWAV, mediaMP3, mediaAAC, mediaFLAC, mediaOgg, mediaWebM:
		return verifyLocalMedia(ctx, kind, data)
	default:
		return errors.New("unsupported local audio container")
	}
}

func verifyLocalMedia(ctx context.Context, kind mediaKind, data []byte) error {
	switch kind {
	case mediaMP4, mediaMOV, mediaM4A:
		return verifyLocalMovie(ctx, data)
	case mediaMP3:
		at := mpegAudioOffset(data)
		if at < 0 || !isMPEGFrame(data[at:]) {
			return errors.New("media has no MPEG audio frame")
		}
	}
	return nil
}

func verifyLocalMovie(ctx context.Context, data []byte) error {
	if !isLocalMovie(ctx, data) {
		return errors.New("movie requires local sample data and self-contained data references")
	}
	return nil
}

// detectMediaHeader recognizes an admitted container from a bounded prefix.
// A negative total indicates that the actual resource length is unavailable.
func detectMediaHeader(data []byte, total int64) mediaKind {
	switch {
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		if inspectGIF(data).Format != "" {
			return mediaGIF
		}
	case bytes.HasPrefix(data, []byte("RIFF")):
		if len(data) < 12 {
			break
		}
		declared := int64(binary.LittleEndian.Uint32(data[4:8]))
		if declared < 4 || total >= 0 && declared+8 > total {
			break
		}
		switch string(data[8:12]) {
		case "WAVE":
			return mediaWAV
		case "AVI ":
			return mediaAVI
		}
	case len(data) >= 16 && string(data[4:8]) == "ftyp":
		return movieBrand(data)
	case bytes.HasPrefix(data, []byte("\x1a\x45\xdf\xa3")):
		if hasWebMType(data[4:]) {
			return mediaWebM
		}
	case bytes.HasPrefix(data, []byte("OggS")):
		if hasOggHeader(data) {
			return mediaOgg
		}
	case bytes.HasPrefix(data, []byte("fLaC")):
		if len(data) >= 42 && data[4]&0x7f == 0 && bytes.Equal(data[5:8], []byte{0, 0, 34}) {
			return mediaFLAC
		}
	case bytes.HasPrefix(data, []byte("ID3")):
		at := mpegAudioOffset(data)
		if at >= 0 && (total < 0 || int64(at)+4 <= total) && (at > len(data)-4 || isMPEGFrame(data[at:])) {
			return mediaMP3
		}
	case isMPEGFrame(data):
		return mediaMP3
	case isADTSFrame(data):
		return mediaAAC
	}
	return ""
}

func mpegAudioOffset(data []byte) int {
	if !bytes.HasPrefix(data, []byte("ID3")) {
		return 0
	}
	if len(data) < 10 || data[3] < 2 || data[3] > 4 || data[4] == 0xff ||
		(data[6]|data[7]|data[8]|data[9])&0x80 != 0 {
		return -1
	}
	size := int(data[6])<<21 | int(data[7])<<14 | int(data[8])<<7 | int(data[9])
	if data[3] == 4 && data[5]&0x10 != 0 {
		size += 10
	}
	return 10 + size
}

func isMPEGFrame(data []byte) bool {
	return len(data) >= 4 && data[0] == 0xff && data[1]&0xe0 == 0xe0 && data[1]&0x18 != 0x08 &&
		data[1]&0x06 != 0 && data[2]&0xf0 != 0xf0 && data[2]&0x0c != 0x0c
}

func isADTSFrame(data []byte) bool {
	if len(data) < 7 || data[0] != 0xff || data[1]&0xf6 != 0xf0 || data[2]&0x3c >= 0x34 {
		return false
	}
	frameLength := int(data[3]&3)<<11 | int(data[4])<<3 | int(data[5]>>5)
	headerLength := 7
	if data[1]&1 == 0 {
		headerLength += 2
	}
	return frameLength > headerLength && frameLength <= len(data)
}

func hasOggHeader(data []byte) bool {
	if len(data) < 28 || data[4] != 0 || data[5]&3 != 2 {
		return false
	}
	segments := int(data[26])
	if segments == 0 || len(data) < 27+segments {
		return false
	}
	end := 27 + segments
	for _, size := range data[27:end] {
		end += int(size)
	}
	return end > 27+segments && end <= len(data)
}

func hasWebMType(data []byte) bool {
	size, width := ebmlSize(data)
	if width == 0 || size > uint64(len(data)-width) {
		return false
	}
	for data := data[width : width+int(size)]; len(data) > 0; {
		idWidth := bits.LeadingZeros8(data[0]) + 1
		if idWidth > 4 || idWidth >= len(data) {
			return false
		}
		length, width := ebmlSize(data[idWidth:])
		start := idWidth + width
		if width == 0 || length > uint64(len(data)-start) {
			return false
		}
		end := start + int(length)
		if idWidth == 2 && data[0] == 0x42 && data[1] == 0x82 {
			return string(data[start:end]) == "webm"
		}
		data = data[end:]
	}
	return false
}

func ebmlSize(data []byte) (uint64, int) {
	if len(data) == 0 || data[0] == 0 {
		return 0, 0
	}
	width := bits.LeadingZeros8(data[0]) + 1
	if width > len(data) {
		return 0, 0
	}
	value := uint64(data[0] & (0xff >> width))
	for _, b := range data[1:width] {
		value = value<<8 | uint64(b)
	}
	if value == (1<<(width*7))-1 {
		return 0, 0
	}
	return value, width
}
