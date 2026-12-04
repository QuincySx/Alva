// INPUT: Committed bounded file preview data, pinned tab locations and window-local renderers
// OUTPUT: RightPreviewPlugin registration, priority dispatch, raw fallback and enablement
// POS: [L7 Hub UI] Selects a native file reader while file loading stays with the resource owner.
//go:build desktop

package hubdesktop

import (
	"encoding/hex"
	"errors"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
	"path/filepath"
	"slices"
	"strings"
)

type RightPreviewContext struct {
	Tab          hub.WorkspaceTab
	Name         string
	Body         product.WorkspaceResourceBody
	Raw, Finding bool
}
type RightPreviewPlugin struct {
	ID, Name string
	Category UIPluginCategory
	Priority int
	Match    func(RightPreviewContext) bool
	Build    func(*ui.Context, RightPreviewContext) (handled, showProgress bool)
}

func (p *NativePage) RegisterRightPreviewPlugin(v RightPreviewPlugin) error {
	if !hub.ValidUIPluginID(v.ID) || !strings.HasPrefix(v.ID, "preview.") || v.Name == "" || v.Match == nil || v.Build == nil {
		return errors.New("invalid preview plugin")
	}
	if v.Category == "" {
		v.Category = "preview"
	}
	for _, old := range p.previewPlugins {
		if old.ID == v.ID {
			return errors.New("duplicate preview plugin")
		}
	}
	if p.uiPluginSettings.revision != 0 {
		p.disabled[v.ID] = !p.uiPluginSettings.disabled.Enabled(v.ID)
	}
	p.previewPlugins = append(p.previewPlugins, v)
	slices.SortStableFunc(p.previewPlugins, func(a, b RightPreviewPlugin) int {
		if a.Priority > b.Priority {
			return -1
		}
		if a.Priority < b.Priority {
			return 1
		}
		return 0
	})
	return nil
}
func (p *NativePage) RightPreviewPlugins() []UIPluginDescriptor {
	var out []UIPluginDescriptor
	for _, v := range p.previewPlugins {
		out = append(out, UIPluginDescriptor{v.ID, v.Name, v.Category, !p.disabled[v.ID]})
	}
	return out
}
func (p *NativePage) SetRightPreviewPluginEnabled(id string, on bool) bool {
	for _, v := range p.previewPlugins {
		if v.ID == id {
			if on == !p.disabled[id] {
				return true
			}
			p.disabled[id] = !on
			if tab := p.workspaceActiveFilePreview(); tab != nil && (p.resources.loading || v.Match(p.previewContext(tab))) {
				p.resources.mediaPreviewTab = ""
				p.resources.fileMedia.close()
				p.loadWorkspaceFile(true, false, p.resources.raw)
			}
			if p.window != nil {
				p.window.Invalidate()
			}
			return true
		}
	}
	return false
}
func (p *NativePage) previewContext(tab *hub.WorkspaceTab) RightPreviewContext {
	r := &p.resources
	return RightPreviewContext{*tab, workspacePreviewPath(tab), r.page.Body, r.raw, r.find && r.findQuery != ""}
}
func (p *NativePage) firstPreview(x RightPreviewContext) string {
	for _, v := range p.previewPlugins {
		if !p.disabled[v.ID] && v.Match(x) {
			return v.ID
		}
	}
	return ""
}
func (p *NativePage) renderFilePreview(c *ui.Context, x RightPreviewContext) bool {
	// Media work belongs to the renderer that handled the frame. A higher
	// priority plugin can match a format and still decline this particular file.
	var mediaTab string
	var documentVisible bool
	defer func() {
		if !documentVisible {
			p.clearWorkspaceDocument()
		}
		if p.resources.mediaPreviewTab != mediaTab {
			p.resources.mediaPreviewTab = mediaTab
			p.syncWorkspaceFileMedia()
		}
	}()
	for _, v := range p.previewPlugins {
		if p.disabled[v.ID] || !v.Match(x) || x.Raw && v.ID != "preview.binary" && v.ID != "preview.code" {
			continue
		}
		if handled, progress := v.Build(c, x); handled {
			documentVisible = v.ID == "preview.pdf" || v.ID == "preview.excel"
			if v.ID == "preview.media" || v.ID == "preview.image" {
				mediaTab = x.Tab.ID
			}
			return progress
		}
	}
	p.buildPreviewSource(c, x)
	return true
}
func (p *NativePage) buildPreviewSource(c *ui.Context, x RightPreviewContext) {
	if x.Body.Binary {
		if len(x.Body.Data) == 0 {
			workspaceControlButton(c, "raw-bytes", "查看原始内容", "secondary", false).OnClick(func() { p.loadWorkspaceFile(false, false, true) })
			return
		}
		p.workspaceResourceCode(c, hex.Dump(x.Body.Data), "", nil)
		return
	}
	raw := p.resources.raw
	p.resources.raw = true
	defer func() { p.resources.raw = raw }()
	p.buildFileReadingSurface(c, x, false)
}
func (p *NativePage) buildFileReadingSurface(c *ui.Context, x RightPreviewContext, document bool) {
	s := p.workspaceResourceSession()
	ui.Column(c.Key("file-body")).Label("Resource contents").FillWidth().Grow(1).MinHeight(0).Children(func() {
		build := func() { p.buildWorkspaceResourceBody(c, s, &x.Tab, p.resources.page) }
		if document {
			p.resources.code = nil
			ui.Scroll(c.Key("document")).TrackScroll(s.scroll[x.Tab.ID]).FillWidth().Grow(1).MinHeight(0).Padding(16).Children(build)
		} else {
			build()
		}
	})
}
func (p *NativePage) bindPreviewPlugins() {
	for _, v := range []RightPreviewPlugin{
		{ID: "preview.excel", Name: "Excel", Priority: 45, Match: func(x RightPreviewContext) bool {
			ext := strings.ToLower(filepath.Ext(x.Name))
			return !x.Raw && (ext == ".xlsx" || ext == ".xls" || ext == ".xlsm")
		}, Build: p.buildExcelPreview},
		{ID: "preview.pdf", Name: "PDF", Priority: 45, Match: func(x RightPreviewContext) bool {
			return !x.Raw && (strings.HasSuffix(strings.ToLower(x.Name), ".pdf") || x.Body.MediaType == "application/pdf")
		}, Build: p.buildPDFPreview},
		{ID: "preview.media", Name: "媒体", Priority: 50, Match: func(x RightPreviewContext) bool {
			k := workspaceFileMediaFormat(x.Body)
			return !x.Raw && (k == workspaceFileMediaAudio || k == workspaceFileMediaVideo)
		}, Build: func(c *ui.Context, x RightPreviewContext) (bool, bool) {
			p.buildWorkspaceFileMedia(c, &x.Tab)
			return true, false
		}},
		{ID: "preview.image", Name: "图片", Priority: 40, Match: func(x RightPreviewContext) bool { return !x.Raw && workspaceFileIsImage(x.Body) }, Build: func(c *ui.Context, x RightPreviewContext) (bool, bool) {
			p.buildWorkspaceFileImage(c, &x.Tab)
			return true, false
		}},
		{ID: "preview.binary", Name: "二进制", Priority: 30, Match: func(x RightPreviewContext) bool { return x.Body.Binary }, Build: func(c *ui.Context, x RightPreviewContext) (bool, bool) {
			return true, p.buildWorkspaceFileBinary(c, &x.Tab)
		}},
		{ID: "preview.markdown", Name: "Markdown", Priority: 20, Match: func(x RightPreviewContext) bool { return !x.Raw && !x.Finding && workspaceFileMarkdown(x.Name, x.Body) }, Build: func(c *ui.Context, x RightPreviewContext) (bool, bool) {
			p.buildFileReadingSurface(c, x, true)
			return true, true
		}},
		{ID: "preview.code", Name: "源码", Priority: 0, Match: func(x RightPreviewContext) bool { return !x.Body.Binary }, Build: func(c *ui.Context, x RightPreviewContext) (bool, bool) { p.buildPreviewSource(c, x); return true, true }},
	} {
		if err := p.RegisterRightPreviewPlugin(v); err != nil {
			panic(err)
		}
	}
}
