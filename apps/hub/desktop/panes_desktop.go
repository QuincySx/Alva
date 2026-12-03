// INPUT: MyGo native controls, private product settings and read-only bounded Inspector service
// OUTPUT: Explicit next-turn capability approvals and typed-child Inspector paging/search/reads
// POS: [L7 Hub product] Product settings/Inspector surfaces never feed complete logs or start processes on observation
//go:build desktop

package hubdesktop

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/egoist/mygo/ui"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/internal/inspection"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/platform/storage"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

type InspectorFrame struct {
	Path               []product.ChildHop
	Page               product.InspectorPage
	Cursor             uint64
	After              []uint64
	Query, URI         string
	LoadedQuery, Group string
	Text               agentcontext.TextPage
}

func (p *NativePage) drillInspector(sequence uint64) {
	if p.paneBusy || len(p.inspectPath) >= 8 {
		return
	}
	p.inspectFrames = append(p.inspectFrames, InspectorFrame{Path: append([]product.ChildHop(nil), p.inspectPath...), Page: p.inspectPage, Cursor: p.inspectCursor, After: append([]uint64(nil), p.inspectAfter...), Query: p.inspectQuery, URI: p.inspectURI, Text: p.inspectText, LoadedQuery: p.inspectLoadedQuery, Group: p.inspectGroup})
	p.inspectPath = append(append([]product.ChildHop(nil), p.inspectPath...), product.ChildHop{LinkSequence: sequence})
	p.inspectPage = product.InspectorPage{}
	p.inspectAfter = nil
	p.inspectQuery = ""
	p.inspectLoadedQuery = ""
	p.inspectGroup = ""
	p.inspectExportPath = ""
	p.loadInspector(0, 0, nil)
}
func (p *NativePage) parentInspector() {
	if p.paneBusy || len(p.inspectFrames) == 0 {
		return
	}
	index := len(p.inspectFrames) - 1
	frame := p.inspectFrames[index]
	p.inspectFrames = p.inspectFrames[:index]
	p.inspectPath = frame.Path
	p.inspectPage = frame.Page
	p.inspectCursor = frame.Cursor
	p.inspectAfter = frame.After
	p.inspectQuery = frame.Query
	p.inspectLoadedQuery = frame.LoadedQuery
	p.inspectGroup = frame.Group
	p.inspectExportPath = ""
	p.inspectURI = frame.URI
	p.inspectText = frame.Text
}

func (p *NativePage) openInspector() {
	if p.selected == "" || p.paneBusy {
		return
	}
	p.setPane("inspector")
	if p.inspectBranch == "" {
		p.inspectBranch = p.detail.Session.ActiveBranchID
	}
	p.inspectAfter = nil
	p.inspectPath = nil
	p.inspectFrames = nil
	p.inspectPage = product.InspectorPage{}
	p.inspectLoadedQuery = ""
	p.loadInspector(0, 0, nil)
}
func (p *NativePage) loadInspector(after, high uint64, previous []uint64) {
	if p.selected == "" || p.paneBusy {
		return
	}
	query := p.inspectLoadedQuery
	if high == 0 {
		query = p.inspectQuery
	}
	id, branch, generation := p.selected, p.inspectBranch, p.generation
	path := append([]product.ChildHop(nil), p.inspectPath...)
	p.closeInspectorRecord()
	p.paneBusy = true
	go func() {
		page, err := p.Service.InspectorAt(p.ctx, id, branch, path, query, after, high)
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.inspectBranch != branch {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.inspectPage = page
			p.inspectLoadedQuery = query
			p.inspectCursor = after
			p.inspectAfter = previous
			p.inspectList.ScrollTo(0, ui.Start)
		})
	}()
}
func (p *NativePage) closeInspectorRecord() {
	p.inspectURI = ""
	p.inspectText = agentcontext.TextPage{}
}

