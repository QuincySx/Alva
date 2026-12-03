// INPUT: Scoped composer file receipts, verified product file pages, bounded image decoders and MyGo controls.
// OUTPUT: Local image thumbnails and a dismissible original-resolution draft preview.
// POS: [L7 Hub UI] The active draft owns visual state independently of model attachment delivery.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"image"
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/platform/system/media"
	"github.com/egoist/mygo/ui"
	"golang.org/x/image/draw"
)

type composerPicture struct {
	title         string
	thumb         *ui.Bitmap
	width, height int
	problem       string
}

type composerPictureState struct {
	scope       hub.ComposerDraftScope
	entries     map[product.ComposerFileSelection]*composerPicture
	reading     *composerPicture
	cancel      context.CancelFunc
	open        product.ComposerFileSelection
	tiles       [][]*ui.Bitmap
	actual      bool
	fullProblem string
}

func (s *composerPictureState) close() {
	s.open = product.ComposerFileSelection{}
	s.tiles, s.actual, s.fullProblem = nil, false, ""
}

func (p *NativePage) syncComposerPictures() {
	s := &p.composerPictures
	scope := p.workspaceComposerDraftScope()
	if s.scope != scope {
		if s.cancel != nil {
			s.cancel()
		}
		*s = composerPictureState{scope: scope}
	}
	files := p.composerFiles[p.selected]
	for key, e := range s.entries {
		if !slices.Contains(files, key) {
			if s.reading == e && s.cancel != nil {
				s.cancel()
			}
			delete(s.entries, key)
			if s.open == key {
				s.close()
			}
		}
	}
	number := 0
	for _, sel := range files {
		f, ok := p.composerFileRecords[sel.ID]
		if !ok || (f.MediaType != "image/png" && f.MediaType != "image/jpeg") {
			continue
		}
		number++
		if s.entries == nil {
			s.entries = make(map[product.ComposerFileSelection]*composerPicture)
		}
		e := s.entries[sel]
		if e == nil {
			e = &composerPicture{}
			s.entries[sel] = e
		}
		e.title = f.Name
		if f.Name == "pasted-image.png" {
			e.title = fmt.Sprintf("截图 %d", number)
		}
	}
	if s.reading != nil {
		return
	}
	if e := s.entries[s.open]; e != nil && s.tiles == nil && s.fullProblem == "" {
		p.loadComposerPicture(s.open, e, true)
		return
	}
	for _, sel := range files {
		if e := s.entries[sel]; e != nil && e.thumb == nil && e.problem == "" {
			p.loadComposerPicture(sel, e, false)
			return
		}
	}
}

