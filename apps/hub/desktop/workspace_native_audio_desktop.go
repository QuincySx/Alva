//go:build desktop

package hubdesktop

import "errors"

var errWorkspaceNativeAudioUnavailable = errors.New("当前系统不支持此音频格式的原生预览")
