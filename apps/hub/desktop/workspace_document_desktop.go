// INPUT: The active resource's pinned revision, native document renderer and MyGo controls.
// OUTPUT: A cancellable, paginated PDF reader in the project file panel.
// POS: [L7 Hub UI] Holds only the visible document and rejects late results after navigation.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"fmt"
	"image/png"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceDocumentView struct {
	source      hub.WorkspaceFileSource
	session     string
	cancel      context.CancelFunc
	page, pages int
	bitmap      *ui.Bitmap
	problem     string
	zoomed      bool
}

func (p *NativePage) clearWorkspaceDocument() {
	if d := p.resources.document; d != nil && d.cancel != nil {
		d.cancel()
	}
	p.resources.document = nil
}

func (p *NativePage) workspaceDocument(x RightPreviewContext) (*workspaceDocumentView, bool) {
	if p.resources.loading {
		return nil, false
	}
	source := p.resources.filePages[x.Tab.ID].source
	if source == nil {
		return nil, false
	}
	if d := p.resources.document; d != nil && d.session == p.selected && d.source == *source {
		return d, false
	}
	p.clearWorkspaceDocument()
	d := &workspaceDocumentView{source: *source, session: p.selected}
	p.resources.document = d
	return d, true
}

func (p *NativePage) loadPDFPage(d *workspaceDocumentView, page int) {
	ctx, cancel := context.WithCancel(p.ctx)
	d.cancel = cancel
	d.problem = ""
	go func() {
		defer cancel()
		data, count, err := p.Service.ReadWorkspacePDFPage(ctx, d.session, workspacePreviewSelection(&d.source), page)
		var bitmap *ui.Bitmap
		if err == nil {
			img, decodeErr := png.Decode(bytes.NewReader(data))
			err = decodeErr
			if err == nil {
				bitmap = ui.NewBitmap(img)
			}
		}
		p.dispatch(func() {
			if p.resources.document != d {
				return
			}
			d.cancel = nil
			if err != nil {
				d.problem = workspaceResourceProblem(err, "无法预览 PDF：")
				return
			}
			d.bitmap, d.page, d.pages = bitmap, page, count
		})
	}()
}

func (p *NativePage) buildPDFPreview(c *ui.Context, x RightPreviewContext) (bool, bool) {
	d, fresh := p.workspaceDocument(x)
	if fresh {
		p.loadPDFPage(d, 1)
	}
	if d == nil {
		return true, false
	}
	ui.Column(c.Key("pdf-reader")).FillWidth().Grow(1).MinHeight(0).Padding(theme.Space2).Children(func() {
		if p.resources.metadata {
			buildWorkspaceResourceVerification(c, &x.Tab, x.Body)
		}
		if d.problem != "" {
			ui.Text(c, d.problem).Wrap()
		}
		if d.bitmap != nil {
			if d.zoomed {
				w, h := d.bitmap.Size()
				ui.ScrollBoth(c.Key(fmt.Sprintf("zoom-%d", d.page))).FillWidth().Grow(1).MinHeight(0).Children(func() {
					ui.Image(c.Key("pdf-page"), d.bitmap).Label("PDF 页面").Width(float32(w)).Height(float32(h)).Shrink(0)
				})
			} else {
				ui.Image(c.Key("pdf-page"), d.bitmap).Label("PDF 页面").FillWidth().Grow(1).MinHeight(0).Fit(ui.Contain)
			}
			ui.Row(c.Key("pdf-pages")).FillWidth().Justify(ui.Center).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
				kit.Button(c, "上一页", kit.ButtonProps{Kind: kit.Ghost, Disabled: d.cancel != nil || d.page <= 1, OnClick: func() { p.loadPDFPage(d, d.page-1) }})
				ui.Text(c, fmt.Sprintf("%d / %d", d.page, d.pages))
				kit.Button(c, "下一页", kit.ButtonProps{Kind: kit.Ghost, Disabled: d.cancel != nil || d.page >= d.pages, OnClick: func() { p.loadPDFPage(d, d.page+1) }})
				label := "放大"
				if d.zoomed {
					label = "适应页面"
				}
				kit.Button(c, label, kit.ButtonProps{Kind: kit.Ghost, OnClick: func() { d.zoomed = !d.zoomed }})
			})
		} else if d.cancel != nil {
			ui.Text(c, "正在读取 PDF…")
		}
	})
	return true, false
}
