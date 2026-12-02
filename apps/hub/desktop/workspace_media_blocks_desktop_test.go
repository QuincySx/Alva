// INPUT: Temporary project media, a window-local media plugin and MyGo frames
// OUTPUT: Explicit playback, single owner, image decoding and cancellation checks
// POS: [L7 Hub UI test] Exercises media fences against owned bytes without a model.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/markdown"
)

func TestInlineMediaOwnedPlayback(t *testing.T) {
	p, session := resourcePageFixture(t)
	data := workspaceGIFTestData(t, 2)
	writeResourceFiles(t, session.Workspace, map[string]string{"a.gif": string(data), "b.gif": string(data), "a.wav": string(workspaceWAVTestData()), "clip.mp4": "movie"})
	m := &p.inlineMedia
	t.Cleanup(m.reset)
	var firstDecoder <-chan struct{}
	for _, item := range []struct{ kind, path string }{{"image", "a.gif"}, {"audio", "a.wav"}, {"video", "clip.mp4"}, {"gif", "a.gif"}, {"gif", "b.gif"}} {
		source := fmt.Sprintf("```media\n{\"kind\":%q,\"path\":%q}\n```", item.kind, item.path)
		scope := documentScope(MiddleSurfaceTranscript, p.transcriptBinding(), item.path+item.kind, source, false)
		frame := ui.NewTester(func(c *ui.Context) {
			p.drainUpdates()
			p.withMiddleScope(scope, func() { markdown.View(c, source, p.transcriptMarkdown) })
		}, 720, 480)
		var e *inlineMediaEntry
		deadline := time.Now().Add(4 * time.Second)
		for time.Now().Before(deadline) {
			frame.Frame()
			for _, entry := range m.cache {
				if entry.key.row == scope.RowID {
					e = entry
				}
			}
			if e != nil && (e.tab.Kind != "" || e.problem != "") {
				break
			}
			time.Sleep(time.Millisecond)
		}
		if e == nil || e.tab.File == nil || e.problem != "" {
			t.Fatalf("%s pin failed: %+v", item.kind, e)
		}
		if item.kind == "image" && e.bitmap == nil {
			t.Fatal("no image")
		}
		if firstDecoder == nil && m.player.player != nil || firstDecoder != nil && m.player.decoderClosed != firstDecoder {
			t.Fatal("autoplay")
		}
		if item.kind == "gif" {
			connectionClick(t, frame, "播放")
			if firstDecoder != nil {
				select {
				case <-firstDecoder:
				default:
					t.Fatal("second playback started before first decoder exited")
				}
			}
			for limit := time.Now().Add(4 * time.Second); m.player.player == nil && time.Now().Before(limit); {
				frame.Frame()
				time.Sleep(time.Millisecond)
			}
			if m.player.player == nil {
				t.Fatal("explicit GIF playback failed", m.player.problem)
			}
			done := m.player.decoderClosed
			if firstDecoder == nil {
				firstDecoder = done
				continue
			}
			if done == nil || done == firstDecoder || m.playKey.row != scope.RowID {
				t.Fatal("second decoder did not take ownership")
			}
			p.SetMiddlePluginEnabled("middle.media", false)
			select {
			case <-done:
			default:
				t.Fatal("disable returned before decoder exited")
			}
		}
	}
}
