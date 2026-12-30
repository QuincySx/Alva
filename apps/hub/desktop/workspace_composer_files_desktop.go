//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/egoist/mygo/ui"
)

type workspaceComposerPendingFile struct{ path, problem string }

type composerCaptureSource uint8

const (
	capturePath composerCaptureSource = iota
	captureClipboard
	captureExcerpt
)

// Clipboard text is already in memory; bound interactive capture separately
// from the larger, streamed local-file budget.
const maxWorkspacePastedTextBytes = 8 << 20

func (p *NativePage) captureWorkspacePastedText(text string) bool {
	if len(text) <= view.MaxDraftBytes {
		return false
	}
	if len(text) > maxWorkspacePastedTextBytes {
		p.problem = "粘贴文本超过 8 MiB，请改为添加文件。"
		return true
	}
	if p.busy || p.inputBlocked() || p.workspaces.loading || p.workspaceDeveloperEmpty() {
		p.problem = "当前无法保存剪贴板附件。"
		return true
	}
	p.captureWorkspaceComposerInputs([]string{"pasted-text.txt"}, func(ctx context.Context, scope hub.ComposerDraftScope, _ string) (hub.ComposerFile, error) {
		return p.api().CaptureComposerText(ctx, scope, text)
	}, captureClipboard)
	return true
}

func (p *NativePage) captureWorkspaceComposerFiles() []product.ComposerFileSelection {
	files := append([]product.ComposerFileSelection(nil), p.composerFiles[p.selected]...)
	// Keep the exact displayed recipients across async draft persistence,
	// first-session creation and submission. Never stamp the stored selection.
	s := p.mediaPreview
	if s != nil && s.session == p.selected && s.shownTarget.EngineID != "" {
		for i, sel := range files {
			mime := p.composerFileRecords[sel.ID].MediaType
			if hub.InputMediaKind(mime) == "" {
				continue
			}
			reader, send := s.fallback.Delivery(s.shownInputs, mime)
			files[i].DeliveryFingerprint = hub.MediaDeliveryFingerprint(s.shownTarget, reader, send)
		}
	}
	return files
}
func (p *NativePage) consumeWorkspaceComposerFiles(id string, sent []product.ComposerFileSelection) {
	seen := make(map[product.ComposerFileSelection]bool, len(sent))
	for _, selection := range sent {
		selection.DeliveryFingerprint = ""
		seen[selection] = true
	}
	current := p.composerFiles[id][:0]
	for _, selection := range p.composerFiles[id] {
		if !seen[selection] {
			current = append(current, selection)
		}
	}
	if p.composerFiles != nil {
		p.composerFiles[id] = current
	}
	for _, removed := range sent {
		retained := false
		for _, items := range p.composerFiles {
			for _, selection := range items {
				if selection.ID == removed.ID {
					retained = true
					break
				}
			}
			if retained {
				break
			}
		}
		if !retained {
			delete(p.composerFileRecords, removed.ID)
		}
	}
}
func (p *NativePage) retainWorkspaceComposerFiles(id string, files []hub.ComposerFile) {
	if p.composerFiles == nil {
		p.composerFiles = make(map[string][]product.ComposerFileSelection)
	}
	if p.composerFileRecords == nil {
		p.composerFileRecords = make(map[string]hub.ComposerFile)
	}
	for _, f := range files {
		selection := product.SelectedComposerFile(f)
		duplicate := false
		for _, existing := range p.composerFiles[id] {
			if existing == selection {
				duplicate = true
				break
			}
		}
		if !duplicate {
			p.composerFiles[id] = append(p.composerFiles[id], selection)
		}
		p.composerFileRecords[f.ID] = f
	}
}
func (p *NativePage) workspaceFileCandidateDirectory() string {
	if p.selected != "" && p.detail.Session.ID == p.selected {
		return p.detail.Session.Workspace
	}
	if p.workspace == "" {
		return ""
	}
	canonical, err := filepath.EvalSymlinks(p.workspace)
	if err != nil {
		return p.workspace
	}
	return canonical
}

// captureWorkspaceFilePaths is called after an explicit native selection.
// Busy remains visible until actual captures return; failures preserve earlier
// captures and the entire message, and never delete a selected original.
func (p *NativePage) captureWorkspaceFilePaths(paths []string) {
	p.captureWorkspaceComposerInputs(paths, p.api().CaptureComposerFile, capturePath)
}

