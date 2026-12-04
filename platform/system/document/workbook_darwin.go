// INPUT: Verified read-only workbook descriptor and the macOS Office Quick Look generator.
// OUTPUT: Worksheet names and formatted cell values from inert local preview tables.
// POS: [platform / OS primitive] Runs the system reader in an owned process and discards its private output.
//go:build darwin

package document

import (
	"archive/zip"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/platform/system/process"
	"golang.org/x/net/html"
)

var sheetAttachment = regexp.MustCompile(`^Attachment[0-9]+\.html$`)

const maxWorkbookCells = 65536

func (p *Processor) workbook(ctx context.Context, source *os.File, ext string) ([]Worksheet, error) {
	types := map[string]string{".xls": "com.microsoft.excel.xls", ".xlsx": "org.openxmlformats.spreadsheetml.sheet", ".xlsm": "org.openxmlformats.spreadsheetml.sheet.macroenabled"}
	uti := types[ext]
	if uti == "" {
		return nil, errors.New("不支持的工作簿格式")
	}
	if ext != ".xls" {
		info, err := source.Stat()
		if err != nil {
			return nil, err
		}
		archive, err := zip.NewReader(source, info.Size())
		if err != nil {
			return nil, errors.New("工作簿已加密或文件格式无效")
		}
		var total uint64
		for _, part := range archive.File {
			if part.UncompressedSize64 > 64<<20-total {
				return nil, errors.New("解压后工作簿超过 64 MiB")
			}
			total += part.UncompressedSize64
		}
	}
	dir, err := os.MkdirTemp("", "alva-sheet-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	cfg := process.Config{Command: "/usr/bin/qlmanage", Cwd: dir, Args: []string{"-p", "-c", uti, "-g", "/System/Library/QuickLook/Office.qlgenerator", "-o", dir, "/dev/fd/3"}, ReadFiles: []*os.File{source}}
	if _, _, err = p.runDocumentWorker(ctx, cfg, 64<<10); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(filepath.Join(dir, "3.qlpreview"))
	if err != nil {
		return nil, errors.New("无法读取工作簿，文件可能已损坏或受密码保护")
	}
	defer root.Close()
	budget := int64(24 << 20)
	read := func(name string) (*html.Node, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		f, err := root.Open(name)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		info, err := f.Stat()
		if err != nil {
			return nil, err
		}
		if !info.Mode().IsRegular() || info.Size() > min(budget, 8<<20) {
			return nil, errors.New("工作表超过预览大小上限")
		}
		budget -= info.Size()
		return html.Parse(io.LimitReader(f, info.Size()))
	}
	doc, err := read("Preview.html")
	if err != nil {
		return nil, err
	}
	remaining := maxWorkbookCells
	var sheets []Worksheet
	for node := range doc.Descendants() {
		if node.Data != "div" || !hasSheetClass(node, "TabViewItem") {
			continue
		}
		var name, link string
		for child := range node.Descendants() {
			if hasSheetClass(child, "TabHeader") {
				name = sheetNodeText(child)
			}
			if child.Data == "a" {
				link = sheetAttr(child, "href")
			}
		}
		if !sheetAttachment.MatchString(link) || len(sheets) >= 128 {
			return nil, errors.New("工作表目录无效或超过 128 张")
		}
		page, err := read(link)
		if err != nil {
			return nil, err
		}
		sheet, err := readSheetGrid(ctx, page, name, &remaining)
		if err != nil {
			return nil, err
		}
		sheets = append(sheets, sheet)
	}
	if len(sheets) == 0 {
		sheet, err := readSheetGrid(ctx, doc, "工作表", &remaining)
		if err != nil {
			return nil, err
		}
		sheets = append(sheets, sheet)
	}
	return sheets, nil
}

func sheetAttr(n *html.Node, key string) string {
	for _, a := range n.Attr {
		if a.Key == key {
			return a.Val
		}
	}
	return ""
}
func hasSheetClass(n *html.Node, class string) bool {
	for _, v := range strings.Fields(sheetAttr(n, "class")) {
		if v == class {
			return true
		}
	}
	return false
}
func sheetNodeText(n *html.Node) string {
	var s strings.Builder
	for child := range n.Descendants() {
		if child.Type == html.TextNode {
			s.WriteString(child.Data)
		} else if child.Data == "br" {
			s.WriteByte('\n')
		}
	}
	return strings.TrimSpace(s.String())
}

func readSheetGrid(ctx context.Context, doc *html.Node, name string, remaining *int) (Worksheet, error) {
	sheet := Worksheet{Name: name}
	var table *html.Node
	for node := range doc.Descendants() {
		if node.Data == "table" && hasSheetClass(node, "worksheet") {
			table = node
			break
		}
	}
	if table == nil {
		return sheet, fmt.Errorf("无法读取工作表 %s", name)
	}
	const maxColumns = 128
	var occupied [maxColumns]int
	for row := range table.Descendants() {
		if row.Data != "tr" {
			continue
		}
		if err := ctx.Err(); err != nil {
			return sheet, err
		}
		r := len(sheet.Rows)
		if r >= 4096 || *remaining == 0 {
			sheet.Limited = true
			break
		}
		var values []string
		col := 0
		for cell := row.FirstChild; cell != nil; cell = cell.NextSibling {
			if cell.Data != "td" && cell.Data != "th" {
				continue
			}
			for col < maxColumns && occupied[col] > r {
				col++
			}
			if col >= maxColumns {
				sheet.Limited = true
				break
			}
			width, _ := strconv.Atoi(sheetAttr(cell, "colspan"))
			height, _ := strconv.Atoi(sheetAttr(cell, "rowspan"))
			width = max(1, width)
			if width > maxColumns-col {
				sheet.Limited = true
				width = maxColumns - col
			}
			end := col + width
			if end > *remaining {
				sheet.Limited = true
				break
			}
			values = append(values, make([]string, end-len(values))...)
			values[col] = sheetNodeText(cell)
			for i := col; i < end; i++ {
				occupied[i] = r + max(1, min(height, 4096))
			}
			col = end
		}
		sheet.Columns = max(sheet.Columns, len(values))
		sheet.Rows = append(sheet.Rows, values)
		*remaining -= min(*remaining, max(1, len(values)))
	}
	return sheet, nil
}
