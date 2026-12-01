// INPUT: Strict product media blocks, branch-owned file pins and artifact reads, MyGo players
// OUTPUT: middle.media inline image/GIF/audio/video previews with explicit playback
// POS: [L7 Hub UI] A window owns its bounded preview cache and joins loads and decoders at teardown.
//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"image"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

type inlineMediaKey struct {
	session, branch, child, row, source string
	index                               int
}
type inlineMediaEntry struct {
	key     inlineMediaKey
	tab     hub.WorkspaceTab
	bitmap  *ui.Bitmap
	bytes   int
	used    uint64
	raw     bool
	problem string
}
type inlineMediaLoad struct {
	key      inlineMediaKey
	cancel   context.CancelFunc
	done     chan struct{}
	tab      hub.WorkspaceTab
	picture  image.Image
	playback *workspaceFileMediaLoad
	err      error
}
type inlineMedia struct {
	scope   MiddleDocumentScope
	session string
	playKey inlineMediaKey
	player  workspaceFileMediaState
	load    *inlineMediaLoad
	cache   map[inlineMediaKey]*inlineMediaEntry
	clock   uint64
}

func (m *inlineMedia) stop() {
	if load := m.load; load != nil {
		load.cancel()
		<-load.done
		if load.playback != nil {
			load.playback.discard()
		}
		m.load = nil
	}
	m.player.close()
	m.playKey = inlineMediaKey{}
}
func (m *inlineMedia) reset() { m.stop(); clear(m.cache) }
func (m *inlineMedia) follow(id string) {
	if id != m.session {
		m.reset()
		m.session = id
	}
}
func (m *inlineMedia) plugin(p *NativePage) MiddlePlugin {
	m.cache = map[inlineMediaKey]*inlineMediaEntry{}
	return MiddlePlugin{ID: "middle.media", Name: "内联媒体", Category: UIPluginMedia, Surfaces: MiddleSurfaceTranscript | MiddleSurfaceResourceMarkdown,
		Scope: func(s MiddleDocumentScope) func() {
			previous := m.scope
			m.scope = s
			return func() { m.scope = previous }
		},
		Code:   map[string]func(*ui.Context, *markdown.CodeBlockView){"media": func(c *ui.Context, b *markdown.CodeBlockView) { m.render(p, c, b) }},
		Follow: m.follow, Reset: m.reset, Close: m.reset}
}

func (m *inlineMedia) trim(keep inlineMediaKey) {
	for {
		total := 0
		var oldest *inlineMediaEntry
		for _, v := range m.cache {
			total += v.bytes
			if v.key != keep && v.key != m.playKey && (oldest == nil || v.used < oldest.used) {
				oldest = v
			}
		}
		if oldest == nil || len(m.cache) <= 16 && total <= 24<<20 {
			return
		}
		delete(m.cache, oldest.key)
	}
}

