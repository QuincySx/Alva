//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"runtime"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

const (
	dataExportCurrent = 0
	dataExportAll     = 1
	dataFormatMD      = 0
	dataFormatJSON    = 1
	dataFormatBoth    = 2
)

type workspaceDataState struct {
	usage                 product.StorageUsage
	usageBusy, usageReady bool
	usageProblem          string
	usageEpoch            uint64

	scope, format int
	exporting     bool
	exportCancel  context.CancelFunc
	exportProblem string
	exported      product.ConversationExportResult
	revealProblem string

	// Native hooks. Tests replace them; without a native window the defaults
	// refuse instead of reaching the OS.
	openPath   func(string) error
	showItem   func(string) error
	chooseSave func(mygo.SaveDialogOptions) (string, error)
}

// revealLabel is what the platform file manager calls this action.
func revealLabel() string {
	if runtime.GOOS == "darwin" {
		return "在 Finder 中显示"
	}
	return "打开文件夹"
}

func (p *NativePage) dataOpenPath(path string) error {
	if p.data.openPath != nil {
		return p.data.openPath(path)
	}
	if p.window == nil {
		return errors.New("当前窗口不能打开文件夹")
	}
	return mygo.Shell.OpenPath(path)
}

func (p *NativePage) dataShowItem(path string) error {
	if p.data.showItem != nil {
		return p.data.showItem(path)
	}
	if p.window == nil {
		return errors.New("当前窗口不能打开文件夹")
	}
	mygo.Shell.ShowItemInFolder(path)
	return nil
}

func (p *NativePage) dataChooseSave(options mygo.SaveDialogOptions) (string, error) {
	if p.data.chooseSave != nil {
		return p.data.chooseSave(options)
	}
	if p.window == nil {
		return "", errors.New("当前窗口不能选择保存位置")
	}
	options.Parent = p.window
	return mygo.Dialog.Save(options)
}

// revealDataDirectory opens the data directory in the file manager. It is an
// explicit action with no other effect: nothing is created, read or changed.
func (p *NativePage) revealDataDirectory() {
	directory := p.api().DataDirectory()
	p.data.revealProblem = ""
	if directory == "" {
		return
	}
	if err := p.dataOpenPath(directory); err != nil {
		p.data.revealProblem = "无法打开文件夹：" + err.Error()
	}
}

// measureStorage runs the bounded walk off the UI thread, once per visit
// unless asked again.
func (p *NativePage) measureStorage(force bool) {
	d := &p.data
	if p.api().DataDirectory() == "" || d.usageBusy || d.usageReady && !force {
		return
	}
	d.usageEpoch++
	epoch := d.usageEpoch
	d.usageBusy, d.usageProblem = true, ""
	go func() {
		usage, err := p.api().StorageUsage(p.ctx)
		p.dispatch(func() {
			if d.usageEpoch != epoch {
				return
			}
			d.usageBusy = false
			if err != nil {
				d.usageProblem = "无法统计占用：" + err.Error()
				return
			}
			d.usage, d.usageReady = usage, true
		})
	}()
}

// formatBytes shows sizes the way the file manager does (1000-based).
func formatBytes(n int64) string {
	switch {
	case n < 1000:
		return fmt.Sprintf("%d 字节", n)
	case n < 1000*1000:
		return fmt.Sprintf("%.1f KB", float64(n)/1000)
	case n < 1000*1000*1000:
		return fmt.Sprintf("%.1f MB", float64(n)/(1000*1000))
	}
	return fmt.Sprintf("%.2f GB", float64(n)/(1000*1000*1000))
}

func (p *NativePage) buildDataDirectoryGroup(c *ui.Context) {
	settingsGroup(c, "data-directory", "数据目录", "会话、设置、连接密钥和本地记录保存在这里（仅当前用户可读）；MCP 远程授权令牌保存在系统钥匙串。", func() {
		directory := p.api().DataDirectory()
		if directory == "" {
			kit.Text(c, "当前应用未声明数据目录。", kit.TextProps{Tone: kit.ToneSecondary, Key: "directory"})
			return
		}
		ui.Row(c.Key("directory-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			kit.Text(c, directory, kit.TextProps{Key: "directory", SingleLine: true}).TruncateMiddle().Tooltip(directory).Label("Application data directory " + directory).Grow(1).MinWidth(0).Selectable()
			workspaceIconAction(c, "copy-data-dir", "Copy data directory path", "copy").Tooltip("复制路径").OnClick(func() {
				c.WriteClipboard(directory)
			})
			control := kit.Button(c, revealLabel(), kit.ButtonProps{Key: "reveal-data", Kind: kit.Secondary, Icon: icon.Folder, OnClick: p.revealDataDirectory}).Label("Show data directory in Finder")
			p.locateSetting("data-directory", control)
		})
		if p.data.revealProblem != "" {
			kit.Text(c, p.data.revealProblem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "reveal-problem"}).Role(ui.RoleStatus)
		}
	})
}

