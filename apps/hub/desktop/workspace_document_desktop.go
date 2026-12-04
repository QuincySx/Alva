// INPUT: The active resource's pinned revision, native document renderer and MyGo controls.
// OUTPUT: A cancellable, paginated PDF reader in the project file panel.
// POS: [L7 Hub UI] Holds only the visible document and rejects late results after navigation.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"fmt"
	"github.com/QuincySx/Alva/platform/system/document"
	"image/png"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceDocumentView struct {
	sheets                 []document.Worksheet
	sheet, rowPage         int
	cellAddress, cellValue string
	source                 hub.WorkspaceFileSource
	session                string
	cancel                 context.CancelFunc
	page, pages            int
	bitmap                 *ui.Bitmap
	problem                string
	zoomed                 bool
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

func (p *NativePage) buildExcelPreview(c *ui.Context, x RightPreviewContext) (bool, bool) {
	d, fresh := p.workspaceDocument(x)
	if d == nil {
		return true, false
	}
	if fresh {
		ctx, cancel := context.WithCancel(p.ctx)
		d.cancel = cancel
		go func() {
			defer cancel()
			sheets, err := p.Service.ReadWorkspaceWorkbook(ctx, d.session, workspacePreviewSelection(&d.source))
			p.dispatch(func() {
				if p.resources.document != d {
					return
				}
				d.cancel = nil
				if err != nil {
					d.problem = workspaceResourceProblem(err, "无法预览 Excel：")
					return
				}
				d.sheets = sheets
			})
		}()
	}
	if p.resources.metadata {
		buildWorkspaceResourceVerification(c, &x.Tab, x.Body)
	}
	if d.cancel != nil {
		ui.Text(c, "正在读取工作簿…")
		return true, false
	}
	if d.problem != "" {
		ui.Text(c, d.problem).Wrap()
		return true, false
	}
	if len(d.sheets) == 0 {
		return true, false
	}
	sheet := d.sheets[d.sheet]
	const rowsPerPage = 24
	pages := max(1, (len(sheet.Rows)+rowsPerPage-1)/rowsPerPage)
	ui.Row(c.Key("sheet-navigation")).FillWidth().AlignItems(ui.Center).Gap(theme.Space1).Children(func() {
		opts := make([]kit.Option[int], len(d.sheets))
		for i, s := range d.sheets {
			opts[i] = kit.Option[int]{Value: i, Label: s.Name}
		}
		kit.Select(c, &d.sheet, opts, kit.SelectProps{Key: "sheet", Label: "选择工作表"}).Grow(1).MinWidth(0).OnChange(func() { d.rowPage = 0; d.cellAddress = ""; d.cellValue = "" })
		kit.Button(c, "上一页", kit.ButtonProps{Kind: kit.Ghost, Disabled: d.rowPage == 0, OnClick: func() { d.rowPage-- }})
		ui.Text(c, fmt.Sprintf("%d / %d", d.rowPage+1, pages))
		kit.Button(c, "下一页", kit.ButtonProps{Kind: kit.Ghost, Disabled: d.rowPage+1 >= pages, OnClick: func() { d.rowPage++ }})
	})
	if d.cellAddress != "" {
		ui.Text(c, d.cellAddress+"  "+d.cellValue).MaxHeight(64).Selectable().Wrap()
	}
	if sheet.Limited {
		ui.Text(c, "仅显示部分单元格").TextColor(c.Theme().TextMuted)
	}
	if len(sheet.Rows) == 0 {
		ui.Text(c, "空工作表")
		return true, false
	}
	ui.ScrollBoth(c.Key(fmt.Sprintf("grid-%d-%d", d.sheet, d.rowPage))).Label("工作表内容").Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).Role(ui.RoleTable).Children(func() {
			ui.Row(c).Role(ui.RoleRow).Background(c.Theme().Surface).Children(func() {
				ui.Spacer(c).Width(44)
				for i := 0; i < sheet.Columns; i++ {
					ui.Text(c, excelColumn(i)).Width(112).Role(ui.RoleColumnHeader).Padding(4)
				}
			})
			start := d.rowPage * rowsPerPage
			for r := start; r < min(start+rowsPerPage, len(sheet.Rows)); r++ {
				ui.Row(c.Key(r)).Role(ui.RoleRow).Children(func() {
					ui.Text(c, fmt.Sprint(r+1)).Width(44).Padding(4).TextColor(c.Theme().TextMuted)
					for col := 0; col < sheet.Columns; col++ {
						val := ""
						if col < len(sheet.Rows[r]) {
							val = sheet.Rows[r][col]
						}
						addr := fmt.Sprintf("%s%d", excelColumn(col), r+1)
						ui.Text(c.Key(col), val).Role(ui.RoleCell).Label(strings.TrimSpace(addr + " " + val)).Width(112).Height(26).Padding(4).SingleLine().Ellipsis("…").Tooltip(val).Focusable().OnClick(func() { d.cellAddress, d.cellValue = addr, val })
					}
				})
			}
		})
	})
	return true, false
}

func excelColumn(index int) string {
	label := ""
	for i := index + 1; i > 0; i = (i - 1) / 26 {
		label = string(rune('A'+(i-1)%26)) + label
	}
	return label
}
