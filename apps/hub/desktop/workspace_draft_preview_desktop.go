// INPUT: Active draft selections, authenticated file pages and native dialog controls.
// OUTPUT: Distinct pasted snippets, bounded UTF-8 pages and local media playback from the selected original.
// POS: [L7 Hub UI] Local draft inspection has its own lifetime and never changes model input.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type draftPreviewState struct {
	scope   hub.ComposerDraftScope
	hints   map[product.ComposerFileSelection]*string
	ctx     context.Context
	cancel  context.CancelFunc
	open    *draftFilePreview
	visible bool
}

type draftFilePreview struct {
	selection                    product.ComposerFileSelection
	title                        string
	size                         int64
	ctx                          context.Context
	cancel                       context.CancelFunc
	offsets                      []int64
	next                         int64
	body, problem                string
	editing, saving, focusEditor bool
	edited                       string
	loading                      bool
	media                        workspaceFileMediaState
}

func (s *draftPreviewState) close() {
	if s.open != nil {
		s.open.cancel()
		s.open.media.close()
		s.open = nil
	}
}

func (s *draftPreviewState) clear() {
	s.close()
	if s.cancel != nil {
		s.cancel()
	}
	*s = draftPreviewState{}
}

func isPastedDraftText(f hub.ComposerFile) bool {
	return f.Text && f.Name == "pasted-text.txt" && filepath.Base(f.SourcePath) == f.OriginalKey && filepath.Base(filepath.Dir(f.SourcePath)) == f.ID
}

func (p *NativePage) syncDraftPreviews() {
	s := &p.draftPreviews
	scope := p.workspaceComposerDraftScope()
	if s.scope != scope {
		s.clear()
		s.scope = scope
	}
	s.visible = true
	files := p.composerFiles[p.selected]
	if s.open != nil && !slices.Contains(files, s.open.selection) {
		s.close()
	}
	for sel := range s.hints {
		if !slices.Contains(files, sel) {
			delete(s.hints, sel)
		}
	}
	for _, sel := range files {
		if !isPastedDraftText(p.composerFileRecords[sel.ID]) || s.hints[sel] != nil {
			continue
		}
		finish := p.referenceOwner.begin()
		if finish == nil {
			return
		}
		if s.hints == nil {
			s.hints = make(map[product.ComposerFileSelection]*string)
			s.ctx, s.cancel = context.WithCancel(p.ctx)
		}
		ctx, hint := s.ctx, new(string)
		s.hints[sel] = hint
		go func() {
			defer finish()
			page, err := p.Service.ReadComposerFile(ctx, sel, false, 0, 384)
			if err != nil {
				return
			}
			prefix := strings.TrimSpace(strings.ToValidUTF8(string(page.Data), ""))
			line, _, _ := strings.Cut(prefix, "\n")
			runes := []rune(strings.Join(strings.Fields(line), " "))
			if len(runes) > 56 {
				runes = append(runes[:56], '…')
			}
			p.dispatch(func() {
				if s.hints[sel] == hint {
					*hint = string(runes)
				}
			})
		}()
	}
}

func (p *NativePage) buildDraftPreviewCard(c *ui.Context, sel product.ComposerFileSelection, f hub.ComposerFile, kind workspaceFileMediaKind, title, subtitle string) {
	card := c.Key("draft-file-" + f.ID)
	// Size from the stable title so a late first-line hint never reflows the draft.
	titleWidth, _ := c.MeasureText(0, ui.Span{Text: title, Font: c.Theme().Font, Size: workspaceFontBody})
	controls := workspaceIconControlSize + workspaceIconSize + 4*theme.Space2
	width := min(float32(236), max(float32(144), titleWidth+controls))
	ui.Row(card).Label("Attachment " + f.Name).Width(width).MaxWidthPercent(100).MinWidth(0).AlignItems(ui.Center).Children(func() {
		kit.ListRow(card, "预览"+title, kit.ListRowProps{Key: "open", Description: subtitle, Content: func() {
			glyph := icon.File
			switch kind {
			case workspaceFileMediaAudio:
				glyph = icon.Volume
			case workspaceFileMediaVideo:
				glyph = icon.Play
			}
			kit.Icon(card, glyph, kit.IconProps{Small: true})
			ui.Column(card).MinWidth(0).Grow(1).Children(func() {
				ui.Text(card, title).SingleLine().FontSize(workspaceFontBody)
				ui.Text(card, subtitle).SingleLine().FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
			})
		}, OnClick: func() {
			s := &p.draftPreviews
			s.close()
			ctx, cancel := context.WithCancel(p.ctx)
			v := &draftFilePreview{selection: sel, title: title, size: f.Bytes, ctx: ctx, cancel: cancel, offsets: []int64{0}}
			s.open = v
			v.media.key.kind = kind
			if kind != workspaceFileMediaNone {
				p.openDraftMedia(v)
			} else {
				p.readDraftTextPage(v)
			}
		}}).Width(0).Grow(1).MinWidth(0).Tooltip(title + " · " + subtitle)
		remove := "Remove captured file " + f.Name
		if isPastedDraftText(f) {
			remove = "移除" + title
		}
		workspaceIconAction(card, "remove", remove, "x").Tooltip("移除" + title).Disabled(p.busy || p.inputBlocked()).OnClick(func() {
			p.consumeWorkspaceComposerFiles(p.selected, []product.ComposerFileSelection{sel})
			p.markWorkspaceDraftEdited()
		})
	})
}

