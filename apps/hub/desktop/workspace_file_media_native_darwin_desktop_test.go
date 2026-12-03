// INPUT: Synthetic MP4 and MOV project files, AVFoundation, and MyGo's headless view on a live macOS run loop.
// OUTPUT: Native paused frame, play/pause progression, and release for both video containers.
// POS: [L7 Hub UI test] Opt-in macOS platform media acceptance without creating an application window.
//go:build desktop && darwin && e2e

package hubdesktop

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/egoist/mygo/ui"
)

func TestDraftVideosOpenSelectedOriginalPausedAndClose(t *testing.T) {
	if os.Getenv("ALVA_FILE_VIDEO_TEST") != "1" {
		t.Skip("requires macOS media loop")
	}
	p := NewNativePage(durableWorkspaceService(t))
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	t.Cleanup(func() { p.draftPreviews.clear() })
	p.loadWorkspaceDraft()
	waitWorkspace(t, p, tester, func() bool { return p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known })
	dir := t.TempDir()
	var paths []string
	for _, name := range []string{"preview.mp4", "preview.mov"} {
		raw, err := os.ReadFile(filepath.Join("testdata", name))
		if err != nil {
			t.Fatal(err)
		}
		path := filepath.Join(dir, name)
		if err := os.WriteFile(path, raw, 0600); err != nil {
			t.Fatal(err)
		}
		paths = append(paths, path)
	}
	p.captureWorkspaceFilePaths(paths)
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 2 })
	for i, path := range paths {
		if err := os.Remove(path); err != nil {
			t.Fatal(err)
		}
		if err := tester.Click("预览" + filepath.Base(path)); err != nil {
			t.Fatal(err)
		}
		preview := p.draftPreviews.open
		settleResource(t, p, tester, func() bool {
			if preview.problem != "" {
				t.Fatal(preview.problem)
			}
			if preview.media.problem != "" {
				t.Fatal(preview.media.problem)
			}
			return preview.media.video != nil && preview.media.video.Ready()
		})
		v := preview.media.video
		if v.Playing() || preview.selection != p.composerFiles[""][i] {
			t.Fatal("wrong video or autoplay")
		}
		if err := tester.Click("播放"); err != nil {
			t.Fatal(err)
		}
		settleResource(t, p, tester, func() bool { return v.Position() > 75*time.Millisecond })
		if err := tester.Click("暂停"); err != nil {
			t.Fatal(err)
		}
		slider, ok := tester.Find("播放进度")
		if !ok {
			t.Fatal("no seek control")
		}
		tester.ClickAt(slider.X+slider.W*0.8, slider.Y+slider.H/2)
		settleResource(t, p, tester, func() bool { return v.Position() > 600*time.Millisecond })
		tester.Key(0, ui.KeyEscape)
		tester.Frame()
		if p.draftPreviews.open != nil || v.Playing() {
			t.Fatal("dismiss did not release the player")
		}
	}
}

func TestWorkspaceFileMediaNativeVideo(t *testing.T) {
	if os.Getenv("ALVA_FILE_VIDEO_TEST") != "1" {
		t.Skip("run with ALVA_FILE_VIDEO_TEST=1 for the macOS media run loop")
	}
	files := map[string]string{"plain.txt": "sample"}
	for _, ext := range []string{"mp4", "mov"} {
		name := "preview." + ext
		data, err := os.ReadFile("testdata/" + name)
		if err != nil {
			t.Fatal(err)
		}
		files[name] = string(data)
	}
	p, tester := openWorkspaceMediaFixture(t, files)
	for _, name := range []string{"preview.mp4", "preview.mov"} {
		t.Run(name, func(t *testing.T) {
			waitWorkspaceMedia(t, p, tester, name)
			v := p.resources.fileMedia.video
			settleResource(t, p, tester, func() bool {
				if err := v.Err(); err != nil {
					t.Fatal(err)
				}
				return v.Ready()
			})
			if w, h := v.Size(); w != 64 || h != 48 || v.Playing() || v.Duration() < time.Second {
				t.Fatalf("video first frame = %dx%d, playing=%t, duration=%s", w, h, v.Playing(), v.Duration())
			}
			bounds, found := tester.Find("Project media picture")
			if !found || bounds.W < 64 || bounds.H < 48 {
				t.Fatal("the paused player has no actual picture", bounds)
			}
			center := tester.Image().RGBAAt(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2))
			if center.R < 220 || center.G > 30 || center.B > 30 {
				t.Fatalf("decoded paused video did not paint its red frame: %v", center)
			}
			saveChatScreenshot(t, tester, "project-file-"+name+".png")
			connectionClick(t, tester, "播放")
			settleResource(t, p, tester, func() bool { return v.Position() >= 150*time.Millisecond })
			connectionClick(t, tester, "暂停")
			if v.Playing() {
				t.Fatal("the native player did not pause")
			}
			slider, found := tester.Find("播放进度")
			if !found || slider.W <= 0 {
				t.Fatal("the native video has no seek control", slider)
			}
			tester.ClickAt(slider.X+slider.W*0.8, slider.Y+slider.H/2)
			settleResource(t, p, tester, func() bool {
				pixel := tester.Image().RGBAAt(int(bounds.X+bounds.W/2), int(bounds.Y+bounds.H/2))
				return v.Position() > 600*time.Millisecond && pixel.R < 30 && pixel.G < 30 && pixel.B > 220
			})
			connectionClick(t, tester, "Open resource plain.txt")
			if p.resources.fileMedia.player != nil || v.Playing() {
				t.Fatal("changing the current file left video playback open")
			}
		})
	}
}

func TestWorkspaceFileMediaNativeM4A(t *testing.T) {
	if os.Getenv("ALVA_FILE_VIDEO_TEST") != "1" {
		t.Skip("run with ALVA_FILE_VIDEO_TEST=1 for the macOS media run loop")
	}
	dir := t.TempDir()
	input, output := filepath.Join(dir, "test.wav"), filepath.Join(dir, "test.m4a")
	if err := os.WriteFile(input, workspaceWAVTestData(), 0600); err != nil {
		t.Fatal(err)
	}
	cmd := exec.CommandContext(t.Context(), "/usr/bin/afconvert", "-f", "m4af", "-d", "aac", input, output)
	if result, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("generate silent audio fixture: %v\n%s", err, result)
	}
	data, err := os.ReadFile(output)
	if err != nil {
		t.Fatal(err)
	}
	p, tester := openWorkspaceMediaFixture(t, map[string]string{"test.m4a": string(data), "plain.txt": "quiet"})
	waitWorkspaceMedia(t, p, tester, "test.m4a")
	player, ok := p.resources.fileMedia.player.(*workspaceNativeAudio)
	if !ok || player.Playing() || player.Duration() < time.Second {
		t.Fatal("M4A did not load paused through the native audio backend")
	}
	connectionClick(t, tester, "播放")
	settleResource(t, p, tester, func() bool { return player.Position() >= 80*time.Millisecond })
	connectionClick(t, tester, "暂停")
	if player.Playing() {
		t.Fatal("the native audio player did not pause")
	}
	connectionClick(t, tester, "Open resource plain.txt")
	if p.resources.fileMedia.player != nil || player.Playing() || player.player != 0 || player.delegate != 0 {
		t.Fatal("changing files retained native audio resources")
	}
}
