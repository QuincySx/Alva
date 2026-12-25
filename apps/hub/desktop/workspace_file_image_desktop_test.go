//go:build desktop

package hubdesktop

import (
	"bytes"
	"encoding/binary"
	"hash/crc32"
	"image"
	"image/color"
	"image/draw"
	"image/png"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func projectImageFixture(t *testing.T) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, 720, 360))
	draw.Draw(img, img.Bounds(), image.NewUniform(color.RGBA{R: 38, G: 112, B: 155, A: 255}), image.Point{}, draw.Src)
	draw.Draw(img, image.Rect(0, 262, 720, 360), image.NewUniform(color.RGBA{R: 19, G: 79, B: 112, A: 255}), image.Point{}, draw.Src)
	for y := 159; y < 282; y++ {
		dx := (y - 159) * 3 / 2
		draw.Draw(img, image.Rect(278-dx, y, 278+dx, y+1), image.NewUniform(color.RGBA{R: 254, G: 190, B: 88, A: 255}), image.Point{}, draw.Src)
	}
	var file bytes.Buffer
	if err := png.Encode(&file, img); err != nil {
		t.Fatal(err)
	}
	return file.Bytes()
}

func assertProjectImageAspect(t *testing.T, tester *ui.Tester) {
	t.Helper()
	box, found := tester.Find("Project image preview")
	if !found || box.W <= 0 || box.H <= 0 {
		t.Fatal("project image is missing", tester.Texts())
	}
	shot := tester.Image()
	var pixels image.Rectangle
	for y := int(box.Y); y < int(box.Y+box.H); y++ {
		for x := int(box.X); x < int(box.X+box.W); x++ {
			c := shot.RGBAAt(x, y)
			if c.B > 100 && int(c.B)-int(c.R) > 60 && int(c.G)-int(c.R) > 45 {
				pixels = pixels.Union(image.Rect(x, y, x+1, y+1))
			}
		}
	}
	if pixels.Dx() < 80 || pixels.Dy() < 40 || pixels.Dx() < pixels.Dy()*2-4 || pixels.Dx() > pixels.Dy()*2+4 {
		t.Fatal("image was not painted at its original aspect ratio", box, pixels)
	}
}

func TestWorkspaceFileImageFailuresAllowBytesAndRefresh(t *testing.T) {
	p, session := resourcePageFixture(t)
	const tooLarge = "large.png"
	valid := projectImageFixture(t)
	oversize := bytes.Clone(valid)
	binary.BigEndian.PutUint32(oversize[16:20], 8193)
	binary.BigEndian.PutUint32(oversize[29:33], crc32.ChecksumIEEE(oversize[12:29]))
	writeResourceFiles(t, session.Workspace, map[string]string{tooLarge: string(oversize), "broken.png": "bad PNG"})
	tester := resourceTester(p, 656, 640)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	for _, name := range []string{"broken.png", tooLarge} {
		connectionClick(t, tester, "Open resource "+name)
		settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.page.Body.Title == name })
		if !tester.HasText("无法预览图片") || tester.HasText("Project image preview") || name == tooLarge && !tester.HasText("图片大小超出预览限制") {
			t.Fatal("invalid or over-budget image lost its precise failure", name, tester.Texts())
		}
		connectionClick(t, tester, "查看二进制")
		settleResource(t, p, tester, func() bool { return !p.resources.loading && p.resources.raw })
		if !tester.HasText("Actual resource bytes") {
			t.Fatal("image failure prevented binary inspection", name, tester.Texts())
		}
		connectionClick(t, tester, "返回图片")
	}
	writeResourceFiles(t, session.Workspace, map[string]string{tooLarge: string(valid)})
	p.pollWorkspaceFile(time.Now().Add(2 * workspaceFileRefreshInterval))
	settleResource(t, p, tester, func() bool { return tester.HasText("Project image preview") })
	assertProjectImageAspect(t, tester)
	if p.resources.filePages[p.workspaceActiveFilePreview().ID].binary != nil {
		t.Fatal("the replaced image retained its previous revision's byte viewer")
	}

	// A surviving git-file tab can return to a real file after a deletion.
	branch := p.detail.Session.ActiveBranchID
	p.openWorkspaceResource(hub.WorkspaceTab{Kind: "git-file", BranchID: branch, URI: tooLarge, Title: tooLarge})
	settleResource(t, p, tester, func() bool {
		return !p.resources.loading && p.workspaceActiveResource().Kind == "git-file" && tester.HasText("Project image preview")
	})
}

func TestWorkspaceFileImageRevisitCache(t *testing.T) {
	p, s := resourcePageFixture(t)
	data := projectImageFixture(t)
	writeResourceFiles(t, s.Workspace, map[string]string{"a.png": string(data), "b.png": string(data)})
	tester := resourceTester(p, 960, 680)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 2 })
	show := func(name string) *ui.Bitmap {
		connectionClick(t, tester, "Open resource "+name)
		settleResource(t, p, tester, func() bool {
			return !p.resources.loading && p.resources.fileImage.source.Path == name && p.resources.fileImage.bitmap != nil
		})
		return p.resources.fileImage.bitmap
	}
	first := show("a.png")
	show("b.png")
	if show("a.png") != first {
		t.Fatal("decoded unchanged image twice")
	}
	show("b.png")
	writeResourceFiles(t, s.Workspace, map[string]string{"a.png": string(data) + " "})
	if show("a.png") == first {
		t.Fatal("reused another revision")
	}
}
