// INPUT: Verified audio bytes and caller context on non-macOS builds.
// OUTPUT: Explicit native audio unavailability.
// POS: Leaves the existing portable playback backend in control.
//go:build desktop && !darwin

package hubdesktop

import "context"

func openWorkspaceNativeAudio(ctx context.Context, _ []byte) (workspaceFileMediaPlayer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errWorkspaceNativeAudioUnavailable
}
