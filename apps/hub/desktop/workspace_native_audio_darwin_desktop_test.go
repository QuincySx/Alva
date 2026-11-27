// INPUT: AAC, M4A and FLAC generated from silent PCM through the system converter.
// OUTPUT: No-window native codec admission, preparation, seek and cleanup regressions.
// POS: Exercises the macOS preview backend separately from MyGo UI and audible content.
//go:build desktop && darwin

package hubdesktop

import (
	"context"
	"encoding/binary"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/ebitengine/purego/objc"
)

func TestWorkspaceNativeAudioCompressedPreview(t *testing.T) {
	directory := t.TempDir()
	wave := filepath.Join(directory, "silent.wav")
	const samples = 22050
	pcm := make([]byte, 44+samples*2)
	copy(pcm, "RIFF\x00\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00")
	binary.LittleEndian.PutUint32(pcm[4:], uint32(len(pcm)-8))
	binary.LittleEndian.PutUint32(pcm[24:], 44100)
	binary.LittleEndian.PutUint32(pcm[28:], 88200)
	binary.LittleEndian.PutUint16(pcm[32:], 2)
	binary.LittleEndian.PutUint16(pcm[34:], 16)
	copy(pcm[36:], "data")
	binary.LittleEndian.PutUint32(pcm[40:], uint32(len(pcm)-44))
	if err := os.WriteFile(wave, pcm, 0600); err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		name, container, codec string
	}{
		{"silent.m4a", "m4af", "aac"},
		{"silent.aac", "adts", "aac"},
		{"silent.flac", "flac", "flac"},
	} {
		t.Run(test.name, func(t *testing.T) {
			path := filepath.Join(directory, test.name)
			cmd := exec.CommandContext(t.Context(), "/usr/bin/afconvert", "-f", test.container, "-d", test.codec, wave, path)
			if output, err := cmd.CombinedOutput(); err != nil {
				t.Fatalf("generate %s fixture: %v\n%s", test.container, err, output)
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			opened, err := openWorkspaceNativeAudio(t.Context(), data)
			if err != nil {
				t.Fatal(err)
			}
			p := opened.(*workspaceNativeAudio)
			defer p.Close()
			if p.Playing() || p.Position() != 0 || p.Duration() < 400*time.Millisecond || p.Duration() > 650*time.Millisecond {
				t.Fatalf("unexpected initial state: playing=%v, position=%s, duration=%s", p.Playing(), p.Position(), p.Duration())
			}
			p.Seek(200 * time.Millisecond)
			if at := p.Position(); at < 150*time.Millisecond || at > 250*time.Millisecond {
				t.Fatalf("seek to 200 ms landed at %s", at)
			}
			defer workspaceAudioPool()()
			if !objc.Send[bool](p.player, objc.RegisterName("prepareToPlay")) {
				t.Fatal("AVAudioPlayer rejected playback preparation")
			}
			if test.container == "m4af" {
				verifyWorkspaceNativeAudioCompletion(t, p)
			}
			delegate := p.delegate
			p.Close()
			p.Close()
			if _, retained := workspaceAudioDelegates.Load(delegate); retained || p.player != 0 || p.delegate != 0 || p.Playing() || p.Position() != 0 {
				t.Fatal("closed preview retained a playback resource or active state")
			}
		})
	}
}

func verifyWorkspaceNativeAudioCompletion(t *testing.T, p *workspaceNativeAudio) {
	t.Helper()
	workspaceAudioMessage(p.player, "setVolume:", float32(0))
	p.Play()
	waitWorkspaceAudioPlaying(t, p, true)
	p.Pause()
	waitWorkspaceAudioPlaying(t, p, false)
	p.Seek(p.Duration() - 200*time.Millisecond)
	p.Play()
	waitWorkspaceAudioPlaying(t, p, true)
	// Go's test goroutine does not run the Cocoa main loop. The playback
	// engine still reports whether the silent audio has ended.
	waitWorkspaceAudioPlaying(t, p, false)
}

func waitWorkspaceAudioPlaying(t *testing.T, p *workspaceNativeAudio, want bool) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for p.Playing() != want && p.Err() == nil && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if playing, err := p.Playing(), p.Err(); playing != want || err != nil {
		t.Fatalf("silent playback: playing=%v, want %v, err=%v", playing, want, err)
	}
}

func TestWorkspaceNativeAudioRejectsCanceledAndInvalidInput(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if p, err := openWorkspaceNativeAudio(ctx, []byte("not audio")); p != nil || !errors.Is(err, context.Canceled) {
		t.Fatalf("canceled open returned %T, %v", p, err)
	}
	if p, err := openWorkspaceNativeAudio(t.Context(), []byte("not audio")); p != nil || err == nil {
		t.Fatalf("invalid audio returned %T, %v", p, err)
	}
}
