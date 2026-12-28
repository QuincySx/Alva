//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"github.com/QuincySx/Alva/apps/hub/product"
	"strconv"
	"time"

	mediaextension "github.com/QuincySx/Alva/extension/media"
	nativemedia "github.com/QuincySx/Alva/platform/system/media"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) playMedia() {
	if p.paneBusy || p.playerBusy || p.selected == "" || p.media.PlaybackURI == "" {
		return
	}
	seek, err := strconv.ParseInt(p.playerSeek, 10, 64)
	if err != nil || seek < 0 || seek >= p.media.PlaybackDuration {
		p.problem = "Seek must be a millisecond position within this verified derivative."
		return
	}
	id, generation, branch, uri, kind := p.selected, p.generation, p.media.Branch, p.media.PlaybackURI, p.media.PlaybackKind
	makeVoice, outputError := p.audioVoice, p.audioOutputError
	p.playerToken++
	token := p.playerToken
	ctx, cancel := context.WithCancel(p.ctx)
	p.playerCancel = cancel
	p.playerBusy = true
	p.playerStopping = false
	p.playerFrames = 0
	p.problem = ""
	p.playerPosition, p.playerDuration = seek, p.media.PlaybackDuration
	go func() {
		var manifest mediaextension.Manifest
		var player localPlayback
		var runErr error
		var run func(context.Context, int64, func(context.Context, nativemedia.PlaybackFrame) error) error
		if kind == "audio" {
			var data []byte
			manifest, data, runErr = p.api().AudioPlayback(ctx, id, branch, uri)
			if runErr == nil {
				var audio *audioPlayback
				audio, runErr = newAudioPlayback(data, manifest.Output.DurationMillis, makeVoice, outputError)
				if runErr == nil {
					player = audio
					run = func(ctx context.Context, seek int64, emit func(context.Context, nativemedia.PlaybackFrame) error) error {
						return audio.Run(ctx, seek, func(ctx context.Context, position, duration int64) error {
							return emit(ctx, nativemedia.PlaybackFrame{PositionMillis: position, DurationMillis: duration})
						})
					}
				}
			}
		} else {
			var video *nativemedia.Playback
			manifest, video, runErr = product.OpenDesktopPlayback(ctx, p.api(), p.api().DataDirectory(), id, branch, uri)
			if video != nil {
				player, run = video, video.Run
			}
		}
		if runErr == nil {
			p.dispatch(func() {
				if p.playerToken == token {
					p.player = player
					if p.selected == id && p.generation == generation && p.pane == "media" && p.media.PlaybackURI == uri {
						p.media.PreviewBytes = int(manifest.Artifact.Bytes)
					}
				}
			})
			runErr = run(ctx, seek, func(frameCtx context.Context, frame nativemedia.PlaybackFrame) error {
				ack := make(chan struct{})
				p.dispatch(func() {
					defer close(ack)
					if p.playerToken != token || p.selected != id || p.generation != generation || p.pane != "media" || p.media.PlaybackURI != uri {
						return
					}
					if frame.Image == nil {
						// Audio reports only the mixer's position; no fake video frame.
					} else if p.media.Bitmap == nil {
						p.media.Bitmap = ui.NewBitmap(frame.Image)
					} else {
						p.media.Bitmap.Update(frame.Image)
					}
					p.playerPosition, p.playerDuration = frame.PositionMillis, frame.DurationMillis
					p.playerFrames++
				})
				select {
				case <-ack:
					return frameCtx.Err()
				case <-frameCtx.Done():
					return frameCtx.Err()
				}
			})
		}
		if player != nil {
			cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
			runErr = errors.Join(runErr, player.Close(cleanup))
			stop()
		}
		cancel()
		complete := player == nil || player.CleanupComplete()
		p.dispatch(func() {
			if p.playerToken != token {
				return
			}
			p.playerBusy, p.playerStopping = !complete, false
			p.player = player
			if complete {
				p.player = nil
				p.playerCancel = nil
			}
			sameVideo := p.selected == id && p.generation == generation && p.pane == "media" && p.media.PlaybackURI == uri
			if runErr == nil && sameVideo {
				p.playerPosition = p.playerDuration
				p.playerSeek = "0"
			} else if abi.OnlyCancellation(runErr) && sameVideo {
				p.playerSeek = strconv.FormatInt(min(p.playerPosition, max(0, p.playerDuration-1)), 10)
			} else if runErr != nil && !abi.OnlyCancellation(runErr) {
				p.problem = "Local playback failed: " + runErr.Error()
			}
			if !complete {
				p.problem = "Local playback cleanup is incomplete. Keep this window open and retry Pause/cleanup; no new playback will start."
			}
		})
	}()
}

func (p *NativePage) stopPlayback() {
	if !p.playerBusy && p.player == nil {
		return
	}
	if p.playerCancel != nil {
		p.playerCancel()
	}
	if p.playerStopping {
		return
	}
	p.playerStopping = true
	player, token := p.player, p.playerToken
	if player == nil {
		return
	} // Constructor observes its cancelled owner and settles.
	go func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		err := player.Close(cleanup)
		complete := player.CleanupComplete()
		p.dispatch(func() {
			if p.playerToken != token {
				return
			}
			p.playerStopping = false
			if complete {
				p.playerBusy = false
				p.player = nil
				p.playerCancel = nil
			} else {
				p.problem = "Local playback cleanup is not complete; retry cleanup before closing or starting another playback."
			}
			if err != nil {
				p.problem = "Local decoder cleanup failed: " + err.Error()
			}
		})
	}()
}

func (p *NativePage) buildPlayback(c *ui.Context) {
	if p.media.PlaybackURI == "" {
		return
	}
	kind, title := "video", "本地静音视频"
	play, pause := "Play selected silent derivative", "Pause and reap local decoder"
	playTip, pauseTip := "以每秒 5 帧播放已验证的视频", "暂停并关闭本地解码器"
	if p.media.PlaybackKind == "audio" {
		kind, title = "audio", "本地音频"
		play, pause = "Play selected audio derivative", "Pause and close local audio"
		playTip, pauseTip = "通过系统音频输出播放 WAV", "暂停后已排队的音频可能短暂继续播放"
	}
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Text(c, title).FontSize(workspaceFontSubtitle).FontWeight(600)
		ui.Spacer(c)
		ui.Text(c, fmt.Sprintf("%d / %d ms", p.playerPosition, p.playerDuration)).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
	})
	ui.Row(c).FillWidth().Gap(8).Wrap().AlignItems(ui.Center).Children(func() {
		ui.Text(c, "起点 (ms)").FontSize(workspaceFontBody)
		workspaceControlInput(c, kind+"-seek", &p.playerSeek).Label("Local " + kind + " seek milliseconds").Width(84).Disabled(p.playerBusy)
		workspaceControlButton(c, "play", "播放", "primary", p.playerBusy || p.paneBusy).Label(play).Tooltip(playTip).OnClick(p.playMedia)
		workspaceControlButton(c, "pause", "暂停", "ghost", !p.playerBusy || p.playerStopping).Label(pause).Tooltip(pauseTip).OnClick(p.stopPlayback)
		if p.playerBusy {
			state := "播放中"
			if p.playerStopping {
				state = "正在停止…"
			}
			ui.Text(c, state).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted)
		}
	})
}
