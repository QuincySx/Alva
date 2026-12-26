//go:build desktop

package hubdesktop

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

// RightPanelHost is the narrow host capability interface exposed to compiled
// feature panels (ailoom, smallpen, artideck) so plugin panels do not depend
// on NativePage's full desktop state struct.
type RightPanelHost interface {
	Context() context.Context
	Dispatch(fn func())
	Invalidate()
	WorkspaceRoot() string
	StageDraft(text string) bool
	WatchDirectories(ctx context.Context, sessionID, branchID string, dirs []string, notify func([]string)) error
	OpenTab(tab hub.WorkspaceTab, preserveWidth bool)
	ResourceSessionLoaded() bool
	Unavailable(kind string) bool
	IsDark() bool
	StaticHTMLPreviewOpener() htmlPreviewOpener
	NewHTMLPreview(open htmlPreviewOpener) *pluginHTMLPreview
	SubmitArtifactFeedback(ctx context.Context, req product.ArtifactFeedbackSubmitRequest) (product.ArtifactFeedbackSubmitResult, error)
	SessionID() string
	BranchID() string
	CanSubmitFeedback() bool
	IsBusy() bool
}

type nativePagePanelHost struct {
	page *NativePage
}

func (p *NativePage) rightPanelHost() RightPanelHost {
	return nativePagePanelHost{page: p}
}

func (h nativePagePanelHost) Context() context.Context {
	if h.page == nil || h.page.ctx == nil {
		return context.Background()
	}
	return h.page.ctx
}

func (h nativePagePanelHost) Dispatch(fn func()) {
	if h.page == nil || fn == nil {
		return
	}
	h.page.dispatch(fn)
}

func (h nativePagePanelHost) Invalidate() {
	if h.page != nil && h.page.window != nil {
		h.page.window.Invalidate()
	}
}

func (h nativePagePanelHost) WorkspaceRoot() string {
	if h.page == nil {
		return ""
	}
	return h.page.workspacePluginRoot()
}

func (h nativePagePanelHost) StageDraft(text string) bool {
	if h.page == nil {
		return false
	}
	return h.page.workspacePluginStageDraft(text)
}

func (h nativePagePanelHost) WatchDirectories(ctx context.Context, sessionID, branchID string, dirs []string, notify func([]string)) error {
	if h.page == nil {
		return errors.New("panel host unavailable")
	}
	return h.page.api().WatchWorkspaceDirectories(ctx, sessionID, branchID, dirs, notify)
}

func (h nativePagePanelHost) OpenTab(tab hub.WorkspaceTab, preserveWidth bool) {
	if h.page == nil {
		return
	}
	h.page.openWorkspaceResourceTab(tab, preserveWidth)
}

func (h nativePagePanelHost) ResourceSessionLoaded() bool {
	if h.page == nil {
		return false
	}
	s := h.page.workspaceResourceSession()
	return s != nil && s.loaded
}

func (h nativePagePanelHost) Unavailable(kind string) bool {
	if h.page == nil {
		return true
	}
	return h.page.resourcePanels.unavailable(kind)
}

func (h nativePagePanelHost) IsDark() bool {
	if h.page == nil {
		return false
	}
	return h.page.preferences.base.Theme == "dark"
}

func (h nativePagePanelHost) StaticHTMLPreviewOpener() htmlPreviewOpener {
	if h.page != nil && h.page.window != nil {
		return newMyGoStaticHTMLPreviewOpener(h.page.window)
	}
	return nil
}

func (h nativePagePanelHost) NewHTMLPreview(open htmlPreviewOpener) *pluginHTMLPreview {
	return newPluginHTMLPreview(h.page, open)
}

func (h nativePagePanelHost) SubmitArtifactFeedback(ctx context.Context, req product.ArtifactFeedbackSubmitRequest) (product.ArtifactFeedbackSubmitResult, error) {
	if h.page == nil || h.page.api().Operations == nil {
		return product.ArtifactFeedbackSubmitResult{}, errors.New("artifact feedback operations unavailable")
	}
	return h.page.api().SubmitArtifactFeedback(ctx, req)
}

func (h nativePagePanelHost) SessionID() string {
	if h.page == nil || h.page.selected == "" || h.page.detail.Session.ID != h.page.selected {
		return ""
	}
	return h.page.selected
}

func (h nativePagePanelHost) BranchID() string {
	if h.page == nil {
		return ""
	}
	return h.page.transcriptBinding().branch
}

func (h nativePagePanelHost) CanSubmitFeedback() bool {
	if h.page == nil {
		return false
	}
	return h.page.api().Operations != nil && h.page.selected != ""
}

func (h nativePagePanelHost) IsBusy() bool {
	if h.page == nil {
		return false
	}
	return h.page.busy || h.page.workspaces.loading
}

func isBuiltinFeaturePanelID(id string) bool {
	switch id {
	case workspaceAiloomPanelID, workspaceSmallPenPanelID, workspaceArtideckPanelID:
		return true
	default:
		return false
	}
}

// OmitBuiltinFeaturePanels removes the optional builtin feature panels
// (ailoom, smallpen, artideck) from this page after stopping their observers.
func (p *NativePage) OmitBuiltinFeaturePanels() {
	if p == nil {
		return
	}
	kept := p.resourcePanels[:0]
	for _, panel := range p.resourcePanels {
		if isBuiltinFeaturePanelID(panel.id) {
			if panel.stop != nil {
				panel.stop()
			}
			continue
		}
		kept = append(kept, panel)
	}
	p.resourcePanels = kept
	if p.window != nil {
		p.window.Invalidate()
	}
}

// NewMinimalNativePage builds a NativePage with optional builtin feature panels
// (ailoom, smallpen, artideck) omitted while keeping core workspace panels intact.
func NewMinimalNativePage(service *product.HubService) *NativePage {
	p := NewNativePage(service)
	p.OmitBuiltinFeaturePanels()
	return p
}
