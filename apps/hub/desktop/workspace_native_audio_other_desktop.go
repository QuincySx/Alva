//go:build desktop && !darwin

package hubdesktop

import "context"

func openWorkspaceNativeAudio(ctx context.Context, _ []byte) (workspaceFileMediaPlayer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return nil, errWorkspaceNativeAudioUnavailable
}
