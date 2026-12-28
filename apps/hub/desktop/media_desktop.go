//go:build desktop

package hubdesktop

import (
	"encoding/json"
	"fmt"

	"github.com/egoist/mygo/ui"

	mediaextension "github.com/QuincySx/Alva/extension/media"
	"github.com/QuincySx/Alva/platform/storage"
)

type MediaPane struct {
	Branch, Mode, SourceURI, SelectionID string
	Page                                 storage.ArtifactIndexPage
	Cursor                               uint64
	Back                                 []uint64
	JSON, ManifestURI                    string
	Bitmap                               *ui.Bitmap
	PreviewBytes                         int
	Request                              uint64
	PlaybackURI                          string
	PlaybackDuration                     int64
	PlaybackKind                         string
}

func (p *NativePage) openMedia() {
	if p.selected == "" || p.paneBusy {
		return
	}
	p.setPane("media")
	p.media = MediaPane{Branch: p.detail.Session.ActiveBranchID, Mode: "sources"}
	p.loadMedia(0, 0)
}

func (p *NativePage) mediaNavigate(mode, subject string) {
	if p.paneBusy {
		return
	}
	p.stopPlayback()
	branch := p.media.Branch
	p.media = MediaPane{Branch: branch, Mode: mode}
	if mode == "artifacts" {
		p.media.SourceURI = subject
	}
	if mode == "receipts" {
		p.media.SelectionID = subject
	}
	p.loadMedia(0, 0)
}

func (p *NativePage) loadMedia(after, high uint64) {
	if p.selected == "" || p.paneBusy {
		return
	}
	p.stopPlayback()
	p.media.PlaybackURI, p.media.PlaybackDuration, p.media.PlaybackKind = "", 0, ""
	id, generation := p.selected, p.generation
	branch, mode, source, selection := p.media.Branch, p.media.Mode, p.media.SourceURI, p.media.SelectionID
	p.media.Request++
	request := p.media.Request
	p.media.JSON, p.media.ManifestURI, p.media.Bitmap, p.media.PreviewBytes = "", "", nil, 0
	p.paneBusy = true
	go func() {
		var page storage.ArtifactIndexPage
		var err error
		switch mode {
		case "sources":
			page, err = p.api().MediaSources(p.ctx, id, branch, after, high)
		case "selections":
			page, err = p.api().MediaSelections(p.ctx, id, branch, after, high)
		case "artifacts":
			page, err = p.api().MediaIndex(p.ctx, id, branch, source, after, high)
		case "receipts":
			page, err = p.api().MediaReceipts(p.ctx, id, branch, selection, after, high)
		}
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.pane != "media" || p.media.Branch != branch || p.media.Mode != mode || p.media.Request != request {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.media.Page, p.media.Cursor = page, after
		})
	}()
}

