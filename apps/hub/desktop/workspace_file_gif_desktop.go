// INPUT: The pinned local GIF's bytes and its preview cancellation context.
// OUTPUT: A bounded GIF frame-envelope check before MyGo allocates decoded frames.
// POS: [L7 Hub UI] Bounds animation memory while leaving GIF decoding to MyGo.
//go:build desktop

package hubdesktop

import (
	"context"
	"encoding/binary"
	"errors"
)

const (
	workspaceGIFScreenPixels = 4 << 20
	workspaceGIFFramePixels  = 24 << 20
	workspaceGIFFrames       = 256
)

func checkWorkspaceGIF(ctx context.Context, data []byte) (int, error) {
	malformed := errors.New("GIF 数据不完整或格式无效")
	limit := errors.New("GIF 尺寸或帧数超出预览限制")
	if len(data) < 13 || (string(data[:6]) != "GIF87a" && string(data[:6]) != "GIF89a") {
		return 0, malformed
	}
	w, h := workspaceGIFSize(data[6:10])
	if w == 0 || h == 0 || int64(w)*int64(h) > workspaceGIFScreenPixels {
		return 0, limit
	}
	at := 13 + workspaceGIFPalette(data[10])
	frames, pixels := 0, int64(0)
	for at < len(data) {
		if err := ctx.Err(); err != nil {
			return 0, err
		}
		switch data[at] {
		case 0x3b:
			if frames > 0 {
				return frames, nil
			}
			return 0, malformed
		case 0x21:
			at += 2 // extension marker and label
		case 0x2c:
			if len(data)-at < 10 {
				return 0, malformed
			}
			x, y := workspaceGIFSize(data[at+1 : at+5])
			width, height := workspaceGIFSize(data[at+5 : at+9])
			if width == 0 || height == 0 || x+width > w || y+height > h {
				return 0, malformed
			}
			frames++
			pixels += int64(width) * int64(height)
			if frames > workspaceGIFFrames || pixels > workspaceGIFFramePixels {
				return 0, limit
			}
			at += 10 + workspaceGIFPalette(data[at+9]) + 1 // plus LZW code width
		default:
			return 0, malformed
		}
		for {
			if at >= len(data) {
				return 0, malformed
			}
			n := int(data[at])
			at++
			if n == 0 {
				break
			}
			at += n
		}
	}
	return 0, malformed
}

func workspaceGIFSize(b []byte) (int, int) {
	return int(binary.LittleEndian.Uint16(b)), int(binary.LittleEndian.Uint16(b[2:]))
}

func workspaceGIFPalette(packed byte) int {
	if packed&0x80 == 0 {
		return 0
	}
	return 3 * (2 << (packed & 7))
}
