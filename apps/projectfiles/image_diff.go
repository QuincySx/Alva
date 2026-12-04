// INPUT: Two bounded, literal raster revisions or an absent side of a Git change.
// OUTPUT: Aspect-preserving before, after and change-mask images with source-pixel counts.
// POS: Compares original visual pixels before shrinking the view, preserving one-pixel edits.
package projectfiles

import (
	"context"
	"errors"
	"image"
	"image/color"
	"image/draw"
)

type RasterComparison struct {
	Before, After, Mask   *image.RGBA
	BeforeSize, AfterSize image.Point
	Changed               int
}

func CompareRasters(ctx context.Context, before, after []byte) (RasterComparison, error) {
	var result RasterComparison
	if before == nil && after == nil {
		return result, errors.New("no image revisions")
	}
	select {
	case imagePreviewSlot <- struct{}{}:
		defer func() { <-imagePreviewSlot }()
	case <-ctx.Done():
		return result, ctx.Err()
	}
	var frames [2]image.RGBA64Image
	var sizes [2]image.Rectangle
	for i, data := range [][]byte{before, after} {
		if data == nil {
			continue
		}
		source, canvas, err := readRaster(ctx, data)
		if err != nil {
			return result, err
		}
		sizes[i] = canvas
		raster, ok := source.(image.RGBA64Image)
		if !ok {
			full := image.NewRGBA64(canvas)
			draw.Draw(full, canvas, source, image.Point{}, draw.Src)
			raster = full
		}
		frames[i] = raster
		if i == 0 {
			result.Before = scaleRaster(source, canvas)
			result.BeforeSize = canvas.Size()
		} else {
			result.After = scaleRaster(source, canvas)
			result.AfterSize = canvas.Size()
		}
	}
	canvas := sizes[0].Union(sizes[1])
	w, h := canvas.Dx(), canvas.Dy()
	edge := max(w, h, maxImagePreviewEdge)
	mask := image.NewRGBA(image.Rect(0, 0, max(1, w*maxImagePreviewEdge/edge), max(1, h*maxImagePreviewEdge/edge)))
	result.Mask = mask
	// A muted version of the source provides orientation behind the change mask.
	for y := 0; y < mask.Bounds().Dy(); y++ {
		for x := 0; x < mask.Bounds().Dx(); x++ {
			pt := image.Pt(x*w/mask.Bounds().Dx(), y*h/mask.Bounds().Dy())
			var base color.RGBA64
			if pt.In(sizes[1]) {
				base = frames[1].RGBA64At(pt.X, pt.Y)
			} else if pt.In(sizes[0]) {
				base = frames[0].RGBA64At(pt.X, pt.Y)
			}
			gray := uint8(155 + uint32(color.Gray16Model.Convert(base).(color.Gray16).Y)*85/65535)
			mask.SetRGBA(x, y, color.RGBA{R: gray, G: gray, B: gray, A: 255})
		}
	}
	for y := 0; y < h; y++ {
		if err := ctx.Err(); err != nil {
			return RasterComparison{}, err
		}
		left, right := sizes[0].Dx(), sizes[1].Dx()
		if y >= sizes[0].Dy() {
			left = 0
		}
		if y >= sizes[1].Dy() {
			right = 0
		}
		for x := 0; x < max(left, right); x++ {
			if x < left && x < right && frames[0].RGBA64At(x, y) == frames[1].RGBA64At(x, y) {
				continue
			}
			result.Changed++
			mask.SetRGBA(x*mask.Bounds().Dx()/w, y*mask.Bounds().Dy()/h, color.RGBA{R: 229, G: 65, B: 49, A: 255})
		}
	}
	return result, nil
}