// File selection and pasted text share ownership, budgets, pending cards and
// receipt adoption. Failed clipboard captures are retried by pasting again;
// their text is not retained indefinitely in hidden per-session UI state.
func (p *NativePage) captureWorkspaceComposerInputs(paths []string, capture func(context.Context, hub.ComposerDraftScope, string) (hub.ComposerFile, error), source composerCaptureSource) {
	if p.busy || p.inputBlocked() || p.workspaces.loading || p.workspaceDeveloperEmpty() || len(paths) == 0 {
		return
	}
	id, scope, generation := p.selected, p.workspaceComposerDraftScope(), p.generation
	pendingPaths := make(map[string]bool)
	requested := make(map[string]bool, len(paths))
	for _, pending := range p.composerFilePending[id] {
		pendingPaths[pending.path] = true
	}
	for _, path := range paths {
		pendingPaths[path] = true
		requested[path] = true
	}
	if len(p.composerFiles[id])+len(pendingPaths) > 8 {
		p.problem = "每份草稿最多选择 8 个文件。"
		return
	}
	finish := p.referenceOwner.begin()
	if finish == nil {
		return
	}
	if p.composerFilePending == nil {
		p.composerFilePending = make(map[string][]workspaceComposerPendingFile)
	}
	for _, path := range paths {
		exists := false
		for _, pending := range p.composerFilePending[id] {
			if pending.path == path {
				exists = true
				break
			}
		}
		if !exists {
			p.composerFilePending[id] = append(p.composerFilePending[id], workspaceComposerPendingFile{path: path})
		}
	}
	p.busy = true
	p.problem = ""
	go func() {
		var files []hub.ComposerFile
		var capturedPaths []string
		var err error
		for _, path := range paths {
			var f hub.ComposerFile
			f, err = capture(p.ctx, scope, path)
			if err != nil {
				break
			}
			files = append(files, f)
			capturedPaths = append(capturedPaths, path)
		}
		finish()
		p.dispatch(func() {
			p.busy = false
			p.retainWorkspaceComposerFiles(id, files)
			kept := p.composerFilePending[id][:0]
			for _, pending := range p.composerFilePending[id] {
				captured := false
				for _, path := range capturedPaths {
					if pending.path == path {
						captured = true
						break
					}
				}
				if !captured && (source == capturePath || !requested[pending.path]) {
					if err != nil && requested[pending.path] {
						pending.problem = err.Error()
					}
					kept = append(kept, pending)
				}
			}
			p.composerFilePending[id] = kept
			if p.selected != id || p.generation != generation {
				return
			}
			if err != nil {
				p.problem = err.Error() + "；草稿文字和已保存的文件引用保留。"
				if source == captureClipboard {
					p.problem += "请重新粘贴重试。"
				} else if source == captureExcerpt {
					p.problem = err.Error()
				}
			}
			if len(files) > 0 {
				p.markWorkspaceDraftEdited()
			}
		})
	}()
}
func (p *NativePage) workspaceCapturedFileProblem() string {
	if len(p.composerFilePending[p.selected]) != 0 {
		return "所选文件尚未保存。"
	}
	if len(p.composerFiles[p.selected])+len(p.workspaceReferences[p.selected]) > 8 {
		return "每份草稿最多选择 8 个文件，请移除部分引用。"
	}
	for _, selection := range p.composerFiles[p.selected] {
		f, ok := p.composerFileRecords[selection.ID]
		if !ok || f.SHA256 != selection.SHA256 || f.Scope != selection.Scope {
			return "文件引用尚未恢复或已变化，请重新载入草稿；原件保留。"
		}
	}
	return ""
}
func (p *NativePage) buildWorkspaceCapturedFileCards(c *ui.Context) {
	for i, pending := range p.composerFilePending[p.selected] {
		name := filepath.Base(pending.path)
		meta := "待保存"
		if p.busy {
			meta = "正在保存原件…"
		}
		workspaceAttachmentCard(c, fmt.Sprintf("capture-pending-%d", i), name, meta, "file-text", "Remove pending capture "+name, pending.path+" · "+pending.problem, p.busy || p.inputBlocked(), func() {
			items := p.composerFilePending[p.selected]
			p.composerFilePending[p.selected] = append(items[:i], items[i+1:]...)
		})
	}
	if len(p.composerFilePending[p.selected]) != 0 {
		workspaceRetry(c, "retry-file-capture", "重试保存文件", p.busy || p.inputBlocked(), func() {
			var paths []string
			for _, pending := range p.composerFilePending[p.selected] {
				paths = append(paths, pending.path)
			}
			p.captureWorkspaceFilePaths(paths)
		}).Label("Retry captured files")
	}

	pasteNumber := 0
	for _, selection := range p.composerFiles[p.selected] {
		f, ok := p.composerFileRecords[selection.ID]
		name, meta, hint := selection.ID, "引用恢复中", "已保存原件保留"
		if ok {
			if p.composerPictures.entries[selection] != nil {
				p.buildComposerPicture(c, selection, f)
				continue
			}
			kind := workspaceFileMediaFormat(product.WorkspaceResourceBody{Title: f.Name, MediaType: f.MediaType, Binary: !f.Text})
			if f.Text || kind == workspaceFileMediaVideo || kind == workspaceFileMediaAudio {
				title, subtitle := f.Name, formatBytes(f.Bytes)
				if isPastedDraftText(f) {
					pasteNumber++
					title = fmt.Sprintf("文本片段 %d", pasteNumber)
					if hint := p.draftPreviews.hints[selection]; hint != nil && *hint != "" {
						subtitle = *hint
					}
				}
				p.buildDraftPreviewCard(c, selection, f, kind, title, subtitle)
				continue
			}
			name = f.Name
			meta = fmt.Sprintf("已保存 · %d bytes", f.Bytes)
			hint = f.SourcePath + " · " + f.Processing
		}
		workspaceAttachmentCard(c, selection.ID, name, meta, "file-text", "Remove captured file "+name, hint, p.busy || p.inputBlocked(), func() { p.consumeWorkspaceComposerFiles(p.selected, []product.ComposerFileSelection{selection}) })
	}
}