func (p *NativePage) readDraftTextPage(v *draftFilePreview) {
	finish := p.referenceOwner.begin()
	if finish == nil {
		return
	}
	offset := v.offsets[len(v.offsets)-1]
	v.loading, v.problem = true, ""
	go func() {
		defer finish()
		page, err := p.Service.ReadComposerFile(v.ctx, v.selection, false, offset, 4096)
		data := page.Data
		// Page boundaries are byte offsets; carry an incomplete final rune into the next page.
		if err == nil && page.NextOffset < v.size {
			for i := 0; i < utf8.UTFMax-1 && !utf8.Valid(data); i++ {
				data = data[:len(data)-1]
			}
		}
		p.dispatch(func() {
			if p.draftPreviews.open != v {
				return
			}
			v.loading = false
			if err != nil {
				v.problem = "无法读取这份文本"
				return
			}
			v.body, v.next = string(data), offset+int64(len(data))
		})
	}()
}

// Replace only the displayed range. Previously sent turns can still read their immutable original.
func (p *NativePage) saveDraftTextPage(v *draftFilePreview) {
	if v.saving || !v.editing || !isPastedDraftText(p.composerFileRecords[v.selection.ID]) {
		return
	}
	size := v.size - int64(len(v.body)) + int64(len(v.edited))
	if size <= 0 || size > maxWorkspacePastedTextBytes || !utf8.ValidString(v.edited) || strings.ContainsRune(v.edited, 0) {
		v.problem = "请保留有效文本，整份片段上限为 8 MiB"
		return
	}
	finish := p.referenceOwner.begin()
	if finish == nil {
		return
	}
	v.saving = true
	start, end, replacement := v.offsets[len(v.offsets)-1], v.next, v.edited
	scope := p.workspaceComposerDraftScope()
	go func() {
		defer finish()
		data, err := readComposerPreviewBytes(v.ctx, p.Service, v.selection, v.size)
		var file hub.ComposerFile
		if err == nil {
			var text strings.Builder
			text.Grow(int(size))
			text.Write(data[:start])
			text.WriteString(replacement)
			text.Write(data[end:])
			file, err = p.Service.CaptureComposerText(v.ctx, scope, text.String())
		}
		p.dispatch(func() {
			if p.draftPreviews.open != v || p.workspaceComposerDraftScope() != scope {
				return
			}
			v.saving = false
			if err != nil {
				v.problem = "保存失败：" + err.Error()
				return
			}
			files := p.composerFiles[p.selected]
			index := slices.Index(files, v.selection)
			if index < 0 {
				return
			}
			files[index] = product.SelectedComposerFile(file)
			p.composerFileRecords[file.ID] = file
			p.markWorkspaceDraftEdited()
			p.draftPreviews.close()
			p.durableDrafts.restoreSelection = true
			p.picker.editor.RequestFocus()
		})
	}()
}

