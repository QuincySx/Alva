// INPUT: Pinned local media snapshots, MyGo in-memory video and audio players, and the native project reader.
// OUTPUT: One visible file's paused audio/video or looping GIF with playback controls.
// POS: [L7 Hub UI] Owns file-scoped playback, verified loading, cancellation and decoder close.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/audio"
	_ "github.com/egoist/mygo/audio/mp3"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/video"
)

type workspaceFileMediaKind uint8

const (
	workspaceFileMediaNone workspaceFileMediaKind = iota
	workspaceFileMediaVideo
	workspaceFileMediaAudio
	workspaceFileMediaGIF
)

func workspaceFileMediaFormat(body product.WorkspaceResourceBody) workspaceFileMediaKind {
	if !body.Binary || !projectfiles.IsPreviewMedia(body.Title, body.MediaType) {
		return workspaceFileMediaNone
	}
	media, _, _ := strings.Cut(strings.ToLower(body.MediaType), ";")
	switch strings.ToLower(filepath.Ext(body.Title)) {
	case ".gif":
		return workspaceFileMediaGIF
	case ".wav", ".mp3", ".m4a", ".aac", ".flac", ".ogg", ".oga", ".opus":
		return workspaceFileMediaAudio
	case ".mp4", ".m4v", ".mov", ".webm", ".avi", ".ogv":
		return workspaceFileMediaVideo
	}
	switch {
	case media == "image/gif":
		return workspaceFileMediaGIF
	case strings.HasPrefix(media, "audio/"):
		return workspaceFileMediaAudio
	case strings.HasPrefix(media, "video/"):
		return workspaceFileMediaVideo
	}
	return workspaceFileMediaNone
}

type workspaceFileMediaKey struct {
	session, tab string
	source       hub.WorkspaceFileSource
	kind         workspaceFileMediaKind
}

type workspaceFileMediaPlayer interface {
	Play()
	Pause()
	Playing() bool
	Seek(time.Duration)
	Position() time.Duration
	Duration() time.Duration
	Close()
}

type workspaceFileMediaLoad struct {
	key    workspaceFileMediaKey
	ctx    context.Context
	cancel context.CancelFunc
	done   chan struct{}
	ready  workspaceFileMediaData
}

type workspaceFileMediaData struct {
	video  []byte
	audio  audio.Decoder
	gif    ui.VideoDecoder
	native workspaceFileMediaPlayer
	err    error
}

func (l *workspaceFileMediaLoad) discard() {
	l.cancel()
	if l.ready.native != nil {
		l.ready.native.Close()
	}
}

type workspaceFileMediaState struct {
	key           workspaceFileMediaKey
	load          *workspaceFileMediaLoad
	cancel        context.CancelFunc
	player        workspaceFileMediaPlayer
	video         *ui.VideoPlayer
	decoderClosed chan struct{}
	readyBy       time.Time
	loaded        bool
	problem       string
}

func (m *workspaceFileMediaState) reset() {
	if m.load != nil {
		m.load.cancel()
	}
	if m.cancel != nil {
		m.cancel()
		m.cancel = nil
	}
	if m.player != nil {
		m.player.Close()
		if m.decoderClosed != nil {
			<-m.decoderClosed
		}
	}
	m.key, m.player, m.video, m.decoderClosed, m.problem = workspaceFileMediaKey{}, nil, nil, nil, ""
	m.readyBy, m.loaded = time.Time{}, false
}

func (m *workspaceFileMediaState) close() {
	m.reset()
	if m.load != nil {
		<-m.load.done
		m.load.discard()
		m.load = nil
	}
}

func (p *NativePage) currentWorkspaceFileMedia() workspaceFileMediaKey {
	r := &p.resources
	kind := workspaceFileMediaFormat(r.page.Body)
	if r.raw || r.loading || r.problem != "" || kind == workspaceFileMediaNone || p.ctx.Err() != nil ||
		p.window != nil && (!p.window.IsVisible() || p.window.IsMinimized()) {
		return workspaceFileMediaKey{}
	}
	tab := p.workspaceVisibleFilePreview()
	if tab == nil {
		return workspaceFileMediaKey{}
	}
	if p.resourcePanels.unavailable(tab.Kind) {
		return workspaceFileMediaKey{}
	}
	if r.mediaPreviewTab != tab.ID {
		return workspaceFileMediaKey{}
	}
	source := r.filePages[tab.ID].source
	if source == nil || source.Path != workspacePreviewPath(tab) || source.BranchID != tab.BranchID {
		return workspaceFileMediaKey{}
	}
	return workspaceFileMediaKey{p.selected, tab.ID, *source, kind}
}

