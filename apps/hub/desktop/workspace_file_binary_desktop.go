// INPUT: Explicitly loaded project bytes, parsed projectfiles fields and MyGo virtual tables.
// OUTPUT: A read-only byte viewer with hexadecimal offsets, byte values, printable ASCII and known format fields.
// POS: [L7 Hub UI] Renders the active revision's loaded ranges and caches view state with the file.
//go:build desktop

package hubdesktop

import (
	"encoding/hex"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const workspaceBinaryMaxLineBytes = 16

type workspaceBinaryPreview struct {
	inspection     projectfiles.BinaryInspection
	showStructure  bool
	hexRowBytes    int
	selectedHexRow int
	selectedOffset int64
	jumpOffset     int64
	jumpAlign      ui.Align
	hex, fields    ui.ListState
}

func (r *workspaceResourcesState) workspaceFileBinaryLabel(tab *hub.WorkspaceTab) string {
	body := r.page.Body
	if body.Title == "" || !body.Binary || r.problem != "" || r.filePages[tab.ID].directBinary {
		return ""
	}
	if !r.raw {
		return "查看二进制"
	}
	if workspaceFileIsImage(body) {
		return "返回图片"
	}
	switch workspaceFileMediaFormat(body) {
	case workspaceFileMediaAudio, workspaceFileMediaVideo:
		return "返回媒体"
	}
	return "关闭二进制查看"
}

// buildWorkspaceFileBinary reports whether a byte viewer is available for
// paging. A classification read never opens that viewer by itself.
func (p *NativePage) buildWorkspaceFileBinary(c *ui.Context, tab *hub.WorkspaceTab) bool {
	r := &p.resources
	if r.metadata {
		buildWorkspaceResourceVerification(c, tab, r.page.Body)
	}
	if !r.raw {
		kit.EmptyState(c, kit.EmptyStateProps{Icon: icon.File, Title: "二进制文件", Key: "file-binary"}).Label("Binary resource")
		ui.Spacer(c).Grow(1)
		return false
	}
	preview := r.filePages[tab.ID].binary
	if preview == nil {
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取文件字节…", Key: "binary-loading"}).Grow(1)
		return false
	}
	preview.build(c, r.page.Body)
	return true
}

func (v *workspaceBinaryPreview) build(c *ui.Context, body product.WorkspaceResourceBody) {
	if len(body.Data) == 0 {
		kit.EmptyState(c, kit.EmptyStateProps{Title: "文件为空", Key: "binary-empty"}).Grow(1)
		return
	}
	if v.showStructure && len(v.inspection.Fields) > 0 {
		v.buildFields(c)
		return
	}
	v.buildHex(c, body)
}

func (v *workspaceBinaryPreview) buildHex(c *ui.Context, body product.WorkspaceResourceBody) {
	// MyGo reports the prior frame's width. Reflow only when the new layout
	// crosses a byte-column breakpoint, including after showing the tree.
	viewport := ui.Column(c.Key("binary-hex-viewport")).FillWidth().MinWidth(0).Grow(1).MinHeight(0)
	monoWidth, _ := c.MeasureText(0, ui.Span{Text: "00000000", Font: workspaceCodeFont, Size: theme.FontSizeCaption})
	charWidth := monoWidth / 8
	const cellPadding = 24 // MyGo's cell padding and the scrollbar
	chooseRowBytes := func(width float32) int {
		for _, n := range []int{workspaceBinaryMaxLineBytes, 8} {
			if width >= charWidth*float32(8+(3*n-1)+n)+3*cellPadding {
				return n
			}
		}
		return 4
	}
	rowBytes := chooseRowBytes(viewport.Bounds().W)
	columns := []ui.TableColumn{
		{Title: "偏移量", Width: monoWidth + cellPadding, Fixed: true},
		{Title: "十六进制", Width: charWidth*float32(3*rowBytes-1) + cellPadding, Fixed: true},
		{Title: "ASCII", Width: max(56, charWidth*float32(rowBytes)+cellPadding), Fixed: true},
	}
	viewport.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
		if chooseRowBytes(bounds.W) != rowBytes {
			c.AnimationFrame()
		}
	}).Children(func() {
		v.buildHexRows(c, body, columns, rowBytes)
	})
}

