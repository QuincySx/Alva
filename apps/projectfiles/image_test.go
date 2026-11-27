// INPUT: Real raster images, oversized headers and guarded temporary project files.
// OUTPUT: Checks for codec selection, thumbnail geometry, limits and read identity.
// POS: Tests the standalone read-only raster preview without a UI.
package projectfiles

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"image"
	"image/color"
	"image/draw"
	"image/gif"
	"image/jpeg"
	"image/png"
	"io"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"golang.org/x/image/bmp"
	"golang.org/x/image/tiff"
)

func TestIsPreviewImage(t *testing.T) {
	for _, test := range []struct {
		name, media string
		want        bool
	}{
		{"image.PNG", "", true},
		{"image", " IMAGE/JPEG ; charset=binary", true},
		{"image.TIFF", "application/octet-stream", true},
		{"image", "image/x-ms-bmp", true},
		{"image.svg", "image/png", false},
		{"image", "image/svg+xml", false},
		{"image.jpg", "text/plain", false},
		{"image.png", "image/avif", false},
		{"image.avif", "", false},
	} {
		if got := IsPreviewImage(test.name, test.media); got != test.want {
			t.Errorf("IsPreviewImage(%q, %q) = %v, want %v", test.name, test.media, got, test.want)
		}
	}
}

func TestBrowserReadImageDecodesRasterByContent(t *testing.T) {
	b := openReadFixture(t)
	source := image.NewRGBA(image.Rect(0, 0, 5, 3))
	draw.Draw(source, source.Bounds(), image.NewUniform(color.RGBA{213, 26, 72, 255}), image.Point{}, draw.Src)
	for _, test := range []struct {
		name, media string
		encode      func(io.Writer, image.Image) error
	}{
		{"extensionless", "image/png", png.Encode},
		{"mislabeled.png", "image/jpeg", func(w io.Writer, img image.Image) error { return jpeg.Encode(w, img, nil) }},
		{"gif", "image/gif", func(w io.Writer, img image.Image) error {
			return gif.Encode(w, image.NewPaletted(img.Bounds(), color.Palette{img.At(0, 0)}), nil)
		}},
		{"bmp", "image/bmp", bmp.Encode},
		{"tiff", "image/tiff", func(w io.Writer, img image.Image) error { return tiff.Encode(w, img, nil) }},
		{"webp", "image/webp", func(w io.Writer, _ image.Image) error {
			// A 5×3 solid RGB image encoded with cwebp -lossless.
			_, err := io.Copy(w, base64.NewDecoder(base64.StdEncoding, bytes.NewBufferString("UklGRh4AAABXRUJQVlA4TBEAAAAvBIAAAAdQjVYXqf+BiOh/AAA=")))
			return err
		}},
	} {
		t.Run(test.media, func(t *testing.T) {
			var data bytes.Buffer
			if err := test.encode(&data, source); err != nil {
				t.Fatal(err)
			}
			file := pinImagePreviewFixture(t, b, test.name, data.Bytes())
			page, err := b.ReadBytes(t.Context(), file, 0)
			if err != nil || !IsPreviewImage(file.Name, page.MediaType) || page.MediaType != test.media {
				t.Fatalf("file media type %q, err %v", page.MediaType, err)
			}
			preview, err := b.ReadImage(t.Context(), file)
			if err != nil || preview.Bounds() != source.Bounds() {
				t.Fatalf("preview = %v, err = %v", preview, err)
			}
			r, g, b, a := preview.At(2, 1).RGBA()
			if r>>8 < 200 || g>>8 > 40 || b>>8 > 90 || a != 65535 {
				t.Fatalf("preview color = %d,%d,%d,%d", r, g, b, a)
			}
		})
	}
}

func TestBrowserReadImageLargerThanBytePreview(t *testing.T) {
	b := openReadFixture(t)
	source := image.NewNRGBA(image.Rect(0, 0, 1600, 800))
	draw.Draw(source, source.Bounds(), image.NewUniform(color.NRGBA{220, 40, 60, 96}), image.Point{}, draw.Src)
	var data bytes.Buffer
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	if err := encoder.Encode(&data, source); err != nil || data.Len() <= FilePreviewBytes {
		t.Fatalf("expected >1 MiB PNG, got %d bytes and %v", data.Len(), err)
	}
	file := pinImagePreviewFixture(t, b, "large.png", data.Bytes())
	preview, err := b.ReadImage(t.Context(), file)
	if err != nil || preview.Bounds() != image.Rect(0, 0, 1024, 512) {
		t.Fatalf("large image preview: %T, %v", preview, err)
	}
	if _, _, _, alpha := preview.At(512, 256).RGBA(); alpha != 96*257 {
		t.Errorf("preview alpha = %d, want %d", alpha, 96*257)
	}
	if _, err := b.ReadBytes(t.Context(), file, FilePreviewBytes); err == nil {
		t.Fatal("byte preview exceeded its independent 1 MiB limit")
	}
}

