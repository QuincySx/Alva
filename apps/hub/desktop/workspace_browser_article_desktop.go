//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/webreader"
	"github.com/egoist/mygo/ui"
)

// Inspecting changes only the hit areas and paint. The selector belongs to the
// selection bar, so passing over a paragraph can never push the next one away.
func (p *NativePage) browserBlock(c *ui.Context, key string, el browserPickedElement, render func()) {
	r := &p.webReader
	if !r.inspecting {
		render()
		return
	}
	t := c.Theme()
	box := ui.ButtonBase(c.Key("inspect:" + key)).Label("拾取元素 " + el.Tag).Description(el.Selector).
		FillWidth().Padding(0).Radius(6).AlignItems(ui.Start).Justify(ui.Start).
		TextColor(t.Text).OnClick(func() { r.picked = &el })
	if r.picked != nil && r.picked.Selector == el.Selector {
		box.Background(kit.MenuSelection(c))
	} else if box.Hovered() || box.FocusVisible() {
		box.Background(t.SurfaceHover)
	}
	box.Children(render)
}

func (p *NativePage) browserArticle(c *ui.Context, doc webreader.Document) {
	r := &p.webReader
	ui.Scroll(c.Key("page:" + doc.Address)).Grow(1).FillWidth().MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key("article")).FillWidth().MaxWidth(workspaceReadingWidth).Gap(12).Padding(10, 6, 18, 6).Children(func() {
				if doc.Title != "" {
					el := browserPickedElement{Tag: "h1", Selector: "article > h1", Text: doc.Title}
					p.browserBlock(c, "title", el, func() {
						ui.Text(c, doc.Title).Role(ui.RoleHeading).FillWidth().Padding(0, 6).FontSize(19).FontWeight(600).LineHeight(1.4).Wrap()
					})
				}
				index := 0
				for raw := range strings.SplitSeq(doc.Text, "\n\n") {
					para := strings.TrimSpace(raw)
					if para == "" {
						continue
					}
					index++
					if index == 1 && para == doc.Title {
						continue
					}
					el := browserPickedElement{Tag: "p", Selector: fmt.Sprintf("main > p:nth-of-type(%d)", index), Text: para}
					p.browserBlock(c, fmt.Sprintf("p-%d", index), el, func() {
						ui.Text(c, para).FillWidth().Padding(0, 6).FontSize(14).LineHeight(1.65).Wrap()
					})
				}
				if len(doc.Links) > 0 {
					p.browserLinks(c, doc.Links)
				}
			})
		})
	})
	if r.inspecting && r.picked == nil {
		ui.Row(c.Key("inspect-hint-bar")).FillWidth().Shrink(0).Padding(0, 8).AlignItems(ui.Center).Gap(6).Children(func() {
			kit.Text(c, "拾取页面元素", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneAccent, SingleLine: true, Key: "hint"}).Grow(1)
			kit.Button(c, "退出", kit.ButtonProps{Key: "inspect-exit", Kind: kit.Ghost, OnClick: func() { r.inspecting = false }})
		})
	}
	if r.picked != nil {
		p.browserSelection(c, doc, *r.picked)
	}
}

func (p *NativePage) browserLinks(c *ui.Context, links []webreader.Link) {
	t := c.Theme()
	ui.Column(c.Key("links")).FillWidth().Gap(2).Children(func() {
		ui.Box(c.Key("divider")).Height(1).Background(t.Border.Alpha(.6)).Margin(2, 6, 6, 6)
		for i, link := range links {
			el := browserPickedElement{Tag: "a", Selector: fmt.Sprintf("a:nth-of-type(%d)", i+1), Text: link.Title, Href: link.Address}
			row := func() {
				kit.Icon(c, icon.Link, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
				ui.Text(c, link.Title).FontSize(13).TextColor(t.Accent).SingleLine().MinWidth(0).Grow(1)
			}
			if p.webReader.inspecting {
				p.browserBlock(c, fmt.Sprintf("link-%d", i), el, func() {
					ui.Row(c).Height(28).FillWidth().Padding(0, 6).Gap(7).AlignItems(ui.Center).Children(row)
				})
				continue
			}
			b := ui.ButtonBase(c.Key(i)).Label(link.Title).Height(28).FillWidth().Padding(0, 6).Gap(7).AlignItems(ui.Center).
				Radius(6).OnClick(func() { p.browseWorkspaceURL(link.Address) })
			if b.Hovered() || b.FocusVisible() {
				b.Background(t.SurfaceHover)
			}
			kit.Tooltip(c, b, browserReference(link.Address))
			b.Children(row)
		}
	})
}

func (p *NativePage) browserSelection(c *ui.Context, doc webreader.Document, el browserPickedElement) {
	bar := ui.Column(c.Key("browser-element-popover")).Label("Picked element actions").FillWidth().Shrink(0).
		Padding(8, 8, 4, 8).Gap(4).Radius(10).Background(c.Theme().SurfaceHover)
	stack := browserCompact(c, bar, 388)
	summary := func() {
		kind := "段落"
		switch el.Tag {
		case "a":
			kind = "链接"
		case "h1":
			kind = "标题"
		}
		kit.Text(c, kind, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "kind"}).Shrink(0).Tooltip(el.Selector)
		kit.Text(c, strings.TrimSpace(el.Text), kit.TextProps{SingleLine: true, Key: "text"}).MinWidth(0).Grow(1)
	}
	bar.Children(func() {
		if stack {
			ui.Row(c.Key("summary")).FillWidth().Gap(8).Padding(0, 4).AlignItems(ui.Center).Children(summary)
		}
		ui.Row(c.Key("actions")).FillWidth().AlignItems(ui.Center).Gap(6).Children(func() {
			if stack {
				ui.Spacer(c).Grow(1)
			} else {
				summary()
			}
			kit.Button(c, "引用", kit.ButtonProps{Key: "el-cite", Kind: kit.Ghost, OnClick: func() { p.citeBrowserElement(doc, el, false) }}).Label("引用选中元素").Shrink(0)
			kit.Button(c, "问这块", kit.ButtonProps{Key: "el-ask", Kind: kit.Primary, Icon: icon.Chat, OnClick: func() { p.citeBrowserElement(doc, el, true) }}).Label("问选中元素").Shrink(0)
			kit.IconButton(c, icon.Close, "取消选中", kit.IconButtonProps{Key: "el-dismiss", OnClick: func() { p.webReader.picked = nil }}).AlignSelf(ui.Center).Shrink(0)
		})
	})
}
