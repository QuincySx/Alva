package product

import (
	"context"
	"errors"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub"
	mediaextension "github.com/QuincySx/Alva/extension/media"
	nativemedia "github.com/QuincySx/Alva/platform/system/media"
	private "github.com/QuincySx/Alva/platform/system/privatefs"
)

// MediaPlayback is an explicit native UI action. Construction reads the one
// selected verified derivative; Run is the separate caller-owned decode step.
// No HTTP endpoint accepts host executable/source paths through this method.
func (s *HubService) MediaPlayback(ctx context.Context, id, branchID, manifestURI string) (mediaextension.Manifest, *nativemedia.Playback, error) {
	return OpenDesktopPlayback(ctx, s, s.DataDirectory, id, branchID, manifestURI)
}

// OpenDesktopPlayback creates the window-local decoder from a verified Hub derivative.
func OpenDesktopPlayback(ctx context.Context, s interface {
	EffectiveSettings(context.Context, string) (hub.Settings, error)
	MediaPreview(context.Context, string, string, string) (mediaextension.Manifest, []byte, error)
}, directoryRoot, id, branchID, manifestURI string) (mediaextension.Manifest, *nativemedia.Playback, error) {
	settings, err := s.EffectiveSettings(ctx, id)
	if err != nil {
		return mediaextension.Manifest{}, nil, err
	}
	if !settings.MediaDecoder.Enabled || !settings.MediaDecoder.HostAccessApproved {
		return mediaextension.Manifest{}, nil, errors.New("local video playback requires separately approved explicit decoder paths")
	}
	manifest, data, err := s.MediaPreview(ctx, id, branchID, manifestURI)
	if err != nil {
		return mediaextension.Manifest{}, nil, err
	}
	if manifest.Artifact.MediaType != "video/mp4" || manifest.Output.Operation.Kind != "transcode_video" {
		return mediaextension.Manifest{}, nil, errors.New("play only completed silent transcode derivatives, not original media")
	}
	directory, err := private.EnsureDir(filepath.Join(directoryRoot, "media-playback"))
	if err != nil {
		return mediaextension.Manifest{}, nil, err
	}
	processor, err := nativemedia.NewProcessor(nativemedia.ProcessorConfig{FFmpeg: settings.MediaDecoder.FFmpeg, FFprobe: settings.MediaDecoder.FFprobe, TempDirectory: directory})
	if err != nil {
		return mediaextension.Manifest{}, nil, err
	}
	player, err := processor.NewPlayback(nativemedia.PlaybackInput{Data: data, SHA256: manifest.Artifact.SHA256, Width: manifest.Output.Width, Height: manifest.Output.Height, DurationMillis: manifest.Output.DurationMillis, Codec: manifest.Output.Codec, FrameRate: manifest.Output.FrameRate})
	return manifest, player, err
}

// AudioPlayback returns a hash-checked, canonical <=60s PCM derivative. Only
// the native UI owns its audio device voice; reading here starts no decoder,
// device, Agent or model. Uploaded originals never reach this surface.
func (s *HubService) AudioPlayback(ctx context.Context, id, branchID, manifestURI string) (mediaextension.Manifest, []byte, error) {
	manifest, data, err := s.MediaPreview(ctx, id, branchID, manifestURI)
	if err != nil {
		return mediaextension.Manifest{}, nil, err
	}
	if manifest.Artifact.MediaType != "audio/wav" || manifest.Output.Operation.Kind != "transcode_audio" {
		return mediaextension.Manifest{}, nil, errors.New("audio playback requires a completed canonical audio derivative")
	}
	return manifest, data, nil
}
