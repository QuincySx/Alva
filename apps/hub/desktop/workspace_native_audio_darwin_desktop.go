// INPUT: Verified local audio bytes and macOS AVFoundation through purego.
// OUTPUT: An owned in-memory AVAudioPlayer with controls and playback outcomes.
// POS: Native audio fallback for an explicitly selected project file preview.
//go:build desktop && darwin

package hubdesktop

import (
	"context"
	"errors"
	"fmt"
	"math"
	"runtime"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
	"github.com/ebitengine/purego/objc"
)

const (
	nativeAudioPending = iota
	nativeAudioFinished
	nativeAudioFailed
)

type workspaceNativeAudio struct {
	mu       sync.Mutex
	player   objc.ID
	delegate objc.ID
	duration time.Duration
	outcome  atomic.Uint32
	startErr error
}

// Delegate callbacks may arrive on a different OS thread. They only record
// outcomes, so stopping and releasing native objects never waits on a callback
// that is trying to take the player's lock.
var workspaceAudioDelegates sync.Map

var loadWorkspaceNativeAudio = sync.OnceValues(func() (objc.Class, error) {
	for _, path := range []string{
		"/System/Library/Frameworks/Foundation.framework/Foundation",
		"/System/Library/Frameworks/AVFoundation.framework/AVFoundation",
	} {
		if _, err := purego.Dlopen(path, purego.RTLD_NOW|purego.RTLD_GLOBAL); err != nil {
			return 0, fmt.Errorf("%w: %v", errWorkspaceNativeAudioUnavailable, err)
		}
	}
	protocol := objc.GetProtocol("AVAudioPlayerDelegate")
	if protocol == nil {
		return 0, errWorkspaceNativeAudioUnavailable
	}
	return objc.RegisterClass("AlvaWorkspaceAudioPreviewDelegate", objc.GetClass("NSObject"), []*objc.Protocol{protocol}, nil, []objc.MethodDef{
		{Cmd: objc.RegisterName("audioPlayerDidFinishPlaying:successfully:"), Fn: finishWorkspaceNativeAudio},
		{Cmd: objc.RegisterName("audioPlayerDecodeErrorDidOccur:error:"), Fn: failWorkspaceNativeAudio},
	})
})

func finishWorkspaceNativeAudio(delegate objc.ID, _ objc.SEL, _ objc.ID, success bool) {
	if outcome, ok := workspaceAudioDelegates.Load(delegate); ok {
		if success {
			outcome.(*atomic.Uint32).CompareAndSwap(nativeAudioPending, nativeAudioFinished)
		} else {
			outcome.(*atomic.Uint32).CompareAndSwap(nativeAudioPending, nativeAudioFailed)
		}
	}
}

func failWorkspaceNativeAudio(delegate objc.ID, _ objc.SEL, _, _ objc.ID) {
	if outcome, ok := workspaceAudioDelegates.Load(delegate); ok {
		outcome.(*atomic.Uint32).CompareAndSwap(nativeAudioPending, nativeAudioFailed)
	}
}

func workspaceAudioMessage(id objc.ID, name string, args ...any) objc.ID {
	return id.Send(objc.RegisterName(name), args...)
}

func workspaceAudioPool() func() {
	runtime.LockOSThread()
	pool := workspaceAudioMessage(objc.ID(objc.GetClass("NSAutoreleasePool")), "new")
	return func() {
		workspaceAudioMessage(pool, "drain")
		runtime.UnlockOSThread()
	}
}