func (p *NativePage) syncWorkspaceFileMedia() {
	m := &p.resources.fileMedia
	key := p.currentWorkspaceFileMedia()
	if key != m.key {
		m.reset()
		m.key = key
	}
	if load := m.load; load != nil {
		select {
		case <-load.done:
			m.load = nil
			if load.key == key && load.ctx.Err() == nil {
				m.accept(load)
				return
			}
			load.discard()
		default:
			return
		}
	}
	m.checkPlayback()
	if key.kind == workspaceFileMediaNone || m.loaded {
		return
	}
	ctx, cancel := context.WithCancel(p.ctx)
	load := &workspaceFileMediaLoad{key: key, ctx: ctx, cancel: cancel, done: make(chan struct{})}
	m.load = load
	go func() {
		data, err := p.Service.ReadWorkspaceMedia(ctx, key.session, workspacePreviewSelection(&key.source))
		if err != nil {
			load.ready.err = err
		} else {
			load.ready = prepareWorkspaceFileMedia(ctx, key.kind, data)
		}
		close(load.done)
		if ctx.Err() == nil {
			p.dispatch(p.syncWorkspaceFileMedia)
		}
	}()
}

func (m *workspaceFileMediaState) checkPlayback() {
	if m.key.kind == workspaceFileMediaVideo && m.video != nil && !m.video.Ready() && time.Now().After(m.readyBy) {
		m.failPlayer("系统无法载入视频画面，可查看原始内容。")
	}
	if player, ok := m.player.(interface{ Err() error }); ok {
		if err := player.Err(); err != nil {
			m.failPlayer("无法播放媒体：" + err.Error())
		}
	}
	if player, ok := m.player.(*audio.Player); ok && player.Playing() && audio.Err() != nil {
		m.failPlayer("本机音频输出不可用。")
	}
}

func (m *workspaceFileMediaState) failPlayer(problem string) {
	key := m.key
	m.reset()
	m.key, m.loaded, m.problem = key, true, problem
}

type workspaceAudioBytes struct {
	*bytes.Reader
	ctx context.Context
}

func (r workspaceAudioBytes) Read(dst []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Read(dst)
}

func (r workspaceAudioBytes) Seek(offset int64, whence int) (int64, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.Reader.Seek(offset, whence)
}

func prepareWorkspaceFileMedia(ctx context.Context, kind workspaceFileMediaKind, data []byte) workspaceFileMediaData {
	switch kind {
	case workspaceFileMediaAudio:
		d, _, err := audio.NewDecoder(workspaceAudioBytes{Reader: bytes.NewReader(data), ctx: ctx})
		if err != nil {
			native, nativeErr := openWorkspaceNativeAudio(ctx, data)
			if !errors.Is(nativeErr, errWorkspaceNativeAudioUnavailable) {
				return workspaceFileMediaData{native: native, err: nativeErr}
			}
		} else if d.SampleRate() <= 0 || d.SampleRate() > 384000 || d.Channels() <= 0 || d.Channels() > 8 || d.Len() == 0 {
			err = errors.New("音频采样率、声道或长度超出预览范围")
		}
		return workspaceFileMediaData{audio: d, err: err}
	case workspaceFileMediaGIF:
		frames, err := checkWorkspaceGIF(ctx, data)
		if err != nil || frames == 1 {
			return workspaceFileMediaData{err: err}
		}
		d, err := ui.NewGIFDecoder(data)
		return workspaceFileMediaData{gif: d, err: err}
	default:
		return workspaceFileMediaData{video: data}
	}
}

// MyGo calls these Closers only after their decoder goroutine actually returns.
type workspaceMediaDecoderClose struct{ done chan struct{} }

func (d workspaceMediaDecoderClose) Close() error {
	close(d.done)
	return nil
}

type workspaceMediaAudioDecoder struct {
	audio.Decoder
	workspaceMediaDecoderClose
}

type workspaceMediaGIFDecoder struct {
	ui.VideoDecoder
	workspaceMediaDecoderClose
}

func (d workspaceMediaGIFDecoder) Duration() time.Duration {
	return d.VideoDecoder.(interface{ Duration() time.Duration }).Duration()
}