func (v *workspaceBinaryPreview) buildHexRows(c *ui.Context, body product.WorkspaceResourceBody, columns []ui.TableColumn, rowBytes int) {
	previousChoice := v.selectedHexRow
	v.hex.RowHeight = 22
	v.hex.Selected = &v.selectedHexRow
	choice := -1
	if v.selectedOffset >= body.Offset {
		choice = int(v.selectedOffset-body.Offset) / rowBytes
	}
	v.hex.Choose(choice)
	if v.jumpOffset >= body.Offset {
		v.hex.ScrollTo(int(v.jumpOffset-body.Offset)/rowBytes, v.jumpAlign)
		v.jumpOffset = -1
	} else if v.hexRowBytes != 0 && v.hexRowBytes != rowBytes {
		first, last := v.hex.Visible()
		if previousChoice >= first && previousChoice <= last && choice >= 0 {
			v.hex.ScrollTo(choice, ui.Center)
		} else {
			v.hex.ScrollTo(first*v.hexRowBytes/rowBytes, ui.Start)
		}
	}
	v.hexRowBytes = rowBytes
	rows := (len(body.Data) + rowBytes - 1) / rowBytes
	ui.Table(c.Key("binary-hex"), &v.hex, columns, rows, func(row, column int) {
		start := row * rowBytes
		data := body.Data[start:min(len(body.Data), start+rowBytes)]
		var value string
		switch column {
		case 0:
			value = fmt.Sprintf("%08X", body.Offset+int64(start))
		case 1:
			var buf [workspaceBinaryMaxLineBytes*3 - 1]byte
			for i := range data {
				if i > 0 {
					buf[i*3-1] = ' '
				}
				hex.Encode(buf[i*3:i*3+2], data[i:i+1])
			}
			value = string(buf[:len(data)*3-1])
		case 2:
			var buf [workspaceBinaryMaxLineBytes]byte
			for i, b := range data {
				if b < 0x20 || b > 0x7e {
					b = '.'
				}
				buf[i] = b
			}
			value = string(buf[:len(data)])
		}
		ui.Text(c, value).Font(workspaceCodeFont).FontSize(theme.FontSizeCaption).SingleLine().Selectable()
	}).Label("Actual resource bytes").FillWidth().MinWidth(0).Grow(1).MinHeight(0).KeepScrollbars(true)
	if v.selectedHexRow != choice {
		v.selectedOffset = -1
		if v.selectedHexRow >= 0 {
			v.selectedOffset = body.Offset + int64(v.selectedHexRow*rowBytes)
		}
	}
}

func (v *workspaceBinaryPreview) buildFields(c *ui.Context) {
	columns := []ui.TableColumn{
		{Title: "字段", Width: 144, Fixed: true},
		{Title: "偏移量", Width: 90, Fixed: true},
		{Title: "字节数", Width: 72, Fixed: true},
		{Title: "值", MinWidth: 126, Fixed: true},
	}
	ui.Table(c.Key("binary-fields"), &v.fields, columns, len(v.inspection.Fields), func(row, column int) {
		field := v.inspection.Fields[row]
		switch column {
		case 0:
			kit.Button(c, field.Name, kit.ButtonProps{Kind: kit.Ghost, Key: "field-jump", OnClick: func() {
				v.selectedOffset = int64(field.Offset)
				v.jumpOffset, v.jumpAlign = v.selectedOffset, ui.Center
				v.showStructure = false
			}}).MinWidth(0).Tooltip("在十六进制中定位 " + field.Name)
		case 1:
			ui.Text(c, fmt.Sprintf("%08X", field.Offset)).Font(workspaceCodeFont).FontSize(theme.FontSizeCaption).SingleLine().Selectable()
		case 2:
			ui.Text(c, fmt.Sprint(field.Size)).Font(workspaceCodeFont).FontSize(theme.FontSizeCaption).SingleLine()
		case 3:
			ui.Text(c, field.Value).FontSize(theme.FontSizeBody).Selectable()
		}
	}).Label("Binary format fields").FillWidth().MinWidth(0).Grow(1).MinHeight(0).KeepScrollbars(true)
}
