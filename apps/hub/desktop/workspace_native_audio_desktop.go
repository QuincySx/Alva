// INPUT: Platform backend availability for project file playback.
// OUTPUT: A shared error for unavailable native audio previews.
// POS: Keeps platform availability explicit for the desktop media controller.
//go:build desktop

package hubdesktop

import "errors"

var errWorkspaceNativeAudioUnavailable = errors.New("当前系统不支持此音频格式的原生预览")
