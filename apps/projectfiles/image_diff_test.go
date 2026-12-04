// INPUT: Transparent PNG revisions, asymmetric image sizes and a single changed source pixel.
// OUTPUT: Coverage for changes smaller than a display pixel, missing sides and size changes.
// POS: Verifies the read-only raster comparison independently of Git or any window.
package projectfiles

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"testing"
)

func TestCompareRastersTracksOriginalCoordinates(t *testing.T) {
	encode := func(img image.Image) []byte {
		var b bytes.Buffer
		if err := png.Encode(&b, img); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	img := image.NewRGBA(image.Rect(0, 0, 2048, 16))
	old := encode(img)
	img.SetRGBA(2047, 15, color.RGBA{R: 200, A: 255})
	next := encode(img)
	result, err := CompareRasters(t.Context(), old, next)
	if err != nil || result.Changed != 1 || result.Mask.Bounds().Dx() != 1024 || result.Mask.RGBAAt(1023, 7).R <= result.Mask.RGBAAt(1023, 7).G {
		t.Fatal(result, err)
	}
	for _, pair := range [][2][]byte{{nil, next}, {old, nil}} {
		result, err := CompareRasters(t.Context(), pair[0], pair[1])
		if err != nil || result.Changed != 2048*16 {
			t.Fatal(result, err)
		}
	}
	small := encode(image.NewRGBA(image.Rect(0, 0, 2, 18)))
	result, err = CompareRasters(t.Context(), old, small)
	if err != nil || result.Changed != (2048-2)*16+2*2 {
		t.Fatal(result, err)
	}
}