func openWorkspaceNativeAudio(ctx context.Context, data []byte) (workspaceFileMediaPlayer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(data) == 0 {
		return nil, errors.New("音频文件为空")
	}
	delegateClass, err := loadWorkspaceNativeAudio()
	if err != nil {
		return nil, err
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	defer workspaceAudioPool()()
	source := workspaceAudioMessage(workspaceAudioMessage(objc.ID(objc.GetClass("NSData")), "alloc"),
		"initWithBytes:length:", unsafe.Pointer(unsafe.SliceData(data)), uintptr(len(data)))
	runtime.KeepAlive(data)
	if source == 0 {
		return nil, errors.New("无法在内存中加载音频")
	}
	defer workspaceAudioMessage(source, "release")
	var nativeErr objc.ID
	player := workspaceAudioMessage(workspaceAudioMessage(objc.ID(objc.GetClass("AVAudioPlayer")), "alloc"),
		"initWithData:error:", source, &nativeErr)
	if player == 0 {
		if nativeErr != 0 {
			message := objc.Send[string](workspaceAudioMessage(nativeErr, "localizedDescription"), objc.RegisterName("UTF8String"))
			return nil, fmt.Errorf("系统无法打开音频：%s", message)
		}
		return nil, errors.New("系统无法打开音频")
	}
	duration := workspaceNativeAudioTime(objc.Send[float64](player, objc.RegisterName("duration")))
	channels := objc.Send[uint](player, objc.RegisterName("numberOfChannels"))
	if duration <= 0 || channels == 0 || channels > 8 {
		workspaceAudioMessage(player, "release")
		return nil, errors.New("音频声道或时长超出预览范围")
	}
	delegate := workspaceAudioMessage(objc.ID(delegateClass), "new")
	if delegate == 0 {
		workspaceAudioMessage(player, "release")
		return nil, errors.New("无法创建系统音频预览")
	}
	preview := &workspaceNativeAudio{player: player, delegate: delegate, duration: duration}
	workspaceAudioDelegates.Swap(delegate, &preview.outcome)
	workspaceAudioMessage(player, "setDelegate:", delegate)
	if err := ctx.Err(); err != nil {
		preview.Close()
		return nil, err
	}
	return preview, nil
}

func workspaceNativeAudioTime(seconds float64) time.Duration {
	nanos := seconds * float64(time.Second)
	if math.IsNaN(nanos) || nanos <= 0 || nanos >= float64(math.MaxInt64) {
		return 0
	}
	return time.Duration(nanos)
}

func (p *workspaceNativeAudio) Play() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.player == 0 {
		return
	}
	defer workspaceAudioPool()()
	if p.outcome.Load() == nativeAudioFinished || p.position() >= p.duration {
		workspaceAudioMessage(p.player, "setCurrentTime:", float64(0))
	}
	p.outcome.Swap(nativeAudioPending)
	p.startErr = nil
	if !objc.Send[bool](p.player, objc.RegisterName("play")) {
		p.startErr = errors.New("本机音频输出无法开始播放")
	}
}

func (p *workspaceNativeAudio) Pause() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.player != 0 {
		defer workspaceAudioPool()()
		workspaceAudioMessage(p.player, "pause")
	}
}

func (p *workspaceNativeAudio) Playing() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.player == 0 {
		return false
	}
	defer workspaceAudioPool()()
	return objc.Send[bool](p.player, objc.RegisterName("isPlaying"))
}

func (p *workspaceNativeAudio) Seek(position time.Duration) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.player == 0 {
		return
	}
	defer workspaceAudioPool()()
	p.outcome.Swap(nativeAudioPending)
	workspaceAudioMessage(p.player, "setCurrentTime:", min(max(0, position), p.duration).Seconds())
}

func (p *workspaceNativeAudio) position() time.Duration {
	return min(p.duration, workspaceNativeAudioTime(objc.Send[float64](p.player, objc.RegisterName("currentTime"))))
}

func (p *workspaceNativeAudio) Position() time.Duration {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.player == 0 {
		return 0
	}
	if p.outcome.Load() == nativeAudioFinished {
		return p.duration
	}
	defer workspaceAudioPool()()
	return p.position()
}

func (p *workspaceNativeAudio) Duration() time.Duration {
	return p.duration
}

func (p *workspaceNativeAudio) Err() error {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.outcome.Load() == nativeAudioFailed {
		return errors.New("系统音频解码中断")
	}
	return p.startErr
}

func (p *workspaceNativeAudio) Close() {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.player == 0 {
		return
	}
	defer workspaceAudioPool()()
	workspaceAudioDelegates.Delete(p.delegate)
	workspaceAudioMessage(p.player, "setDelegate:", objc.ID(0))
	workspaceAudioMessage(p.player, "stop")
	workspaceAudioMessage(p.player, "release")
	workspaceAudioMessage(p.delegate, "release")
	p.player, p.delegate = 0, 0
}