func TestBrowserReadImageFirstGIFFrameKeepsCanvas(t *testing.T) {
	b := openReadFixture(t)
	palette := color.Palette{color.RGBA{255, 0, 0, 255}, color.RGBA{0, 255, 0, 255}}
	first := image.NewPaletted(image.Rect(1, 1, 3, 3), palette)
	second := image.NewPaletted(image.Rect(0, 0, 4, 4), palette)
	second.SetColorIndex(0, 0, 1)
	var data bytes.Buffer
	if err := gif.EncodeAll(&data, &gif.GIF{
		Image: []*image.Paletted{first, second}, Delay: []int{10, 10},
		Config: image.Config{ColorModel: palette, Width: 4, Height: 4},
	}); err != nil {
		t.Fatal(err)
	}
	file := pinImagePreviewFixture(t, b, "animated.gif", data.Bytes())
	preview, err := b.ReadImage(t.Context(), file)
	if err != nil || preview.Bounds() != image.Rect(0, 0, 4, 4) {
		t.Fatalf("GIF preview: %T, %v", preview, err)
	}
	if _, _, _, alpha := preview.At(0, 0).RGBA(); alpha != 0 {
		t.Errorf("outside first frame has alpha %d", alpha)
	}
	if red, _, _, a := preview.At(1, 1).RGBA(); red != 65535 || a != 65535 {
		t.Errorf("first frame was not composited at its offset")
	}
}

func TestBrowserReadImageRejectsOversizedInvalidAndStaleSources(t *testing.T) {
	b := openReadFixture(t)
	var data bytes.Buffer
	if err := bmp.Encode(&data, image.NewRGBA(image.Rect(0, 0, 4, 4))); err != nil {
		t.Fatal(err)
	}
	for _, dimensions := range []image.Point{{X: 8193, Y: 4}, {X: 5000, Y: 4000}} {
		binary.LittleEndian.PutUint32(data.Bytes()[18:22], uint32(dimensions.X))
		binary.LittleEndian.PutUint32(data.Bytes()[22:26], uint32(dimensions.Y))
		file := pinImagePreviewFixture(t, b, "oversized.bmp", data.Bytes())
		if img, err := b.ReadImage(t.Context(), file); img != nil || !errors.Is(err, ErrImagePreviewLimit) {
			t.Fatalf("oversized dimensions %v: %T, %v", dimensions, img, err)
		}
	}
	file := pinImagePreviewFixture(t, b, "too-large.png", nil)
	if err := os.Truncate(filepath.Join(b.directory, file.Path), maxImageSourceBytes+1); err != nil {
		t.Fatal(err)
	}
	if img, err := b.ReadImage(t.Context(), file); img != nil || !errors.Is(err, ErrChanged) {
		t.Fatalf("stale pin: %T, %v", img, err)
	}
	file, err := b.Pin(t.Context(), file.Path)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := b.ReadImage(t.Context(), file); img != nil || !errors.Is(err, ErrImagePreviewLimit) {
		t.Fatalf("oversized bytes: %T, %v", img, err)
	}
	file = pinImagePreviewFixture(t, b, "text.png", []byte("not a raster image"))
	if img, err := b.ReadImage(t.Context(), file); img != nil || err == nil {
		t.Fatalf("invalid source: %T, %v", img, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if img, err := b.ReadImage(ctx, file); img != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled request: %T, %v", img, err)
	}
}

func TestBrowserReadImageRevalidatesAfterDecode(t *testing.T) {
	b := openReadFixture(t)
	var data bytes.Buffer
	if err := png.Encode(&data, image.NewRGBA(image.Rect(0, 0, 1, 1))); err != nil {
		t.Fatal(err)
	}
	file := pinImagePreviewFixture(t, b, "preview.png", data.Bytes())
	checks := 0
	guard := b.guard
	var err error
	b.guard, err = security.NewGuard(b.directory, nil, security.PathResolverFunc(func(ctx context.Context, name string, access abi.Access) (string, error) {
		checks++
		if checks == 2 {
			stamp := time.Unix(1_700_000_000, 0)
			if err := os.Chtimes(filepath.Join(b.directory, file.Path), stamp, stamp); err != nil {
				return "", err
			}
		}
		return guard.CheckPath(ctx, name, access)
	}), nil)
	if err != nil {
		t.Fatal(err)
	}
	if img, err := b.ReadImage(t.Context(), file); img != nil || !errors.Is(err, ErrChanged) || checks != 2 {
		t.Fatalf("source changed before final guard check: %T, %v (%d checks)", img, err, checks)
	}
}

func pinImagePreviewFixture(t *testing.T, b *Browser, name string, data []byte) File {
	t.Helper()
	if err := os.WriteFile(filepath.Join(b.directory, name), data, 0600); err != nil {
		t.Fatal(err)
	}
	file, err := b.Pin(t.Context(), name)
	if err != nil {
		t.Fatal(err)
	}
	return file
}