func (p *NativePage) loadComposerPicture(sel product.ComposerFileSelection, e *composerPicture, full bool) {
	finish := p.referenceOwner.begin()
	if finish == nil {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	p.composerPictures.reading, p.composerPictures.cancel = e, cancel
	file := p.composerFileRecords[sel.ID]
	go func() {
		defer finish()
		result, err := readComposerPicture(ctx, p.Service, sel, file, full)
		p.dispatch(func() {
			s := &p.composerPictures
			if s.reading != e {
				cancel()
				return
			}
			s.reading, s.cancel = nil, nil
			defer cancel()
			if ctx.Err() != nil || s.entries[sel] != e {
				return
			}
			if err != nil {
				if full {
					if s.open == sel {
						s.fullProblem = "无法预览这张图片"
					}
				} else {
					e.problem = "缩略图不可用"
				}
				return
			}
			e.thumb, e.width, e.height = result.thumb, result.width, result.height
			if full && s.open == sel {
				s.tiles = result.tiles
			}
		})
	}()
}

type composerPicturePixels struct {
	thumb         *ui.Bitmap
	width, height int
	tiles         [][]*ui.Bitmap
}

func readComposerPicture(ctx context.Context, svc *product.HubService, sel product.ComposerFileSelection, file hub.ComposerFile, full bool) (out composerPicturePixels, err error) {
	if file.Bytes < 1 || file.Bytes > media.MaxInput {
		return out, errors.New("image exceeds preview budget")
	}
	data := make([]byte, 0, int(file.Bytes))
	for int64(len(data)) < file.Bytes {
		offset := int64(len(data))
		page, err := svc.ReadComposerFile(ctx, sel, false, offset, hub.ComposerFileReadBytes)
		if err != nil {
			return out, err
		}
		if page.NextOffset <= offset || page.NextOffset > file.Bytes || page.NextOffset-offset != int64(len(page.Data)) {
			return out, hub.ErrComposerFileChanged
		}
		data = append(data, page.Data...)
	}
	probe, err := media.ProbeImage(ctx, data, file.MediaType)
	if err != nil {
		return out, err
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return out, err
	}
	if err = ctx.Err(); err != nil {
		return out, err
	}
	w, h := probe.Width, probe.Height
	if img.Bounds() != image.Rect(0, 0, w, h) {
		return out, hub.ErrComposerFileChanged
	}
	out.width, out.height = w, h
	// Crop the overview near the start of a very long screenshot. The dialog always uses the entire source.
	crop := img.Bounds()
	crop.Max.Y = min(h, w*2)
	crop.Max.X = min(w, h*3)
	longEdge := max(crop.Dx(), crop.Dy())
	thumbWidth := max(1, 176*crop.Dx()/longEdge)
	thumbHeight := max(1, 176*crop.Dy()/longEdge)
	thumb := image.NewRGBA(image.Rect(0, 0, thumbWidth, thumbHeight))
	draw.ApproxBiLinear.Scale(thumb, thumb.Bounds(), img, crop, draw.Src, nil)
	out.thumb = ui.NewBitmap(thumb)
	if !full {
		return out, nil
	}
	// Keep long screenshots within native texture limits in either orientation.
	const edge = 1024
	for y := 0; y < h; y += edge {
		var row []*ui.Bitmap
		for x := 0; x < w; x += edge {
			if err = ctx.Err(); err != nil {
				return out, err
			}
			tile := image.NewRGBA(image.Rect(0, 0, min(edge, w-x), min(edge, h-y)))
			draw.Draw(tile, tile.Bounds(), img, image.Pt(x, y), draw.Src)
			row = append(row, ui.NewBitmap(tile))
		}
		out.tiles = append(out.tiles, row)
	}
	return out, nil
}

func (p *NativePage) buildComposerPicture(c *ui.Context, sel product.ComposerFileSelection, file hub.ComposerFile) {
	s := &p.composerPictures
	e := s.entries[sel]
	hint := e.title
	if e.width > 0 {
		hint = fmt.Sprintf("%s · %d × %d", e.title, e.width, e.height)
	} else if e.problem != "" {
		hint = e.title + " · " + e.problem
	}
	thumb := c.Key("picture-" + file.ID)
	ui.Box(thumb).Size(88, 56).Shrink(0).Children(func() {
		preview := kit.IconButton(thumb, icon.Image, "预览"+e.title, kit.IconButtonProps{
			Key: "preview", Tooltip: hint, OnClick: func() {
				s.close()
				s.open = sel
			},
		}).Size(88, 56).Radius(8).Background(c.Theme().SurfaceHover)
		if e.thumb != nil {
			preview.Children(func() {
				ui.Image(thumb, e.thumb).Absolute().Top(0).Left(0).Fill().Background(c.Theme().SurfaceHover).Radius(8).Fit(ui.Cover)
			})
		}
		workspaceIconAction(thumb, "remove", "移除"+e.title, "x").Absolute().Right(1).Top(1).Size(23, 23).Padding(4).Radius(12).Background(c.Theme().Surface).Tooltip("移除" + e.title).Disabled(p.busy || p.inputBlocked()).OnClick(func() {
			p.consumeWorkspaceComposerFiles(p.selected, []product.ComposerFileSelection{sel})
			p.markWorkspaceDraftEdited()
		})
	})
}

func (p *NativePage) buildComposerPictureDialog(c *ui.Context) {
	s := &p.composerPictures
	e := s.entries[s.open]
	if e == nil {
		return
	}
	closeDialog := func() {
		s.close()
		p.durableDrafts.restoreSelection = true
		p.picker.editor.RequestFocus()
	}
	winW, winH := c.Size()
	const headerSpace = 2*theme.Space6 + theme.Space3 + 32
	panelWidth := min(float32(940), winW-2*theme.Space6)
	panelHeight := min(float32(760), winH-2*max(float32(theme.Space6), c.TitleBar().Height+theme.Space2))
	availableW := max(float32(1), panelWidth-2*theme.Space6-2)
	availableH := max(float32(1), panelHeight-headerSpace-2)
	scale := float32(1)
	if e.width > 0 && e.height > 0 && !s.actual {
		scale = min(1, availableW/float32(e.width), availableH/float32(e.height))
	}
	props := kit.DialogProps{
		Label:     "图片预览",
		Width:     min(panelWidth, max(360, float32(e.width)*scale+2*theme.Space6+2)),
		Height:    min(panelHeight, max(160, float32(e.height)*scale+headerSpace+2)),
		BodyKey:   fmt.Sprintf("%s-%t", s.open.ID, s.actual),
		OnDismiss: closeDialog,
	}
	props.Header = func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			ui.Text(c, e.title).Grow(1).MinWidth(0).SingleLine()
			if e.width > 0 {
				ui.Text(c, fmt.Sprintf("%d × %d", e.width, e.height)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
			}
			if float32(e.width) > availableW || float32(e.height) > availableH {
				label := "原始大小"
				if s.actual {
					label = "适合窗口"
				}
				kit.Button(c, label, kit.ButtonProps{Kind: kit.Ghost, Key: "image-size", OnClick: func() { s.actual = !s.actual }})
			}
			workspaceIconAction(c, "close-picture", "关闭图片预览", "x").OnClick(closeDialog)
		})
	}
	open := true
	kit.Dialog(c.Key("draft-image-preview"), &open, props, func() {
		if s.fullProblem != "" {
			ui.Text(c, s.fullProblem)
			return
		}
		if s.tiles == nil {
			ui.Text(c, "正在打开图片…")
			return
		}
		render := func() {
			ui.Column(c.Key("image-pixels")).Width(float32(e.width) * scale).Shrink(0).Gap(0).Children(func() {
				for i, row := range s.tiles {
					ui.Row(c.Key(fmt.Sprint(i))).Gap(0).Shrink(0).Children(func() {
						for j, tile := range row {
							w, h := tile.Size()
							ui.Image(c.Key(fmt.Sprint(j)), tile).Size(float32(w)*scale, float32(h)*scale).Shrink(0)
						}
					})
				}
			})
		}
		if float32(e.width)*scale > availableW {
			ui.ScrollHorizontal(c.Key("image-pan")).FillWidth().Children(render)
		} else {
			ui.Column(c.Key("image-center")).FillWidth().AlignItems(ui.Center).Children(render)
		}
	})
}