// readMedia reads metadata only unless preview was explicitly requested.
// Exactly one bitmap is retained; navigating/closing releases its reference.
func (p *NativePage) readMedia(uri string, preview bool) {
	if p.selected == "" || p.paneBusy {
		return
	}
	p.stopPlayback()
	p.media.PlaybackURI, p.media.PlaybackDuration, p.media.PlaybackKind = "", 0, ""
	id, generation, branch, mode := p.selected, p.generation, p.media.Branch, p.media.Mode
	p.media.Request++
	request := p.media.Request
	p.media.JSON, p.media.ManifestURI, p.media.Bitmap, p.media.PreviewBytes = "", "", nil, 0
	p.paneBusy = true
	go func() {
		var value any
		var data []byte
		var bitmap *ui.Bitmap
		var playbackKind string
		var videoDuration int64
		var err error
		switch mode {
		case "artifacts":
			if preview {
				manifest, content, e := p.api().MediaPreview(p.ctx, id, branch, uri)
				value, data, err = manifest, content, e
				if err == nil && (manifest.Artifact.MediaType == "image/jpeg" || manifest.Artifact.MediaType == "image/png") {
					bitmap, err = ui.DecodeBitmap(data)
				}
			} else {
				value, err = p.api().MediaManifest(p.ctx, id, branch, uri)
			}
			if manifest, ok := value.(mediaextension.Manifest); ok && err == nil {
				if manifest.Artifact.MediaType == "video/mp4" && manifest.Output.Operation.Kind == "transcode_video" {
					playbackKind = "video"
				}
				if manifest.Artifact.MediaType == "audio/wav" && manifest.Output.Operation.Kind == "transcode_audio" {
					playbackKind = "audio"
				}
				videoDuration = manifest.Output.DurationMillis
			}
		case "selections":
			value, err = p.api().MediaSelection(p.ctx, id, branch, uri)
		case "receipts":
			value, err = p.api().MediaReceipt(p.ctx, id, branch, uri)
		}
		var raw []byte
		if err == nil {
			raw, err = json.MarshalIndent(value, "", "  ")
		}
		bytesRead := len(data)
		// Do not retain video bytes, raw originals or several previews in UI state.
		data = nil
		p.dispatch(func() {
			p.paneBusy = false
			if p.selected != id || p.generation != generation || p.pane != "media" || p.media.Branch != branch || p.media.Mode != mode || p.media.Request != request {
				return
			}
			if err != nil {
				p.problem = err.Error()
				return
			}
			p.problem = ""
			p.media.JSON, p.media.ManifestURI = string(raw), uri
			p.media.Bitmap, p.media.PreviewBytes = bitmap, bytesRead
			if playbackKind != "" {
				p.media.PlaybackURI, p.media.PlaybackDuration = uri, videoDuration
				p.media.PlaybackKind = playbackKind
				p.playerSeek = "0"
				p.playerPosition, p.playerDuration = 0, videoDuration
			}
		})
	}()
}

