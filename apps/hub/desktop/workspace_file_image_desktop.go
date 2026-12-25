//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"io/fs"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceFileImage struct {
	source hub.WorkspaceFileSource
	bitmap *ui.Bitmap
}

func (i workspaceFileImage) matches(source *hub.WorkspaceFileSource) bool {
	return i.bitmap != nil && source != nil && i.source == *source
}

func workspaceFileIsImage(body product.WorkspaceResourceBody) bool {
	return body.Binary && projectfiles.IsPreviewImage(body.Title, body.MediaType)
}

func (p *NativePage) readWorkspaceFilePicture(ctx context.Context, session string, location hub.WorkspaceTab, cached workspaceFileImage) (workspaceFileImage, string, error) {
	if cached.matches(location.File) {
		return cached, "", nil
	}
	image, err := p.api().ReadWorkspaceFileImage(ctx, session, workspacePreviewSelection(location.File))
	switch {
	case ctx.Err() != nil:
		return workspaceFileImage{}, "", ctx.Err()
	case errors.Is(err, product.ErrWorkspaceReferenceChanged), errors.Is(err, fs.ErrNotExist):
		return workspaceFileImage{}, "", err
	case errors.Is(err, projectfiles.ErrImagePreviewLimit):
		return workspaceFileImage{}, "图片大小超出预览限制。", nil
	case err != nil:
		return workspaceFileImage{}, workspaceResourceProblem(err, "图片读取失败："), nil
	default:
		return workspaceFileImage{source: *location.File, bitmap: ui.NewBitmap(image)}, "", nil
	}
}

func (p *NativePage) buildWorkspaceFileImage(c *ui.Context, tab *hub.WorkspaceTab) {
	r := &p.resources
	r.code = nil
	if r.metadata {
		buildWorkspaceResourceVerification(c, tab, r.page.Body)
	}
	if r.fileMedia.key.kind == workspaceFileMediaGIF && r.fileMedia.video != nil {
		p.buildWorkspaceFileMedia(c, tab)
		return
	}
	if r.fileMedia.key.kind == workspaceFileMediaGIF && r.fileMedia.problem != "" && r.fileImage.bitmap != nil {
		kit.Text(c, r.fileMedia.problem, kit.TextProps{Key: "gif-preview-status", Role: kit.RoleCaption, Tone: kit.ToneSecondary}).
			Padding(theme.Space1, theme.Space3)
	}
	read := r.filePages[tab.ID]
	switch {
	case r.fileImage.matches(read.source):
		ui.Column(c.Key("file-image-body")).FillWidth().Grow(1).MinHeight(0).Padding(theme.Space3).Children(func() {
			ui.Image(c.Key("file-image"), r.fileImage.bitmap).Label("Project image preview").Description(r.page.Body.Title).Fill().Fit(ui.Contain)
		})
	case read.imageProblem != "":
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法预览图片", Description: read.imageProblem, Key: "file-image-error"}).Grow(1)
	default:
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取图片…", Key: "file-image-loading"}).Grow(1)
	}
}

// A value snapshot can cross to the reader without sharing mutable LRU
// state. Only the UI thread promotes successful previews.
type workspaceImageCache [4]workspaceFileImage

func (c workspaceImageCache) lookup(src *hub.WorkspaceFileSource) workspaceFileImage {
	for _, pic := range c {
		if pic.matches(src) {
			return pic
		}
	}
	return workspaceFileImage{}
}
func (c *workspaceImageCache) remember(pic workspaceFileImage) {
	const maxPixels = 6 << 20
	var next workspaceImageCache
	used, n := 0, 0
	add := func(img workspaceFileImage) {
		if img.bitmap == nil || n == len(next) {
			return
		}
		w, h := img.bitmap.Size()
		pixels := int(w) * int(h)
		if pixels <= 0 || pixels > maxPixels-used {
			return
		}
		next[n] = img
		used += pixels
		n++
	}
	add(pic)
	for _, img := range c {
		if img.source.WorkspaceID == pic.source.WorkspaceID && img.source.BranchID == pic.source.BranchID && img.source.Path != pic.source.Path {
			add(img)
		}
	}
	*c = next
}
