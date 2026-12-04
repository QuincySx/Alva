// INPUT: A guarded file pin, caller context and fixed Go raster image decoders.
// OUTPUT: Bounded static image previews and filename or media type recognition.
// POS: Read-only image presentation for the standalone project file browser.
package projectfiles

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"net/http"
	"path/filepath"
	"strings"

	"golang.org/x/image/bmp"
	"golang.org/x/image/draw"
	"golang.org/x/image/tiff"
	"golang.org/x/image/webp"
)

const (
	maxImageSourceBytes  = 20 << 20
	maxImageSourceEdge   = 8192
	maxImageSourcePixels = 16_000_000
	maxImagePreviewEdge  = 1024
)

// ErrImagePreviewLimit reports that an image exceeds the preview input budget.
var ErrImagePreviewLimit = errors.New("image exceeds preview budget")

// Keep the encoded snapshot and decoder work buffers of one preview in flight.
var imagePreviewSlot = make(chan struct{}, 1)

// IsPreviewImage identifies candidates for the static raster preview. A
// specific media type takes precedence over the extension.
func IsPreviewImage(name, mediaType string) bool {
	media, _, _ := strings.Cut(mediaType, ";")
	media = strings.ToLower(strings.TrimSpace(media))
	ext := strings.ToLower(filepath.Ext(name))
	if ext == ".svg" || ext == ".svgz" {
		return false
	}
	switch media {
	case "image/png", "image/x-png", "image/jpeg", "image/pjpeg", "image/gif", "image/webp",
		"image/bmp", "image/x-bmp", "image/x-ms-bmp", "image/tiff", "image/x-tiff":
		return true
	case "", "application/octet-stream":
		switch ext {
		case ".png", ".jpeg", ".jpg", ".gif", ".webp", ".bmp", ".tiff", ".tif":
			return true
		}
	}
	return false
}

// ReadImage returns a static, aspect-preserving preview of a pinned raster
// image within 1024 pixels per edge. It chooses the decoder by file content.
func (b *Browser) ReadImage(ctx context.Context, file File) (image.Image, error) {
	select {
	case imagePreviewSlot <- struct{}{}:
		defer func() { <-imagePreviewSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	var preview image.Image
	err := b.withPinnedSource(ctx, file, func(source io.Reader, size int64) error {
		if size > maxImageSourceBytes {
			return fmt.Errorf("%w: encoded image exceeds 20 MiB", ErrImagePreviewLimit)
		}
		data, err := readPreviewSnapshot(source, size, nil)
		if err != nil {
			return err
		}
		preview, err = decodeImagePreview(ctx, data)
		return err
	})
	if err != nil {
		return nil, err
	}
	return preview, nil
}

// DetectFileMediaType identifies a local file from its bounded prefix, including media containers.
func DetectFileMediaType(data []byte) string {
	if bytes.HasPrefix(data, []byte("II\x2a\x00")) || bytes.HasPrefix(data, []byte("MM\x00\x2a")) {
		return "image/tiff"
	}
	if media := detectMediaHeader(data, -1); media != "" {
		return string(media)
	}
	return http.DetectContentType(data)
}

type rasterImageDecoder struct {
	config func(io.Reader) (image.Config, error)
	decode func(io.Reader) (image.Image, error)
}

var rasterImageDecoders = map[string]rasterImageDecoder{
	"image/png":  {png.DecodeConfig, png.Decode},
	"image/jpeg": {jpeg.DecodeConfig, jpeg.Decode},
	"image/gif":  {gif.DecodeConfig, gif.Decode},
	"image/webp": {webp.DecodeConfig, webp.Decode},
	"image/bmp":  {bmp.DecodeConfig, bmp.Decode},
	"image/tiff": {tiff.DecodeConfig, tiff.Decode},
}

// DecodeImagePreview decodes an already committed image with the same input,
// dimension and preview budgets as a pinned project file.
func DecodeImagePreview(ctx context.Context, data []byte) (image.Image, error) {
	if len(data) > maxImageSourceBytes {
		return nil, ErrImagePreviewLimit
	}
	select {
	case imagePreviewSlot <- struct{}{}:
		defer func() { <-imagePreviewSlot }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	return decodeImagePreview(ctx, data)
}

func decodeImagePreview(ctx context.Context, data []byte) (image.Image, error) {
	source, canvas, err := readRaster(ctx, data)
	if err != nil {
		return nil, err
	}
	return scaleRaster(source, canvas), nil
}

func readRaster(ctx context.Context, data []byte) (image.Image, image.Rectangle, error) {
	if len(data) > maxImageSourceBytes {
		return nil, image.Rectangle{}, ErrImagePreviewLimit
	}
	mediaType := DetectFileMediaType(data)
	decoder, ok := rasterImageDecoders[mediaType]
	if !ok {
		return nil, image.Rectangle{}, errors.New("unsupported image preview format")
	}
	config, err := decoder.config(previewReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return nil, image.Rectangle{}, fmt.Errorf("read image header: %w", err)
	}
	w, h := config.Width, config.Height
	if w < 1 || h < 1 {
		return nil, image.Rectangle{}, errors.New("invalid image dimensions")
	}
	if w > maxImageSourceEdge || h > maxImageSourceEdge || w*h > maxImageSourcePixels {
		return nil, image.Rectangle{}, fmt.Errorf("%w: source exceeds 8192 pixels per edge or 16 megapixels", ErrImagePreviewLimit)
	}
	source, err := decoder.decode(previewReader{ctx, bytes.NewReader(data)})
	if err != nil {
		return nil, image.Rectangle{}, fmt.Errorf("decode image preview: %w", err)
	}
	if err := ctx.Err(); err != nil {
		return nil, image.Rectangle{}, err
	}
	canvas := image.Rect(0, 0, w, h)
	frame := source.Bounds()
	// A GIF's first frame may occupy a subrectangle of the logical screen.
	if frame.Empty() || !frame.In(canvas) || mediaType != "image/gif" && frame != canvas {
		return nil, image.Rectangle{}, errors.New("decoded image dimensions differ from checked header")
	}
	return source, canvas, nil
}

func scaleRaster(source image.Image, canvas image.Rectangle) *image.RGBA {
	w, h := canvas.Dx(), canvas.Dy()
	frame := source.Bounds()
	edge := max(w, h)
	if edge > maxImagePreviewEdge {
		w = max(1, w*maxImagePreviewEdge/edge)
		h = max(1, h*maxImagePreviewEdge/edge)
	}
	preview := image.NewRGBA(image.Rect(0, 0, w, h))
	frameRect := image.Rect(
		frame.Min.X*w/canvas.Dx(), frame.Min.Y*h/canvas.Dy(),
		(frame.Max.X*w+canvas.Dx()-1)/canvas.Dx(), (frame.Max.Y*h+canvas.Dy()-1)/canvas.Dy(),
	)
	draw.ApproxBiLinear.Scale(preview, frameRect, source, frame, draw.Src, nil)
	return preview
}