func (p *NativePage) buildMedia(c *ui.Context) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, "媒体资料").Role(ui.RoleHeading).Level(2).FontSize(workspaceFontHeading).FontWeight(600)
		ui.Text(c, "只读").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		ui.Spacer(c)
		workspaceIconAction(c, "media-refresh", "Refresh media index", "refresh-cw").Tooltip("刷新资料").Disabled(p.paneBusy).OnClick(func() { p.media.Back = nil; p.loadMedia(0, 0) })
		workspaceIconAction(c, "media-close", "Close media evidence", "x").Tooltip("关闭").OnClick(func() { p.setPane("") })
	})
	ui.Scroll(c).Grow(1).FillWidth().MinHeight(0).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			for _, section := range []struct {
				mode, name, label string
				selected          bool
			}{
				{"sources", "原始上传", "Original upload index", p.media.Mode == "sources" || p.media.Mode == "artifacts"},
				{"selections", "选取与回执", "Selections and delivery receipts", p.media.Mode == "selections" || p.media.Mode == "receipts"},
			} {
				button := workspaceControlButton(c, "media-"+section.mode, section.name, "ghost", p.paneBusy).Label(section.label).
					Selected(section.selected).OnClick(func() { p.mediaNavigate(section.mode, "") })
				if section.selected {
					button.Background(workspacePalette(c).selection).TextColor(c.Theme().Text)
				}
			}
		})
		ui.Row(c).FillWidth().Wrap().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Text(c, "分支").FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
			for _, branch := range p.detail.Branches {
				selected := branch.ID == p.media.Branch
				button := workspaceControlButton(c, branch.ID, branch.Target.EngineID, "ghost", p.paneBusy || branch.Target.EngineID != "alva" || branch.NativeSessionID == "" || selected).
					Label("Inspect media " + branch.Target.EngineID).Selected(selected).Tooltip(branch.ID).OnClick(func() {
					p.media = MediaPane{Branch: branch.ID, Mode: "sources"}
					p.loadMedia(0, 0)
				})
				if selected {
					button.Background(workspacePalette(c).subtle)
				}
			}
		})
		if p.media.SourceURI != "" {
			ui.Text(c, "来源  "+p.media.SourceURI).FontSize(11)
		}
		if p.media.SelectionID != "" {
			ui.Text(c, "选取  "+p.media.SelectionID).FontSize(11)
		}
		for _, entry := range p.media.Page.Entries {
			info := entry.Info
			ui.Column(c.Key(info.ID)).FillWidth().Gap(6).Padding(8, 0).Children(func() {
				ui.Text(c, info.Name).FontWeight(600).FontSize(workspaceFontSubtitle).Wrap()
				ui.Text(c, fmt.Sprintf("%s · %d B", info.MediaType, info.Bytes)).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
				digest := "SHA-256 " + info.SHA256
				ui.Text(c, digest).Font(workspaceCodeFont).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).SingleLine().TruncateMiddle().Tooltip(digest)
				if info.Processing != "" {
					ui.Text(c, info.Processing).FontSize(workspaceFontBody).Wrap()
				}
				ui.Row(c).Gap(8).FillWidth().Wrap().Children(func() {
					switch p.media.Mode {
					case "sources":
						workspaceControlButton(c, "derived", "查看衍生文件", "secondary", p.paneBusy).Label("List derived media for " + info.Name).OnClick(func() { p.mediaNavigate("artifacts", info.Reference().URI) })
					case "artifacts":
						workspaceControlButton(c, "preview", "预览已验证文件", "secondary", p.paneBusy).Label("Preview verified derivative").OnClick(func() { p.readMedia(info.Reference().URI, true) })
						workspaceControlButton(c, "manifest", "处理清单", "ghost", p.paneBusy).Label("Read processing manifest").OnClick(func() { p.readMedia(info.Reference().URI, false) })
					case "selections":
						workspaceControlButton(c, "selection", "选取清单", "secondary", p.paneBusy).Label("Read exact selection manifest").OnClick(func() { p.readMedia(info.Reference().URI, false) })
						workspaceControlButton(c, "receipts", "投递回执", "ghost", p.paneBusy).Label("Read delivery receipt index").OnClick(func() { p.mediaNavigate("receipts", info.Name) })
					case "receipts":
						workspaceControlButton(c, "receipt", "查看回执", "secondary", p.paneBusy).Label("Read receipt state").
							Tooltip("调用意图与实际响应分别记录").OnClick(func() { p.readMedia(info.Reference().URI, false) })
					}
				})
			})
		}
		if len(p.media.Page.Entries) == 0 && !p.paneBusy {
			ui.Text(c, "暂无记录").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted)
		}
		if len(p.media.Back) > 0 || p.media.Page.HasMore {
			ui.Row(c).Gap(6).Children(func() {
				workspaceControlButton(c, "prev", "上一页", "ghost", p.paneBusy || len(p.media.Back) == 0).Label("Previous media page").OnClick(func() {
					n := len(p.media.Back) - 1
					previous := p.media.Back[n]
					p.media.Back = p.media.Back[:n]
					p.loadMedia(previous, p.media.Page.HighWater)
				})
				workspaceControlButton(c, "next", "下一页", "ghost", p.paneBusy || !p.media.Page.HasMore).Label("Next media page").OnClick(func() {
					p.media.Back = append(p.media.Back, p.media.Cursor)
					p.loadMedia(p.media.Page.Next, p.media.Page.HighWater)
				})
			})
		}
		if p.media.PreviewBytes > 0 {
			ui.Text(c, fmt.Sprintf("已验证预览 · %d B", p.media.PreviewBytes)).Role(ui.RoleStatus).FontSize(11)
		}
		if p.media.Bitmap != nil {
			ui.Image(c, p.media.Bitmap).Width(400).MaxHeight(400).Fit(ui.Contain).Label("Verified derived media preview")
		}
		p.buildPlayback(c)
		if p.media.JSON != "" {
			workspaceControlButton(c, "close-preview", "关闭预览", "ghost").Label("Close media detail and release preview").OnClick(func() {
				p.stopPlayback()
				p.media.JSON, p.media.ManifestURI, p.media.Bitmap, p.media.PreviewBytes = "", "", nil, 0
				p.media.PlaybackURI, p.media.PlaybackDuration, p.media.PlaybackKind = "", 0, ""
			})
			ui.Text(c, p.media.JSON).Font(workspaceCodeFont).FontSize(12).LineHeight(1.6).Wrap().Background(workspacePalette(c).subtle).Padding(12).Radius(8)
		}
	})
}