func (p *NativePage) buildStorageUsageGroup(c *ui.Context) {
	if p.api().DataDirectory() == "" {
		return
	}
	d := &p.data
	settingsGroup(c, "storage-usage", "存储占用", "", func() {
		ui.Row(c.Key("usage-header")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			status := "尚未统计"
			switch {
			case d.usageBusy:
				status = "正在统计…"
			case d.usageReady:
				status = "合计 " + formatBytes(d.usage.Total)
				if d.usage.Partial {
					status = "至少 " + formatBytes(d.usage.Total)
				}
			}
			kit.Text(c, status, kit.TextProps{Strong: true, Key: "usage-total"}).Label("Storage total " + status).Role(ui.RoleStatus).Grow(1).MinWidth(0)
			control := kit.IconButton(c, icon.Refresh, "重新统计", kit.IconButtonProps{Key: "usage-refresh", Disabled: d.usageBusy, OnClick: func() { p.measureStorage(true) }})
			p.locateSetting("data-usage", control)
		})
		if d.usageProblem != "" {
			kit.Text(c, d.usageProblem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "usage-problem"}).Role(ui.RoleStatus)
		}
		if !d.usageReady {
			return
		}
		ui.Column(c.Key("usage-areas")).FillWidth().Gap(2).Children(func() {
			for _, area := range d.usage.Areas {
				row := ui.Row(c.Key("area-" + area.Key)).Label("Storage area " + area.Title).FillWidth().AlignItems(ui.Center).MinHeight(30).Gap(12)
				row.Children(func() {
					kit.Text(c, area.Title, kit.TextProps{Key: "title"}).Width(124).MinWidth(0)
					if d.usage.Total > 0 {
						fraction := min(float32(1), max(float32(0), float32(area.Bytes)/float32(d.usage.Total)))
						color := c.Theme().Accent
						ui.Box(c.Key("meter")).Grow(1).MinWidth(0).Height(4).Radius(2).Background(workspacePalette(c).subtle).DrawOver(func(p *ui.Painter, r ui.Rect) {
							if fraction > 0 {
								r.W *= fraction
								p.Fill(r, color, 2)
							}
						})
					} else {
						ui.Spacer(c).Grow(1)
					}
					kit.Text(c, formatBytes(area.Bytes), kit.TextProps{Tone: kit.ToneSecondary, SingleLine: true, Key: "size"}).FontFeatures("tnum").Width(84).Shrink(0).TextAlign(ui.End)
				})
				kit.Tooltip(c, row, area.Note)
			}
		})
		if d.usage.Partial {
			kit.Text(c, fmt.Sprintf("文件很多，统计到 %d 项时停止或有文件夹无法读取；实际占用不少于以上数字。", product.StorageUsageEntries), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "usage-partial"})
		}
	})
}

// exportSessionTitle is the selected task's title, or "" when none is ready.
func (p *NativePage) exportSessionTitle() string {
	if p.selected == "" || p.detail.Session.ID != p.selected {
		return ""
	}
	if p.detail.Session.Title == "" {
		return "新任务"
	}
	return p.detail.Session.Title
}

// exportFileName is a safe default name for the save dialog.
func exportFileName(title string, all bool, format int, now time.Time) string {
	name := "Alva 全部会话"
	if !all {
		clean := strings.Map(func(r rune) rune {
			if r < 0x20 || strings.ContainsRune(`/\:*?"<>|`, r) {
				return '-'
			}
			return r
		}, strings.TrimSpace(title))
		if len([]rune(clean)) > 40 {
			clean = string([]rune(clean)[:40])
		}
		name = "Alva 会话 - " + clean
	}
	name += " " + now.Format("2006-01-02")
	if format == dataFormatJSON {
		return name + ".json"
	}
	return name + ".md"
}