func (p *NativePage) chooseWorkspaceFileCandidate(candidate product.ComposerFileCandidate) {
	if candidate.Kind == "directory" {
		p.picker.explicit = true
		p.picker.query = candidate.Path + string(filepath.Separator)
		p.queryWorkspacePicker(false)
		return
	}
	s := &p.picker
	s.preparing = true
	sequence, scope, id, draft, start, end, explicit := s.sequence, s.scope, p.selected, p.model.Draft, s.start, s.end, s.explicit
	logicalScope := p.workspaceComposerDraftScope()
	ctx := s.requestContext
	if ctx == nil {
		ctx = p.ctx
	}
	finish := p.referenceOwner.begin()
	if finish == nil {
		s.preparing = false
		return
	}
	go func() {
		var f hub.ComposerFile
		var err error
		if candidate.Captured != nil {
			f, err = p.api().ComposerFileRecord(ctx, *candidate.Captured)
		} else {
			f, err = p.api().CaptureComposerFile(ctx, logicalScope, candidate.Path)
		}
		finish()
		p.dispatchWorkspacePicker(ctx, func() {
			if ctx.Err() != nil || !p.picker.open || p.picker.sequence != sequence || p.workspacePickerScope() != scope {
				return
			}
			p.picker.preparing = false
			if err != nil {
				p.picker.problem = err.Error()
				return
			}
			if p.model.Draft != draft || p.workspacePickerBlocked() {
				p.picker.problem = "草稿已变化，文件原件已保存；请检查当前草稿后重新选择。"
				return
			}
			if len(p.composerFiles[id]) >= 8 {
				p.picker.problem = "每份草稿最多选择 8 个文件。"
				return
			}
			p.retainWorkspaceComposerFiles(id, []hub.ComposerFile{f})
			runes := []rune(draft)
			if !explicit && start >= 0 && end >= start && end <= len(runes) {
				p.model.Draft = string(runes[:start]) + string(runes[end:])
				p.picker.caret = start
			}
			p.closeWorkspacePicker()
			p.picker.editor.RequestFocus()
		})
	}()
}