func (p *NativePage) buildDraftPreviewDialog(c *ui.Context) {
	v := p.draftPreviews.open
	if v == nil {
		return
	}
	closeDialog := func() {
		p.draftPreviews.close()
		p.durableDrafts.restoreSelection = true
		p.picker.editor.RequestFocus()
	}
	open := true
	segment := len(v.offsets)
	m := &v.media
	m.checkPlayback()
	if m.video != nil && !m.video.Ready() {
		c.After(100 * time.Millisecond)
	}
	props := kit.DialogProps{Label: "附件预览", Width: 760, Height: 520, BodyKey: fmt.Sprintf("%s-%d", v.selection.ID, segment), OnDismiss: closeDialog}
	props.Header = func() { kit.DialogHeader(c, v.title, formatBytes(v.size), closeDialog) }
	if m.key.kind == workspaceFileMediaAudio {
		props.Height = 156
	}
	editable := isPastedDraftText(p.composerFileRecords[v.selection.ID])
	if m.player != nil {
		props.Footer = func() { m.buildControls(c) }
	} else if m.key.kind == workspaceFileMediaNone && (editable || segment > 1 || (!v.loading && v.next < v.size && v.problem == "")) {
		props.Footer = func() {
			kit.DialogFooter(c, func() {
				if v.editing {
					kit.Button(c, "取消编辑", kit.ButtonProps{Kind: kit.Ghost, Disabled: v.saving, OnClick: func() { v.editing = false; v.edited = ""; v.problem = "" }})
					kit.Button(c, "保存修改", kit.ButtonProps{Kind: kit.Primary, Disabled: v.saving || v.edited == v.body, OnClick: func() { p.saveDraftTextPage(v) }})
					return
				}
				if editable {
					kit.Button(c, "编辑本段", kit.ButtonProps{Kind: kit.Secondary, Disabled: v.loading || v.problem != "", OnClick: func() { v.edited = v.body; v.editing = true; v.focusEditor = true }})
				}
				if segment == 1 && v.next >= v.size {
					return
				}
				kit.Button(c, "上一段", kit.ButtonProps{Kind: kit.Ghost, Disabled: v.loading || segment == 1, OnClick: func() { v.offsets = v.offsets[:segment-1]; p.readDraftTextPage(v) }})
				kit.Button(c, "下一段", kit.ButtonProps{Kind: kit.Ghost, Disabled: v.loading || v.next >= v.size || v.problem != "", OnClick: func() { v.offsets = append(v.offsets, v.next); p.readDraftTextPage(v) }})
			})
		}
	}
	_, availableHeight := c.Size()
	kit.Dialog(c.Key("draft-file-preview"), &open, props, func() {
		switch {
		case v.editing:
			editor := workspaceControlTextArea(c, "edit-draft-snippet", &v.edited).Label("片段正文").FillWidth().Height(240).Disabled(v.saving)
			if v.focusEditor {
				editor.Focus()
				v.focusEditor = false
			}
			if v.problem != "" {
				ui.Text(c, v.problem)
			}
		case v.loading:
			ui.Text(c, "正在打开…")
		case m.problem != "":
			ui.Text(c, m.problem)
		case m.video != nil:
			ui.Video(c.Key("draft-video"), m.video).Label("草稿视频画面").FillWidth().Height(max(80, min(float32(365), availableHeight-196))).Fit(ui.Contain)
		case v.problem != "":
			ui.Text(c, v.problem)
		case m.key.kind == workspaceFileMediaNone:
			ui.Text(c, v.body).Selectable().FillWidth().Wrap()
		}
	})
}

func readComposerPreviewBytes(ctx context.Context, svc *product.HubService, sel product.ComposerFileSelection, size int64) ([]byte, error) {
	data := make([]byte, 0, int(size))
	for int64(len(data)) < size {
		offset := int64(len(data))
		page, err := svc.ReadComposerFile(ctx, sel, false, offset, hub.ComposerFileReadBytes)
		if err != nil {
			return nil, err
		}
		if page.NextOffset <= offset || page.NextOffset > size || page.NextOffset-offset != int64(len(page.Data)) {
			return nil, hub.ErrComposerFileChanged
		}
		data = append(data, page.Data...)
	}

	return data, nil
}

func (p *NativePage) openDraftMedia(v *draftFilePreview) {
	if v.size > projectfiles.MaxMediaPreviewBytes {
		v.problem = "超过 128 MiB 的媒体可作为附件发送"
		return
	}
	finish := p.referenceOwner.begin()
	if finish == nil {
		return
	}
	m := &v.media
	load := &workspaceFileMediaLoad{key: m.key, ctx: v.ctx, cancel: v.cancel, done: make(chan struct{})}
	m.load, v.loading = load, true
	go func() {
		defer finish()
		data, err := readComposerPreviewBytes(v.ctx, p.Service, v.selection, v.size)
		if err == nil {
			if load.key.kind == workspaceFileMediaAudio {
				err = projectfiles.ValidateAudioPreview(v.ctx, data)
			} else {
				err = projectfiles.ValidateVideoPreview(v.ctx, data)
			}
		}
		if err != nil {
			load.ready.err = err
		} else {
			load.ready = prepareWorkspaceFileMedia(v.ctx, load.key.kind, data)
		}
		close(load.done)
		p.dispatch(func() {
			if p.draftPreviews.open != v || v.ctx.Err() != nil {
				return
			}
			m.load, v.loading = nil, false
			m.accept(load)
		})
	}()
}