// Resolve the pin once. All subsequent reads and the right panel use the same tab.
func (l *inlineMediaLoad) read(ctx context.Context, p *NativePage, v product.MediaBlock, play bool) {
	var data []byte
	if v.Path != "" {
		if l.tab.File == nil {
			l.tab, l.err = p.Service.WorkspaceFileTab(ctx, l.key.session, v.Path)
		}
		if l.err == nil && l.tab.BranchID != l.key.branch {
			l.err = errors.New("项目分支已切换")
		}
		if l.err != nil {
			return
		}
		selection := workspacePreviewSelection(l.tab.File)
		if v.Kind == "image" {
			l.picture, l.err = p.Service.ReadWorkspaceFileImage(ctx, l.key.session, selection)
			return
		}
		if play {
			data, l.err = p.Service.ReadWorkspaceMedia(ctx, l.key.session, selection)
		}
	} else {
		l.tab = hub.WorkspaceTab{Kind: "artifact", Title: v.Title, URI: v.URI, BranchID: l.key.branch}
		if v.Kind == "image" || play {
			data, l.err = p.Service.ReadMediaArtifact(ctx, l.key.session, l.key.branch, v.URI)
		} else {
			var body product.WorkspaceResourceBody
			body, l.err = p.Service.ReadWorkspaceArtifact(ctx, l.key.session, l.key.branch, v.URI, 0)
			l.tab.Title = body.Title
		}
		if l.err == nil && v.Kind == "image" {
			l.picture, l.err = projectfiles.DecodeImagePreview(ctx, data)
			return
		}
	}
	if l.err != nil || !play {
		return
	}
	kind := map[string]workspaceFileMediaKind{"gif": workspaceFileMediaGIF, "audio": workspaceFileMediaAudio, "video": workspaceFileMediaVideo}[v.Kind]
	ready := prepareWorkspaceFileMedia(ctx, kind, data)
	if kind == workspaceFileMediaGIF && ready.gif == nil && ready.err == nil {
		l.picture, l.err = projectfiles.DecodeImagePreview(ctx, data)
		return
	}
	l.playback = &workspaceFileMediaLoad{ctx: ctx, cancel: l.cancel, key: workspaceFileMediaKey{session: l.key.session, tab: l.key.row, kind: kind}, ready: ready}
}
func (m *inlineMedia) start(p *NativePage, e *inlineMediaEntry, v product.MediaBlock, play bool) {
	if play {
		m.stop()
	} else if m.load != nil {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	load := &inlineMediaLoad{key: e.key, cancel: cancel, done: make(chan struct{}), tab: e.tab}
	m.load = load
	go func() {
		load.read(ctx, p, v, play)
		close(load.done)
		if ctx.Err() == nil {
			p.dispatch(func() {
				if m.load != load {
					return
				}
				m.load = nil
				entry := m.cache[load.key]
				if entry == nil {
					cancel()
					if load.playback != nil {
						load.playback.discard()
					}
					return
				}
				entry.tab = load.tab
				if load.err != nil {
					entry.problem = load.err.Error()
				}
				if load.picture != nil {
					entry.bitmap = ui.NewBitmap(load.picture)
					bounds := load.picture.Bounds()
					entry.bytes = bounds.Dx() * bounds.Dy() * 4
					m.trim(entry.key)
				}
				if load.playback != nil {
					m.playKey = entry.key
					m.player.key = load.playback.key
					m.player.accept(load.playback)
					if m.player.player != nil {
						m.player.player.Play()
					}
				} else {
					cancel()
				}
			})
		}
	}()
}
func (m *inlineMedia) render(p *NativePage, c *ui.Context, b *markdown.CodeBlockView) {
	s := m.scope
	if b.Open && (s.Streaming || !fencedBlockUnclosedAtEnd(b.Code(), s.Text, "media")) {
		ui.Text(c, "正在准备媒体…")
		return
	}
	v, err := product.ParseMediaBlock(b.Code())
	if b.Open {
		err = errors.New("代码块未闭合")
	}
	if err != nil {
		if s.Streaming {
			ui.Text(c, "正在准备媒体…")
			return
		}
		markdown.DefaultCodeBlock(c, b)
		ui.Text(c, err.Error())
		return
	}
	key := inlineMediaKey{s.SessionID, s.BranchID, s.ChildID, s.RowID, b.Code(), b.Index}
	m.clock++
	entry := m.cache[key]
	if entry == nil {
		entry = &inlineMediaEntry{key: key}
		m.cache[key] = entry
	}
	entry.used = m.clock
	m.trim(key)
	if entry.tab.Kind == "" && entry.problem == "" && m.load == nil && !entry.raw && (p.window == nil || p.window.IsVisible() && !p.window.IsMinimized()) {
		m.start(p, entry, v, false)
	}
	title := v.Title
	if title == "" {
		title = v.Path
		if title == "" {
			title = v.URI
		}
	}
	ui.Column(c.Key(fmt.Sprint("inline-media-", b.Index))).Label("Inline media " + key.row).FillWidth().MinWidth(0).Gap(6).Children(func() {
		ui.Text(c, title).SingleLine()
		switch {
		case entry.raw:
			markdown.DefaultCodeBlock(c, b)
		case entry.problem != "":
			markdown.DefaultCodeBlock(c, b)
			ui.Text(c, entry.problem)
		case entry.bitmap != nil:
			ui.Image(c, entry.bitmap).Label(v.Alt).FillWidth().Height(200).Fit(ui.Contain)
		case key == m.playKey && m.player.problem != "":
			ui.Text(c, m.player.problem)
		case key == m.playKey && m.player.player != nil:
			if m.player.video != nil {
				ui.Video(c, m.player.video).FillWidth().Height(200).Fit(ui.Contain)
			}
			m.player.buildControls(c)
			workspaceIconAction(c, "stop-media", "停止播放", "square").OnClick(m.stop)
		case v.Kind != "image":
			kit.IconButton(c, icon.Play, "播放", kit.IconButtonProps{Key: "play-media", Disabled: entry.tab.Kind == "", OnClick: func() { m.start(p, entry, v, true) }})
		default:
			ui.Text(c, "正在准备媒体…")
		}
		if v.Caption != "" {
			ui.Text(c, v.Caption).Wrap()
		}
		ui.Row(c).Children(func() {
			workspaceIconAction(c, "raw-media", "查看源码", "code-xml").OnClick(func() {
				entry.raw = !entry.raw
				if entry.raw && (m.playKey == key || m.load != nil && m.load.key == key) {
					m.stop()
				}
			})
			workspaceIconAction(c, "open-media", "在右侧打开", "panel-right").Disabled(entry.tab.Kind == "" || entry.problem != "").OnClick(func() {
				if p.selected == key.session && p.detail.Session.ActiveBranchID == key.branch {
					p.openWorkspaceResource(entry.tab)
				}
			})
		})
	})
}
