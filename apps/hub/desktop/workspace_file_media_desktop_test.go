// INPUT: Generated WAV and GIF files, synthetic MP3, real pinned project reads and native controls.
// OUTPUT: Checks project playback mode, GIF pixels, raw view and player cleanup.
// POS: [L7 Hub UI test] Uses disposable files and silent audio fixtures.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"encoding/binary"
	"image"
	"image/color"
	"image/gif"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/audio"
	"github.com/egoist/mygo/ui"
)

func workspaceGIFTestData(t *testing.T, count int) []byte {
	t.Helper()
	palette := color.Palette{color.RGBA{R: 255, A: 255}, color.RGBA{B: 255, A: 255}}
	g := gif.GIF{Config: image.Config{ColorModel: palette, Width: 16, Height: 12}}
	for i := range count {
		frame := image.NewPaletted(image.Rect(0, 0, 16, 12), palette)
		for p := range frame.Pix {
			frame.Pix[p] = byte(i % 2)
		}
		g.Image, g.Delay = append(g.Image, frame), append(g.Delay, 10)
	}
	var out bytes.Buffer
	if err := gif.EncodeAll(&out, &g); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func workspaceWAVTestData() []byte {
	const rate = 16000
	const sampleBytes = 2 * rate * 2 // two seconds, mono, signed PCM16
	data := make([]byte, 44+sampleBytes)
	copy(data, "RIFF")
	binary.LittleEndian.PutUint32(data[4:], uint32(len(data)-8))
	copy(data[8:], "WAVEfmt ")
	binary.LittleEndian.PutUint32(data[16:], 16)
	binary.LittleEndian.PutUint16(data[20:], 1)
	binary.LittleEndian.PutUint16(data[22:], 1)
	binary.LittleEndian.PutUint32(data[24:], rate)
	binary.LittleEndian.PutUint32(data[28:], 2*rate)
	binary.LittleEndian.PutUint16(data[32:], 2)
	binary.LittleEndian.PutUint16(data[34:], 16)
	copy(data[36:], "data")
	binary.LittleEndian.PutUint32(data[40:], sampleBytes)
	return data
}

func openWorkspaceMediaFixture(t *testing.T, files map[string]string) (*NativePage, *ui.Tester) {
	t.Helper()
	p, session := resourcePageFixture(t)
	writeResourceFiles(t, session.Workspace, files)
	tester := resourceTester(p, 860, 690)
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == len(files) })
	t.Cleanup(p.resources.fileMedia.close)
	return p, tester
}

func waitWorkspaceMedia(t *testing.T, p *NativePage, tester *ui.Tester, file string) {
	t.Helper()
	connectionClick(t, tester, "Open resource "+file)
	settleResource(t, p, tester, func() bool {
		return !p.resources.loading && p.resources.page.Body.Title == file
	})
	body := p.resources.page.Body
	if workspaceFileMediaFormat(body) == workspaceFileMediaNone {
		t.Fatalf("%s was not recognized for playback (media type %q, binary=%v)", file, body.MediaType, body.Binary)
	}
	settleResource(t, p, tester, func() bool {
		p.syncWorkspaceFileMedia()
		m := &p.resources.fileMedia
		return m.key.source.Path == file && (m.player != nil || m.problem != "")
	})
	tester.Frame()
	if problem := p.resources.fileMedia.problem; problem != "" {
		t.Fatalf("%s preview failed: %s", file, problem)
	}
}

func TestWorkspaceFileMediaAudioOpensPausedAndClosesOnSwitch(t *testing.T) {
	mp3, err := os.ReadFile("testdata/preview.mp3")
	if err != nil {
		t.Fatal(err)
	}
	p, tester := openWorkspaceMediaFixture(t, map[string]string{
		"one.wav":   string(workspaceWAVTestData()),
		"two.mp3":   string(mp3),
		"plain.txt": "north",
	})
	for _, file := range []string{"one.wav", "two.mp3"} {
		t.Run(file, func(t *testing.T) {
			waitWorkspaceMedia(t, p, tester, file)
			m := &p.resources.fileMedia
			if m.player.Playing() || m.player.Duration() < time.Second || !tester.HasText("播放") {
				t.Fatal("audio did not open paused with decoded duration and play controls")
			}
			assertWorkspaceFileBinaryInHeader(t, tester, "查看二进制", false)
			if file == "one.wav" {
				tester.Move(1, 1)
				saveChatScreenshot(t, tester, "project-file-wav.png")
				original, closed := m.player, m.decoderClosed
				connectionClick(t, tester, "查看二进制")
				settleResource(t, p, tester, func() bool { return !p.resources.loading && tester.HasText("Actual resource bytes") })
				assertWorkspaceFileBinaryInHeader(t, tester, "返回媒体", true)
				select {
				case <-closed:
				default:
					t.Fatal("the header toggle left the audio decoder running")
				}
				tester.Move(1, 1)
				saveChatScreenshot(t, tester, "project-file-wav-binary.png")
				connectionClick(t, tester, "返回媒体")
				settleResource(t, p, tester, func() bool {
					p.syncWorkspaceFileMedia()
					return m.player != nil && tester.HasText("播放")
				})
				if m.player == original || m.player.Playing() {
					t.Fatal("returning to audio did not reopen the paused player")
				}
				assertWorkspaceFileBinaryInHeader(t, tester, "查看二进制", false)
			}
			player, done := m.player, m.decoderClosed
			connectionClick(t, tester, "播放")
			settleResource(t, p, tester, func() bool {
				return audio.Err() != nil || player.Position() >= 80*time.Millisecond
			})
			if problem := audio.Err(); problem == nil {
				if !player.Playing() {
					t.Fatal("the play control did not start the audio voice", tester.Texts())
				}
				connectionClick(t, tester, "暂停")
				if player.Playing() {
					t.Fatal("the pause control did not pause the audio voice")
				}
			} else {
				t.Logf("system audio output unavailable: %v", problem)
			}
			connectionClick(t, tester, "Open resource plain.txt")
			select {
			case <-done:
			default:
				t.Fatal("changing files did not close the audio decoder")
			}
			if m.player != nil {
				t.Fatal("an invisible audio player was retained")
			}
		})
	}
}