func (p *NativePage) readInspector(uri string, offset int64) {
	if p.paneBusy || p.selected == "" {
		return
	}
	id, branch, generation := p.selected, p.inspectBranch, p.generation
	path := append([]product.ChildHop(nil), p.inspectPath...)
	p.paneBusy = true
	go func() {
		page, err := p.Service.InspectorReadAt(p.ctx, id, branch, path, uri, offset)
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.inspectBranch != branch || p.pane != "inspector" || p.inspectURI != uri {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.inspectText = page
		})
	}()
}
func (p *NativePage) buildInspector(c *ui.Context) {
	_, height := c.Size()
	ui.Scroll(c).Label("Inspector workspace").Grow(1).MinHeight(0).Padding(12, 16).Gap(16).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			kit.Text(c, "诊断记录", kit.TextProps{Role: kit.RoleHeading, Strong: true}).Grow(1)
			if len(p.inspectFrames) > 0 {
				kit.Button(c, "返回上级", kit.ButtonProps{Kind: kit.Ghost, Icon: icon.ChevronLeft, Disabled: p.paneBusy, OnClick: p.parentInspector})
			}
			for _, option := range []string{"来源", "导出"} {
				b := kit.Button(c, option, kit.ButtonProps{Key: option, Kind: kit.Ghost, TrailingIcon: icon.ChevronDown, OnClick: func() {
					if p.inspectOptions == option {
						p.inspectOptions = ""
					} else {
						p.inspectOptions = option
					}
				}})
				b.Expanded(p.inspectOptions == option)
			}
		})
		switch p.inspectOptions {
		case "来源":
			p.buildInspectorSource(c)
		case "导出":
			p.buildInspectorExport(c)
		}
		search := func() { p.loadInspector(0, 0, nil) }
		ui.Row(c).AlignItems(ui.Center).Gap(8).Children(func() {
			kit.Input(c, &p.inspectQuery, kit.InputProps{Key: "inspect-query", Label: "搜索执行记录", Placeholder: "搜索记录", Leading: icon.Search, Disabled: p.paneBusy}).Grow(1).MinWidth(0).OnSubmit(search)
			kit.IconButton(c, icon.Refresh, "搜索并刷新快照", kit.IconButtonProps{Key: "refresh", Disabled: p.paneBusy, OnClick: search})
		})
		if p.inspectLoadedQuery != "" {
			kit.Text(c, "搜索结果 · "+p.inspectLoadedQuery, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
		ui.Row(c).Gap(4).Wrap().Children(func() {
			for _, group := range []struct{ id, label string }{{"All", "全部"}, {"LLM", "模型"}, {"Tools", "工具"}, {"Middleware", "中间件"}, {"Other", "其他"}} {
				selected := group.id == p.inspectGroup || (group.id == "All" && p.inspectGroup == "")
				button := kit.Button(c, group.label, kit.ButtonProps{Key: group.id, Kind: kit.Ghost, Disabled: p.paneBusy, OnClick: func() {
					p.closeInspectorRecord()
					p.inspectGroup = group.id
					p.inspectList.ScrollTo(0, ui.Start)
				}})
				if selected {
					button.Current(ui.CurrentPage).Background(workspacePalette(c).selection).TextColor(c.Theme().Accent)
				}
			}
		})
		p.buildInspectorRecords(c, height)
	})
	if p.inspectURI != "" {
		for _, entry := range p.inspectPage.Entries {
			if entry.Value.URI == p.inspectURI && inspection.Visible(entry, p.inspectGroup) {
				p.buildInspectorRecordDetail(c, entry)
				break
			}
		}
	}
}

// Only complete JSON documents are indented. A bounded fragment retains its original bytes.
func inspectorDisplayText(raw string, complete bool) string {
	if complete {
		var formatted bytes.Buffer
		if json.Indent(&formatted, []byte(raw), "", "  ") == nil {
			return formatted.String()
		}
	}
	return raw
}

