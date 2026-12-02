// INPUT: MyGo native controls, private product settings and read-only bounded Inspector service
// OUTPUT: Explicit next-turn capability approvals and typed-child Inspector paging/search/reads
// POS: [L7 Hub product] Product settings/Inspector surfaces never feed complete logs or start processes on observation
//go:build desktop

package hubdesktop

import (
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
	p.inspectURI = ""
	p.inspectText = agentcontext.TextPage{}
	p.loadInspector(0, 0)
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
	p.loadInspector(0, 0)
}
func (p *NativePage) loadInspector(after, high uint64) {
	if p.selected == "" || p.paneBusy {
		return
	}
	query := p.inspectLoadedQuery
	if high == 0 {
		query = p.inspectQuery
	}
	id, branch, generation := p.selected, p.inspectBranch, p.generation
	path := append([]product.ChildHop(nil), p.inspectPath...)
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
		})
	}()
}
func (p *NativePage) readInspector(uri string, offset int64) {
	p.readInspectorBound(uri, offset, nil)
}

func (p *NativePage) readInspectorBound(uri string, offset int64, accept func() bool) {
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
			if p.selected != id || p.generation != generation || p.inspectBranch != branch || accept != nil && !accept() {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.inspectURI = uri
			p.inspectText = page
		})
	}()
}
func (p *NativePage) buildInspector(c *ui.Context) {
	_, height := c.Size()
	ui.Scroll(c).Label("Inspector workspace").Grow(1).MinHeight(0).Padding(12, 16).Gap(16).Children(func() {
		ui.Row(c).AlignItems(ui.Center).Gap(8).Wrap().Children(func() {
			kit.Text(c, "执行记录", kit.TextProps{Role: kit.RoleHeading, Strong: true}).Grow(1)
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
		search := func() { p.inspectAfter = nil; p.loadInspector(0, 0) }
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
					p.inspectGroup = group.id
					p.inspectList.ScrollTo(0, ui.Start)
				}})
				if selected {
					button.Current(ui.CurrentPage).Background(workspacePalette(c).selection).TextColor(c.Theme().Accent)
				}
			}
		})
		p.buildInspectorRecords(c, height)
		if p.inspectURI != "" {
			ui.Row(c).AlignItems(ui.Center).Children(func() {
				kit.Text(c, "记录原文", kit.TextProps{Role: kit.RoleSubtitle, Strong: true}).Grow(1)
				kit.IconButton(c, icon.Close, "关闭原文", kit.IconButtonProps{Key: "close-body", Disabled: p.paneBusy, OnClick: func() {
					p.inspectURI = ""
					p.inspectText = agentcontext.TextPage{}
				}})
			})
			ui.TextArea(c.Key("native-record-body"), &p.inspectText.Text).Label("记录原文内容").ReadOnly(true).Height(min(160, height/4))
			if p.inspectText.Truncated {
				kit.Button(c, "读取接下来的 2 KiB", kit.ButtonProps{Kind: kit.Ghost, Disabled: p.paneBusy, OnClick: func() { p.readInspector(p.inspectURI, p.inspectText.NextOffset) }})
			}
		}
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
		if p.inspectURI != "" || p.inspectOptions != "" {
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
						kit.Text(c, entry.Namespace, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true}).MaxWidth(120)
					}, OnClick: func() { p.readInspector(entry.Value.URI, 0) }})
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
				p.inspectAfter = p.inspectAfter[:last]
				p.loadInspector(after, p.inspectPage.HighWater)
			}})
			kit.Text(c, fmt.Sprintf("第 %d 页", len(p.inspectAfter)+1), kit.TextProps{Tone: kit.ToneSecondary})
			kit.IconButton(c, icon.ChevronRight, "下一页", kit.IconButtonProps{Key: "next", Disabled: p.paneBusy || !p.inspectPage.HasMore, OnClick: func() {
				p.inspectAfter = append(p.inspectAfter, p.inspectCursor)
				p.loadInspector(p.inspectPage.Next, p.inspectPage.HighWater)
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
				p.inspectURI = ""
				p.inspectText = agentcontext.TextPage{}
				p.inspectAfter = nil
				p.inspectPath = nil
				p.inspectFrames = nil
				p.loadInspector(0, 0)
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
