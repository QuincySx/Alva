// INPUT: Explicit native clipboard/file-drop gestures, MyGo transfer formats and shared composer capture owner.
// OUTPUT: Bounded pasted PNG/local file capture and Composer-only copy-drop registration.
// POS: [L7 Hub UI] Gestures add durable references without sending; clipboard bytes never enter persistent UI state.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

const maxWorkspaceClipboardImageBytes = 20 << 20
const maxWorkspaceClipboardFileListBytes = 64 << 10

func (p *NativePage) workspaceComposerTransferBlocked() bool {
	if p.busy || p.inputBlocked() || p.workspaceComposerRunning() || p.workspaces.loading || p.workspaceDeveloperEmpty() || p.workspaceComposerLoading() {
		return true
	}
	if p.Service.ComposerDrafts != nil {
		e := p.durableDrafts.entries[p.workspaceComposerDraftScope()]
		return e != nil && (e.loading || e.problem != "")
	}
	return false
}

func (p *NativePage) workspaceTransferCapacity() int {
	return 8 - len(p.composerFiles[p.selected]) - len(p.composerFilePending[p.selected]) - len(p.workspaceReferences[p.selected])
}

func (p *NativePage) captureWorkspaceClipboard(services ui.Services, text string) bool {
	formats := services.ClipboardFormats()
	format := transfer.Format("")
	if slices.Contains(formats, transfer.FileList) {
		format = transfer.FileList
	} else if slices.Contains(formats, transfer.PNG) {
		format = transfer.PNG
	}
	if format == "" {
		return p.captureWorkspacePastedText(text)
	}
	if p.workspaceComposerTransferBlocked() {
		p.problem = "当前状态暂不能添加附件，请稍后重新粘贴。草稿已保留。"
		return true
	}
	if p.workspaceTransferCapacity() <= 0 {
		p.problem = "每份草稿最多选择 8 个文件，请先移除部分引用。"
		return true
	}
	data := services.ReadClipboardData(format)
	if format == transfer.FileList {
		p.captureWorkspaceFileTransfer(data)
		return true
	}
	items := data.Items()
	if len(items) == 0 || len(items) > p.workspaceTransferCapacity() {
		p.problem = "没有可用图片或图片数量超限，请检查后重新粘贴。草稿已保留。"
		return true
	}
	images := make(map[string][]byte, len(items))
	var names []string
	total := 0
	for i, item := range items {
		raw, err := item.Read(transfer.PNG)
		if err != nil || len(raw) == 0 {
			p.problem = "无法读取剪贴板图片，请重新复制后粘贴。草稿已保留。"
			return true
		}
		if len(raw) > maxWorkspaceClipboardImageBytes-total {
			p.problem = "一次粘贴的图片总量不能超过 20 MiB，请改为添加文件。草稿已保留。"
			return true
		}
		total += len(raw)
		name := fmt.Sprintf("pasted-image-%d.png", i+1)
		names = append(names, name)
		images[name] = raw
	}
	p.captureWorkspaceComposerInputs(names, func(ctx context.Context, scope hub.ComposerDraftScope, name string) (hub.ComposerFile, error) {
		return p.Service.CaptureComposerImage(ctx, scope, images[name])
	}, false)
	return true
}

func (p *NativePage) captureWorkspaceFileTransfer(data transfer.Data) {
	raw, err := data.Read(transfer.FileList)
	if err != nil || len(raw) == 0 || len(raw) > maxWorkspaceClipboardFileListBytes {
		p.problem = "本地文件列表不可用或过大，请重新选择文件。草稿已保留。"
		return
	}
	paths, err := data.Files()
	if err != nil {
		p.problem = "无法读取本地文件列表，请重新选择文件。草稿已保留。"
		return
	}
	p.captureWorkspaceTransferPaths(paths)
}

func (p *NativePage) captureWorkspaceTransferPaths(paths []string) {
	if p.workspaceComposerTransferBlocked() {
		return
	}
	var unique []string
	total := 0
	for _, path := range paths {
		total += len(path)
		if total > maxWorkspaceClipboardFileListBytes || !filepath.IsAbs(path) || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
			p.problem = "请添加有效的本地绝对文件路径。草稿已保留。"
			return
		}
		if !slices.Contains(unique, path) {
			unique = append(unique, path)
		}
		if len(unique) > p.workspaceTransferCapacity() {
			p.problem = "每份草稿最多选择 8 个文件，请先移除部分引用。"
			return
		}
	}
	if len(unique) == 0 {
		p.problem = "没有可用的本地文件；目录和远程链接不会自动导入。"
		return
	}
	p.captureWorkspaceFilePaths(unique)
}

func (p *NativePage) buildWorkspaceComposerDrop(editor ui.Element) bool {
	if p.workspaceComposerTransferBlocked() || p.workspaceTransferCapacity() <= 0 {
		return false
	}
	options := transfer.DropOptions{Formats: []transfer.Format{transfer.FileList}, Operations: transfer.Copy}
	_, nativeOver := ui.DataDragOver(editor, options)
	legacyOver := editor.FileDragOver()
	paths := editor.DroppedFiles()
	if dropped, ok := ui.DropData(editor, options); ok {
		p.captureWorkspaceFileTransfer(dropped.Data)
	} else if len(paths) != 0 {
		p.captureWorkspaceTransferPaths(paths)
	}
	return nativeOver || legacyOver
}