func (p *NativePage) buildInspectorRecordDetail(c *ui.Context, entry storage.RecordEntry) {
	open := true
	uri := entry.Value.URI
	raw := p.inspectText
	loaded := raw.URI == uri
	title := fmt.Sprintf("记录 #%d", entry.Sequence)
	props := kit.DialogProps{Label: "诊断记录详情", Width: 640, BodyKey: entry.ID, OnDismiss: p.closeInspectorRecord}
	props.Header = func() { kit.DialogHeader(c, title, entry.Type, p.closeInspectorRecord) }
	props.Footer = func() {
		kit.DialogFooter(c, func() {
			if !loaded {
				kit.Button(c, "查看原始内容", kit.ButtonProps{Kind: kit.Secondary, Icon: icon.Code, Busy: p.paneBusy, Key: "read-body", OnClick: func() { p.readInspector(uri, 0) }})
			} else if raw.Truncated {
				kit.Button(c, "读取接下来的 2 KiB", kit.ButtonProps{Kind: kit.Secondary, Busy: p.paneBusy, Key: "next-body", OnClick: func() { p.readInspector(uri, raw.NextOffset) }})
			}
		})
	}
	kit.Dialog(c.Key("record-detail-"+entry.ID), &open, props, func() {
		if entry.Summary != "" && entry.Summary != entry.Type && entry.Summary != entry.Namespace+"/"+entry.Type {
			kit.Text(c, entry.Summary, kit.TextProps{Reading: true}).Selectable()
		}
		traceField(c, "来源", entry.Namespace)
		if !entry.Time.IsZero() {
			traceField(c, "记录时间", traceClock(entry.Time))
		}
		if p.problem != "" {
			kit.Text(c, p.problem, kit.TextProps{Tone: kit.ToneDanger}).Role(ui.RoleStatus)
		}
		if !loaded {
			return
		}
		if raw.Offset != 0 || raw.Truncated {
			kit.Text(c, fmt.Sprintf("字节 %d–%d / %d", raw.Offset+1, raw.NextOffset, raw.TotalBytes), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
		ui.Column(c).FillWidth().MinWidth(0).Padding(12).Radius(6).Background(workspacePalette(c).subtle).Children(func() {
			kit.Text(c, inspectorDisplayText(raw.Text, raw.Offset == 0 && !raw.Truncated), kit.TextProps{Role: kit.RoleMono}).Label("记录原文内容").Selectable()
		})
	})
}

func (p *NativePage) buildInspectorRecords(c *ui.Context, height float32) {
	const rowHeight = 40
	var contentHeight float32
	var visible []storage.RecordEntry
	for _, entry := range p.inspectPage.Entries {
		if inspection.Visible(entry, p.inspectGroup) {
			visible = append(visible, entry)
			contentHeight += rowHeight
			if inspectorChildLink(entry) {
				contentHeight += 32
			}
		}
	}
	if len(visible) == 0 {
		if !p.paneBusy {
			kit.Text(c, "本页没有匹配的记录", kit.TextProps{Tone: kit.ToneSecondary})
		}
	} else {
		listHeight := max(160, height-260)
		if p.inspectOptions != "" {
			listHeight = max(140, height/3)
		}
		p.inspectList.Key = func(i int) any { return visible[i].ID }
		ui.List(c.Key("native-records"), &p.inspectList, len(visible), func(i int) {
			entry := visible[i]
			title := entry.Summary
			recordType := strings.TrimPrefix(entry.Namespace+"/"+entry.Type, "/")
			if title == "" || title == recordType {
				title = entry.Type
			}
			ui.Column(c).FillWidth().Children(func() {
				row := kit.ListRow(c, title, kit.ListRowProps{Key: entry.ID, Selected: p.inspectURI != "" && p.inspectURI == entry.Value.URI, Disabled: p.paneBusy,
					Leading: func() {
						kit.Text(c, fmt.Sprintf("#%d", entry.Sequence), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary}).Width(40)
					}, Trailing: func() {
						if !entry.Time.IsZero() {
							kit.Text(c, entry.Time.Local().Format("15:04:05"), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true})
						}
					}, OnClick: func() {
						p.inspectText = agentcontext.TextPage{}
						p.inspectURI = entry.Value.URI
					}})
				row.Height(rowHeight).Tooltip(recordType).Label(fmt.Sprintf("记录 %d · %s", entry.Sequence, title))
				if inspectorChildLink(entry) {
					kit.Button(c, "进入子 Agent", kit.ButtonProps{Key: "child-" + entry.ID, Kind: kit.Ghost, Disabled: p.paneBusy || len(p.inspectPath) >= 8, OnClick: func() { p.drillInspector(entry.Sequence) }})
				}
			})
		}).Label("执行记录列表").Height(min(contentHeight, listHeight))
	}
	if len(p.inspectAfter) > 0 || p.inspectPage.HasMore {
		ui.Row(c).Gap(8).AlignItems(ui.Center).Children(func() {
			kit.IconButton(c, icon.ChevronLeft, "上一页", kit.IconButtonProps{Key: "previous", Disabled: p.paneBusy || len(p.inspectAfter) == 0, OnClick: func() {
				last := len(p.inspectAfter) - 1
				after := p.inspectAfter[last]
				p.loadInspector(after, p.inspectPage.HighWater, p.inspectAfter[:last])
			}})
			kit.Text(c, fmt.Sprintf("第 %d 页", len(p.inspectAfter)+1), kit.TextProps{Tone: kit.ToneSecondary})
			kit.IconButton(c, icon.ChevronRight, "下一页", kit.IconButtonProps{Key: "next", Disabled: p.paneBusy || !p.inspectPage.HasMore, OnClick: func() {
				p.loadInspector(p.inspectPage.Next, p.inspectPage.HighWater, append(p.inspectAfter, p.inspectCursor))
			}})
		})
	}
}

