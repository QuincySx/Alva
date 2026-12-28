//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/smallpen"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// All instance choices are window-local. A page and a component share the
// same isolated document host, never the same selection or document key.
type smallPenInspector struct {
	tab                   int
	pageHTML              bool
	compView              int
	actualSize, flipTheme bool
	instance              *smallpen.ComponentInfo
	values                []string
}

func (s *workspaceSmallPenPanelState) clearPreview() {
	if s.previewCancel != nil {
		s.previewCancel()
		s.previewCancel = nil
	}
	s.previewGen++
	s.previewKey, s.previewHTML, s.previewErr = "", "", ""
	s.previewLoading = false
	if h := s.htmlPreview; h != nil {
		h.stop()
	}
}

func (s *workspaceSmallPenPanelState) syncInspector() {
	if s.inspector.tab != s.activeTab {
		if s.inspector.tab == 0 && s.htmlPreview != nil {
			s.inspector.pageHTML = s.htmlPreview.modeHTML
		}
		s.clearPreview()
		s.inspector.tab = s.activeTab
		if s.activeTab == 0 && s.htmlPreview != nil {
			s.htmlPreview.modeHTML = s.inspector.pageHTML
		}
	}
}

func (v *smallPenInspector) resetInstance(comp *smallpen.ComponentInfo) {
	v.instance = comp
	v.values = make([]string, len(comp.Props))
	for i, p := range comp.Props {
		if len(p.Values) > 0 {
			v.values[i] = p.Values[0]
		}
	}
}

// A fresh copy is passed to the render worker. An in-flight render cannot
// read a later edit or publish a stale document into another preview.
func (v *smallPenInspector) options(dark, component bool) smallpen.PreviewOptions {
	opt := smallpen.PreviewOptions{Dark: dark != v.flipTheme, ActualSize: v.actualSize, Component: component}
	if component && v.instance != nil {
		opt.Props = make(map[string]string, len(v.values))
		for i, p := range v.instance.Props {
			opt.Props[p.Name] = v.values[i]
		}
	}
	return opt
}

func (p workspaceSmallPenPanel) loadSmallPenPreview(s *workspaceSmallPenPanelState, rel string, opt smallpen.PreviewOptions) {
	root, pkg := s.root, s.selectedPkg
	if root == "" || pkg == "" || rel == "" {
		return
	}
	key := fmt.Sprintf("%q/%q/%t/%t/%t/%q", pkg, rel, opt.Component, opt.Dark, opt.ActualSize, opt.Props)
	if key == s.previewKey {
		return
	}
	if s.previewCancel != nil {
		s.previewCancel()
	}
	ctx, cancel := context.WithCancel(p.host.Context())
	s.previewCancel = cancel
	s.previewGen++
	gen := s.previewGen
	s.previewKey, s.previewHTML, s.previewErr = key, "", ""
	s.previewLoading = true
	go func() {
		defer cancel()
		if ctx.Err() != nil {
			return
		}
		doc, err := smallpen.RenderPreview(root, pkg, rel, opt)
		if ctx.Err() != nil {
			return
		}
		p.host.Dispatch(func() {
			if s.previewGen != gen || s.root != root || s.selectedPkg != pkg {
				return
			}
			s.previewCancel = nil
			s.previewLoading = false
			if err != nil {
				s.previewErr = err.Error()
				if s.htmlPreview != nil {
					s.htmlPreview.deactivate(false)
				}
				return
			}
			s.previewHTML = doc
		})
	}()
}

func (v *smallPenInspector) previewControls(c *ui.Context) {
	glyph, label := kiticon.Moon, "深色预览"
	if c.Theme().Dark != v.flipTheme {
		glyph, label = kiticon.Sun, "浅色预览"
	}
	kit.IconButton(c, glyph, label, kit.IconButtonProps{Key: "appearance", OnClick: func() { v.flipTheme = !v.flipTheme }})
	sizeLabel := "按原尺寸查看"
	if v.actualSize {
		sizeLabel = "适应宽度"
	}
	kit.IconButton(c, kiticon.Expand, sizeLabel, kit.IconButtonProps{Key: "scale", Selected: v.actualSize, OnClick: func() { v.actualSize = !v.actualSize }})
}

