// INPUT: Active draft selections, authenticated file pages and native dialog controls.
// OUTPUT: Distinct pasted snippets, bounded UTF-8 text pages and independent remove actions.
// POS: [L7 Hub UI] Local draft inspection has its own lifetime and never changes model input.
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
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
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
	selection     product.ComposerFileSelection
	title         string
	size          int64
	ctx           context.Context
	cancel        context.CancelFunc
	offsets       []int64
	next          int64
	body, problem string
	loading       bool
}

func (s *draftPreviewState) close() {
	if s.open != nil {
		s.open.cancel()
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

func (p *NativePage) buildDraftPreviewCard(c *ui.Context, sel product.ComposerFileSelection, f hub.ComposerFile, title, subtitle string) {
	card := c.Key("draft-file-" + f.ID)
	ui.Row(card).Label("Attachment " + f.Name).Width(236).MaxWidthPercent(100).MinWidth(0).AlignItems(ui.Center).Children(func() {
		kit.ListRow(card, "预览"+title, kit.ListRowProps{Key: "open", Description: subtitle, Content: func() {
			kit.Icon(card, icon.File, kit.IconProps{Small: true})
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
			p.readDraftTextPage(v)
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
	props := kit.DialogProps{Label: "附件预览", Width: 760, Height: 520, BodyKey: fmt.Sprintf("%s-%d", v.selection.ID, segment), OnDismiss: closeDialog}
	props.Header = func() { kit.DialogHeader(c, v.title, formatBytes(v.size), closeDialog) }
	if segment > 1 || (!v.loading && v.next < v.size && v.problem == "") {
		props.Footer = func() {
			kit.DialogFooter(c, func() {
				kit.Button(c, "上一段", kit.ButtonProps{Kind: kit.Ghost, Disabled: v.loading || segment == 1, OnClick: func() { v.offsets = v.offsets[:segment-1]; p.readDraftTextPage(v) }})
				kit.Button(c, "下一段", kit.ButtonProps{Kind: kit.Ghost, Disabled: v.loading || v.next >= v.size || v.problem != "", OnClick: func() { v.offsets = append(v.offsets, v.next); p.readDraftTextPage(v) }})
			})
		}
	}
	kit.Dialog(c.Key("draft-file-preview"), &open, props, func() {
		switch {
		case v.loading:
			ui.Text(c, "正在打开…")
		case v.problem != "":
			ui.Text(c, v.problem)
		default:
			ui.Text(c, v.body).Selectable().FillWidth().Wrap()
		}
	})
}