func TestWorkspaceFileMediaGIFAnimatesAndClosesBeforeBinary(t *testing.T) {
	p, tester := openWorkspaceMediaFixture(t, map[string]string{"moving.gif": string(workspaceGIFTestData(t, 2))})
	waitWorkspaceMedia(t, p, tester, "moving.gif")
	m := &p.resources.fileMedia
	original, done := m.player, m.decoderClosed
	if !original.Playing() || !tester.HasText("暂停") {
		t.Fatal("the animated GIF did not start with a pause control")
	}
	picture, ok := tester.Find("Project media picture")
	if !ok || picture.W <= 0 || picture.H <= 0 {
		t.Fatal("GIF had no native image viewport", picture)
	}
	pixel := func() color.RGBA {
		return tester.Image().RGBAAt(int(picture.X+picture.W/2), int(picture.Y+picture.H/2))
	}
	settleResource(t, p, tester, func() bool {
		tester.Advance(15 * time.Millisecond)
		shown := pixel()
		return shown.R < 30 && shown.G < 30 && shown.B > 230
	})
	saveChatScreenshot(t, tester, "project-file-gif.png")
	connectionClick(t, tester, "暂停")
	if original.Playing() {
		t.Fatal("pausing did not stop the GIF animation")
	}
	connectionClick(t, tester, "查看二进制")
	settleResource(t, p, tester, func() bool { return tester.HasText("十六进制") })
	assertWorkspaceFileBinaryInHeader(t, tester, "返回图片", true)
	select {
	case <-done:
	default:
		t.Fatal("binary view left the animation decoder running")
	}
	connectionClick(t, tester, "返回图片")
	settleResource(t, p, tester, func() bool {
		p.syncWorkspaceFileMedia()
		return m.player != nil
	})
	if m.player == original || !m.player.Playing() {
		t.Fatal("returning to the GIF did not start a new visible player")
	}
}

func TestWorkspaceFileMediaGIFChecksDimensionsAndFrameBudget(t *testing.T) {
	valid := workspaceGIFTestData(t, 2)
	if count, err := checkWorkspaceGIF(t.Context(), valid); err != nil || count != 2 {
		t.Fatalf("two-frame GIF envelope = %d, %v", count, err)
	}
	if _, err := checkWorkspaceGIF(t.Context(), valid[:len(valid)-1]); err == nil {
		t.Fatal("truncated GIF passed the frame-envelope check")
	}
	wide := bytes.Clone(valid)
	binary.LittleEndian.PutUint16(wide[6:], 65535)
	binary.LittleEndian.PutUint16(wide[8:], 65535)
	if _, err := checkWorkspaceGIF(t.Context(), wide); err == nil {
		t.Fatal("oversized GIF canvas passed the frame-envelope check")
	}
	if _, err := checkWorkspaceGIF(t.Context(), workspaceGIFTestData(t, workspaceGIFFrames+1)); err == nil {
		t.Fatal("GIF frame count exceeded the preview budget")
	}
}

func TestDraftAudioClipsOpenIndependentlyAndReleaseOnDismiss(t *testing.T) {
	p := NewNativePage(durableWorkspaceService(t))
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	t.Cleanup(p.draftPreviews.clear)
	p.loadWorkspaceDraft()
	waitWorkspace(t, p, tester, func() bool { return p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known })
	mp3, err := os.ReadFile("testdata/preview.mp3")
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	paths := []string{filepath.Join(dir, "one.wav"), filepath.Join(dir, "two.mp3")}
	for i, raw := range [][]byte{workspaceWAVTestData(), mp3} {
		if err := os.WriteFile(paths[i], raw, 0600); err != nil {
			t.Fatal(err)
		}
	}
	p.captureWorkspaceFilePaths(paths)
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 2 })
	for i, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		connectionClick(t, tester, "预览"+filepath.Base(path))
		v := p.draftPreviews.open
		waitWorkspace(t, p, tester, func() bool {
			if v.problem != "" || v.media.problem != "" {
				t.Fatal(v.problem, v.media.problem)
			}
			return v.media.player != nil
		})
		handle, done := v.media.player, v.media.decoderClosed
		if handle.Playing() || handle.Duration() < time.Second || v.selection != p.composerFiles[""][i] || !tester.HasText("播放") {
			t.Fatal("incorrect audio source or transport")
		}
		slider, ok := tester.Find("播放进度")
		if !ok {
			t.Fatal("no audio scrubber")
		}
		tester.ClickAt(slider.X+slider.W/2, slider.Y+slider.H/2)
		waitWorkspace(t, p, tester, func() bool { return handle.Position() > 0 })
		tester.Key(0, ui.KeyEscape)
		tester.Frame()
		select {
		case <-done:
		default:
			t.Fatal("decoder survived dismissal")
		}
		if p.draftPreviews.open != nil || len(p.composerFiles[""]) != 2 {
			t.Fatal("dismiss disturbed attachments")
		}
	}
}