func (p *NativePage) exportConversations() {
	d := &p.data
	if d.exporting {
		return
	}
	request := product.ConversationExport{Markdown: d.format != dataFormatJSON, JSON: d.format != dataFormatMD}
	title := ""
	if d.scope == dataExportCurrent {
		if title = p.exportSessionTitle(); title == "" {
			d.exportProblem = "请先选择要导出的任务。"
			return
		}
		request.SessionID = p.selected
	}
	options := mygo.SaveDialogOptions{Title: "导出会话", DefaultPath: exportFileName(title, d.scope == dataExportAll, d.format, time.Now()), ButtonLabel: "导出", CreateDirectories: true}
	switch d.format {
	case dataFormatMD:
		options.Filters = []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}
	case dataFormatJSON:
		options.Filters = []mygo.FileFilter{{Name: "JSON", Extensions: []string{"json"}}}
	case dataFormatBoth:
		options.Filters = []mygo.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}}
		options.Message = "会在同一位置另存一个同名的 .json 文件。"
	}
	ctx, cancel := context.WithCancel(p.ctx)
	d.exporting, d.exportCancel, d.exportProblem, d.exported = true, cancel, "", product.ConversationExportResult{}
	go func() {
		defer cancel()
		path, err := p.dataChooseSave(options)
		var result product.ConversationExportResult
		if err == nil && path != "" {
			result, err = p.api().ExportConversations(ctx, request, path)
		}
		p.dispatch(func() {
			d.exporting, d.exportCancel = false, nil
			switch {
			case errors.Is(err, context.Canceled):
				d.exportProblem = "已取消导出，没有写入文件。"
			case err != nil:
				d.exportProblem = "导出失败：" + err.Error()
			default:
				d.exported = result // zero when the dialog was cancelled
			}
		})
	}()
}

func (p *NativePage) buildConversationExportGroup(c *ui.Context) {
	d := &p.data
	settingsGroup(c, "conversation-export", "导出会话", "导出消息、工具调用摘要和附件名称。原始执行记录（Inspector JSONL）可在「开发者」页查看或导出。", func() {
		ui.Column(c.Key("export-fields")).FillWidth().Children(func() {
			kit.SettingRow(c, kit.SettingRowProps{Title: "范围", Key: "export-scope"}, func() {
				kit.Segmented(c, &d.scope, []string{"当前任务", "全部会话"}, kit.SegmentedProps{Label: "Export scope", Key: "scope", Disabled: []bool{d.exporting, d.exporting}})
			})
			if d.scope == dataExportCurrent {

				ui.Row(c.Key("export-session")).FillWidth().MinHeight(38).Gap(8).AlignItems(ui.Center).Children(func() {
					label := "尚未选择任务"
					if title := p.exportSessionTitle(); title != "" {
						label = "当前任务 · " + title
					}
					kit.Text(c, label, kit.TextProps{Tone: kit.ToneSecondary, Key: "label"}).Label("Export session " + label).Grow(1).MinWidth(0)
					control := kit.Button(c, "选择任务", kit.ButtonProps{Key: "export-choose", Kind: kit.Ghost, Disabled: d.exporting || p.busy || p.paneBusy, OnClick: func() { p.openWorkspaceSessionChooser("data") }}).Label("Choose export session")
					p.locateSetting("data-export", control)
				})
			}

			kit.SettingRow(c, kit.SettingRowProps{Title: "格式", Key: "export-format"}, func() {
				seg := kit.Segmented(c, &d.format, []string{"Markdown", "JSON", "两者"}, kit.SegmentedProps{Label: "Export format", Key: "format", Disabled: []bool{d.exporting, d.exporting, d.exporting}})
				kit.Tooltip(c, seg, "Markdown 适合阅读；JSON 适合程序处理。")
			})
		})
		ui.Row(c.Key("export-actions")).FillWidth().Gap(8).AlignItems(ui.Center).Justify(ui.End).Wrap().Children(func() {
			ready := d.scope == dataExportAll || p.exportSessionTitle() != ""
			kit.Button(c, "导出…", kit.ButtonProps{Key: "export-run", Kind: kit.Primary, Icon: icon.Download, Busy: d.exporting, Disabled: !ready, OnClick: p.exportConversations}).Label("Export conversations")
			if d.exporting && d.exportCancel != nil {
				kit.Button(c, "取消导出", kit.ButtonProps{Key: "export-cancel", Kind: kit.Ghost, OnClick: d.exportCancel}).Label("Cancel conversation export")
			}
		})
		if d.exportProblem != "" {
			kit.Text(c, d.exportProblem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "export-problem"}).Role(ui.RoleStatus)
		}
		if len(d.exported.Files) > 0 {
			summary := fmt.Sprintf("已导出 %d 个会话：%d 条消息、%d 次工具调用，共 %s。", d.exported.Sessions, d.exported.Messages, d.exported.Tools, formatBytes(d.exported.Bytes))
			kit.Text(c, summary, kit.TextProps{Tone: kit.ToneSuccess, Key: "export-summary"}).Role(ui.RoleStatus)
			for i, file := range d.exported.Files {
				ui.Row(c.Key(fmt.Sprintf("export-file-%d", i))).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
					kit.Text(c, file, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "path"}).Grow(1).MinWidth(0).Selectable()
					kit.Button(c, revealLabel(), kit.ButtonProps{Key: "reveal", Kind: kit.Ghost, Icon: icon.Folder, OnClick: func() {
						if err := p.dataShowItem(file); err != nil {
							d.exportProblem = "无法打开文件夹：" + err.Error()
						}
					}}).Label("Show exported file " + filepath.Base(file))
				})
			}
		}
	})
}