func (m *workspaceFileMediaState) accept(load *workspaceFileMediaLoad) {
	m.loaded = true
	data, err := load.ready, load.ready.err
	if err == nil {
		switch load.key.kind {
		case workspaceFileMediaAudio:
			if data.native != nil {
				m.player = data.native
			} else {
				m.decoderClosed = make(chan struct{})
				m.player = audio.NewPlayer(workspaceMediaAudioDecoder{data.audio, workspaceMediaDecoderClose{m.decoderClosed}})
			}
		case workspaceFileMediaGIF:
			if data.gif == nil {
				load.cancel()
				return // a one-frame GIF uses its existing image preview
			}
			done := make(chan struct{})
			if m.video, err = ui.NewVideoPlayer(workspaceMediaGIFDecoder{data.gif, workspaceMediaDecoderClose{done}}); err == nil {
				m.player, m.decoderClosed = m.video.SetLoop(true), done
			}
		case workspaceFileMediaVideo:
			if m.video, err = video.OpenData(data.video); err == nil {
				m.video.Pause()
				m.player = m.video
				m.readyBy = time.Now().Add(15 * time.Second)
			}
		}
	}
	if err != nil {
		load.discard()
		switch {
		case errors.Is(err, projectfiles.ErrMediaPreviewLimit):
			m.problem = "媒体文件超出预览大小上限。"
		case errors.Is(err, video.ErrUnsupported):
			m.problem = "当前系统未提供视频播放组件。"
		default:
			m.problem = workspaceResourceProblem(err, "无法预览媒体：")
		}
		return
	}
	m.cancel = load.cancel
}

func (p *NativePage) buildWorkspaceFileMedia(c *ui.Context, tab *hub.WorkspaceTab) {
	r, m := &p.resources, &p.resources.fileMedia
	r.code = nil
	if r.metadata && m.key.kind != workspaceFileMediaGIF {
		buildWorkspaceResourceVerification(c, tab, r.page.Body)
	}
	problem := m.problem
	if m.video != nil && m.video.Err() != nil {
		problem = "无法播放视频：" + m.video.Err().Error()
	}
	if problem != "" {
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法预览媒体", Description: problem, Key: "media-error"}).Grow(1)
		return
	}
	if m.player == nil {
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取媒体…", Key: "media-loading"}).Grow(1)
		return
	}
	ui.Column(c.Key("project-media")).Label("Project media preview").FillWidth().Grow(1).MinHeight(0).Padding(theme.Space3).Gap(theme.Space2).Children(func() {
		if m.video != nil {
			ui.Video(c.Key("media-picture"), m.video).Label("Project media picture").FillWidth().Grow(1).MinHeight(0).Fit(ui.Contain)
			m.buildControls(c)
		} else {
			ui.Column(c.Key("audio-preview")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Children(func() {
				kit.Icon(c, icon.Volume, kit.IconProps{Tone: kit.ToneSecondary, Key: "audio"})
				ui.Column(c).FillWidth().MaxWidth(360).Children(func() { m.buildControls(c) })
			})
		}
	})
}

func (m *workspaceFileMediaState) buildControls(c *ui.Context) {
	buildWorkspacePlaybackControls(c, m.player, m.video == nil || m.video.Ready())
	if m.player.Playing() && m.key.kind == workspaceFileMediaAudio {
		c.After(100 * time.Millisecond)
	}
}
func buildWorkspacePlaybackControls(c *ui.Context, player workspaceFileMediaPlayer, ready bool) {
	playing := player.Playing()
	position, duration := player.Position(), player.Duration()
	ui.Row(c.Key("media-controls")).FillWidth().Shrink(0).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
		label, glyph, toggle := "播放", icon.Play, player.Play
		if playing {
			label, glyph, toggle = "暂停", icon.Pause, player.Pause
		}
		kit.IconButton(c, glyph, label, kit.IconButtonProps{Key: "play", Disabled: !ready, OnClick: toggle})
		if duration > 0 {
			seconds := position.Seconds()
			slider := ui.Slider(c.Key("media-position"), &seconds, 0, duration.Seconds()).
				Label("播放进度").Grow(1).MinWidth(0).Disabled(!ready)
			if slider.Changed() {
				player.Seek(time.Duration(seconds * float64(time.Second)))
			}
			subsecond := duration < time.Second
			kit.Text(c, fmt.Sprintf("%s / %s", workspaceMediaTime(position, subsecond), workspaceMediaTime(duration, subsecond)), kit.TextProps{Key: "time", Role: kit.RoleCaption, SingleLine: true})
		} else if !ready {
			kit.Text(c, "正在准备视频…", kit.TextProps{Key: "loading", Role: kit.RoleCaption, Tone: kit.ToneSecondary})
		}
	})
}

func workspaceMediaTime(value time.Duration, subsecond bool) string {
	if subsecond {
		return fmt.Sprintf("0:%04.1f", value.Seconds())
	}
	total := int64(value / time.Second)
	if total >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", total/3600, total/60%60, total%60)
	}
	return fmt.Sprintf("%d:%02d", total/60, total%60)
}