func inspectorChildLink(entry storage.RecordEntry) bool {
	return entry.Kind == abi.RecordExtension && entry.Namespace == "alva.agent" && entry.Type == "child_session_linked" && entry.SchemaVersion == 1
}

func (p *NativePage) buildInspectorSource(c *ui.Context) {
	ui.Column(c).Gap(4).Children(func() {
		kit.Text(c, "原生会话 · "+p.inspectPage.NativeID, kit.TextProps{})
		kit.Text(c, fmt.Sprintf("层级 %d · 快照序号 %d · 下一游标 %d", len(p.inspectPath), p.inspectPage.HighWater, p.inspectPage.Next), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		for _, branch := range p.detail.Branches {
			description, registered := p.Service.Turns.Engine(branch.Target.EngineID)
			available := registered && description.Inspection.Historical
			label := branch.Target.EngineID + " · " + branch.ID
			if !available {
				label += " · 不支持查看历史"
			}
			kit.ListRow(c, label, kit.ListRowProps{Key: branch.ID, Selected: branch.ID == p.inspectBranch, Disabled: p.paneBusy || branch.NativeSessionID == "" || !available, OnClick: func() {
				p.inspectBranch = branch.ID
				p.inspectExportPath = ""
				p.inspectPage = product.InspectorPage{}
				p.inspectLoadedQuery = ""
				p.inspectAfter = nil
				p.inspectPath = nil
				p.inspectFrames = nil
				p.loadInspector(0, 0, nil)
			}}).Tooltip(label)
		}
	})
}

func (p *NativePage) buildInspectorExport(c *ui.Context) {
	ui.Column(c).Gap(8).Children(func() {
		kit.Checkbox(c, &p.inspectExportChildren, "包括已验证的子会话", kit.CheckboxProps{Key: "include-children", Disabled: p.paneBusy})
		kit.Button(c, "导出快照全部记录", kit.ButtonProps{Icon: icon.Download, Key: "export", Disabled: p.paneBusy || p.inspectPage.NativeID == "", OnClick: p.exportInspector,
			Tooltip: "以脱敏 JSONL 保存所有类别，最多 8 MiB 或 2048 条记录，附件以引用保存。"})
		if p.inspectExportPath != "" {
			ui.TextArea(c.Key("inspector-export-path"), &p.inspectExportPath).Label("导出回执").ReadOnly(true).Height(64)
		}
	})
}