func (p workspaceSmallPenPanel) smallPenCanvas(c *ui.Context, s *workspaceSmallPenPanelState, title, rel string, component bool) {
	h := s.htmlPreview
	if h == nil {
		return
	}
	h.modeHTML = true
	p.loadSmallPenPreview(s, rel, s.inspector.options(c.Theme().Dark, component))
	if s.previewHTML != "" && (h.activeDoc != s.previewHTML || h.state == htmlIdle) {
		h.ensureDocument(s.previewHTML)
	}
	t := c.Theme()
	if s.previewHTML != "" && h.state == htmlLive && h.livePage != nil {
		ui.WebView(c.Key("preview:"+rel), h.livePage.view()).Label("Plugin HTML live " + title).
			FillWidth().Grow(1).MinHeight(0).Radius(theme.RadiusCtrl)
		return
	}
	ui.Column(c.Key("preview-placeholder")).FillWidth().Grow(1).MinHeight(0).Gap(6).
		Background(workspacePalette(c).subtle).Radius(theme.RadiusCtrl).AlignItems(ui.Center).Justify(ui.Center).Padding(8).Children(func() {
		problem := s.previewErr
		if s.previewHTML != "" && h.state == htmlFailed {
			problem = h.problem
		}
		if problem == "" {
			kit.Icon(c, kiticon.Image, kit.IconProps{Tone: kit.ToneSecondary, Key: "loading"})
			ui.Text(c, "正在渲染 "+title).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
			return
		}
		ui.Text(c, problem).FontSize(workspaceFontCaption).TextColor(t.Danger).Role(ui.RoleStatus).Wrap()
		kit.Button(c, "重试预览", kit.ButtonProps{Key: "retry", Kind: kit.Ghost, Icon: kiticon.Refresh, OnClick: func() { s.clearPreview(); h.modeHTML = true }})
	})
}

func (p workspaceSmallPenPanel) smallPenProps(c *ui.Context, s *workspaceSmallPenPanelState, comp *smallpen.ComponentInfo) {
	v := &s.inspector
	if v.instance != comp {
		v.resetInstance(comp)
	}
	if len(comp.Props) == 0 {
		return
	}
	_, height := c.Size()
	ui.Scroll(c.Key("props:" + comp.RelPath)).Label("组件参数").FillWidth().MaxHeight(min(176, height*.25)).Shrink(0).Children(func() {
		ui.Row(c.Key("fields")).FillWidth().Wrap().Gap(8).Children(func() {
			for i, pr := range comp.Props {
				label := pr.Name
				ui.Column(c.Key(i)).Width(109).Grow(1).Gap(4).Children(func() {
					ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).SingleLine().Tooltip(label)
					if len(pr.Values) == 0 {
						workspaceControlInput(c, "value", &v.values[i]).Label("组件参数 " + label).FillWidth()
						return
					}
					opts := make([]kit.Option[string], len(pr.Values))
					for j, val := range pr.Values {
						opts[j] = kit.Option[string]{Value: val, Label: val}
					}
					kit.Select(c, &v.values[i], opts, kit.SelectProps{Key: "value", Label: "组件参数 " + label, PopupMaxHeight: 252}).FillWidth().MinWidth(0)
				})
			}
		})
	})
}

func (p workspaceSmallPenPanel) smallPenFeedback(c *ui.Context, s *workspaceSmallPenPanelState, target string) {
	ui.Row(c.Key("feedback")).FillWidth().Shrink(0).Padding(8, 12).Gap(8).AlignItems(ui.Center).Children(func() {
		kit.Input(c, &s.feedbackDraft, kit.InputProps{Key: "draft", Label: "设计反馈", Placeholder: "输入修改意见…"}).Grow(1).MinWidth(0)
		kit.Button(c, "发回给 Agent", kit.ButtonProps{Key: "stage", Kind: kit.Ghost, OnClick: func() {
			draft := s.feedbackDraft
			if s.activeTab == 1 && s.inspector.compView == 0 && s.inspector.instance != nil {
				var params []string
				for i, pr := range s.inspector.instance.Props {
					params = append(params, pr.Name+"="+s.inspector.values[i])
				}
				if len(params) > 0 {
					draft = strings.TrimSpace(strings.Join(params, " · ") + "\n" + draft)
				}
			}
			msg := smallpen.FormatFeedback(s.packageDisplayName(), target, s.openReviewsForTarget(target), draft)
			if p.host.StageDraft(msg) {
				s.feedbackDraft = ""
			}
		}}).Shrink(0)
	})
}
