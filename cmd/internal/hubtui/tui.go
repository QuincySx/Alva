package hubtui

import (
	"context"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

type tuiPage int

const (
	tuiHome tuiPage = iota
	tuiAddress
	tuiConsent
	tuiLoading
	tuiList
	tuiView
	tuiGrant
	tuiWrite
	tuiDisconnected
)

// Workers never mutate the UI. A result is applied on the reader loop, or
// discarded after joining the worker when the user leaves the current page.
type tuiJob struct {
	cancel context.CancelFunc
	done   chan func()
}

func startTUIJob(ctx context.Context, run func(context.Context) func()) tuiJob {
	ctx, cancel := context.WithCancel(ctx)
	done := make(chan func(), 1)
	go func() { done <- run(ctx) }()
	return tuiJob{cancel, done}
}

func (j *tuiJob) stop() {
	if j.cancel != nil {
		j.cancel()
		<-j.done
		*j = tuiJob{}
	}
}

func (j *tuiJob) update() bool {
	select {
	case apply := <-j.done:
		j.cancel()
		*j = tuiJob{}
		apply()
		return true
	default:
		return false
	}
}

type workbenchTUI struct {
	connect           func(workbench.Config) (workbench.Client, error)
	config            workbench.Config
	client            workbench.Client
	page              tuiPage
	index             int
	targets           []workbench.Terminal
	frames            chan workbench.Screen
	frame             workbench.Screen
	observing         bool
	applicationCursor bool
	rows, scroll      int
	read              tuiJob
	keyboard          *workbench.Keyboard
	notice            string
}

func (u *workbenchTUI) revoke() {
	if u.page == tuiWrite || u.page == tuiGrant {
		u.page, u.notice = tuiView, ""
		u.applicationCursor = false
	}
	if k := u.keyboard; k != nil {
		u.keyboard = nil
		k.Cancel()
		if err := k.Wait(); err != nil && !errors.Is(err, context.Canceled) {
			u.notice = err.Error()
		}
	}
}

func (u *workbenchTUI) stop() {
	u.revoke()
	u.read.stop()
	u.frames, u.frame, u.observing = nil, workbench.Screen{}, false
	u.scroll = 0
}

func (u *workbenchTUI) update() bool {
	if u.read.update() {
		return true
	}
	if k := u.keyboard; k != nil {
		select {
		case <-k.Done():
			u.revoke()
			if u.notice == "" {
				u.notice = "输入已断开"
			}
			return true
		default:
		}
	}
	select {
	case u.frame = <-u.frames:
		u.observing = true
		return true
	default:
		return false
	}
}

func (u *workbenchTUI) list(ctx context.Context) {
	client, err := u.connect(u.config)
	if err != nil {
		u.notice = err.Error()
		return
	}
	u.page, u.client, u.notice = tuiLoading, client, ""
	u.read = startTUIJob(ctx, func(ctx context.Context) func() {
		items, err := client.List(ctx)
		return func() {
			if err != nil {
				u.page, u.notice = tuiConsent, err.Error()
				return
			}
			u.page, u.targets, u.index = tuiList, items, 0
		}
	})
}

func (u *workbenchTUI) watch(ctx context.Context) {
	client, target := u.client, u.targets[u.index]
	frames := make(chan workbench.Screen, 1)
	u.page, u.frames, u.notice = tuiView, frames, ""
	u.read = startTUIJob(ctx, func(ctx context.Context) func() {
		err := client.Watch(ctx, target, func(frame workbench.Screen) {
			// These are complete decoded grids, never raw VT bytes. The
			// observer owns this slot and replaces any unpainted frame.
			select {
			case <-frames:
			default:
			}
			select {
			case frames <- frame:
			case <-ctx.Done():
			}
		})
		return func() {
			u.revoke()
			select {
			case u.frame = <-frames:
			default:
			}
			u.observing = false
			u.page, u.frames, u.notice = tuiDisconnected, nil, "终端已断开"
			if err != nil {
				u.notice += " · " + err.Error()
			}
		}
	})
}

// A tty read can contain a burst of repeats. Coalesce its ordinary keys
// without splitting a paste or making later keys compete for queue slots.
func (u *workbenchTUI) input(ctx context.Context, keys []tuiKey, w, h int) (running, dirty bool) {
	consentShown := u.page == tuiConsent
	for len(keys) > 0 {
		key := keys[0]
		// A key repeat in the same tty read cannot confirm a target and
		// startup warning we have not drawn yet. Still honor Esc and Ctrl+C.
		if u.page != tuiConsent {
			consentShown = false
		} else if !consentShown && key.enter() {
			keys = keys[1:]
			continue
		}
		if u.page == tuiWrite && !key.local() {
			mode := u.applicationCursor
			var packet []byte
			var err error
			switch key.name {
			case "Paste":
				keys = keys[1:]
				packet, err = workbench.Paste(key.text, u.frame.BracketedPaste)
			case "InvalidPaste":
				err = errors.New("粘贴内容过长或含控制字符")
			default:
				for len(keys) > 0 && !keys[0].local() {
					key = keys[0]
					if key.name == "Paste" || key.name == "InvalidPaste" {
						break
					}
					keys = keys[1:]
					packet = u.appendKey(packet, key)
				}
			}
			if err == nil {
				err = u.keyboard.Write(packet)
			}
			if err != nil {
				// Drop the rest of this read too. In particular, an Enter
				// after rejected paste must not submit a partial command.
				u.revoke()
				u.notice = err.Error()
				return true, true
			}
			// Echo and cursor motion arrive only through the observer.
			dirty = dirty || mode != u.applicationCursor
			continue
		}
		keys = keys[1:]
		if !u.fits(w, h) && !key.local() && key.name != "Escape" && key.text != "\x03" {
			continue
		}
		if !u.key(ctx, key) {
			return false, false
		}
		dirty = true
	}
	return true, dirty
}

func (u *workbenchTUI) appendKey(packet []byte, key tuiKey) []byte {
	if key.name == "" || key.name == "Raw" {
		return append(packet, key.text...)
	}
	if key.name == "F12" && u.config.ManualCursor(u.frame) {
		u.applicationCursor = !u.applicationCursor
		return packet
	}
	return append(packet, workbench.Key(key.name, u.frame.ApplicationCursor || u.applicationCursor)...)
}

func (u *workbenchTUI) back() bool {
	u.notice = ""
	switch u.page {
	case tuiHome:
		return false
	case tuiAddress:
		u.page, u.index = tuiHome, 1
	case tuiConsent:
		u.page, u.index = tuiHome, 0
		if u.config.Host != "" {
			u.page = tuiAddress
		}
	case tuiLoading, tuiList:
		u.stop()
		u.page, u.targets, u.index, u.client = tuiConsent, nil, 0, nil
	case tuiView, tuiDisconnected:
		u.stop()
		u.page = tuiList
	case tuiGrant, tuiWrite:
		u.revoke()
	}
	return true
}

func (u *workbenchTUI) key(ctx context.Context, key tuiKey) bool {
	if key.local() {
		u.revoke()
		return true
	}
	if key.name == "Raw" && key.text == "\x03" {
		return false
	}
	if key.name == "Escape" {
		return u.back()
	}
	if u.page == tuiDisconnected || key.name == "Paste" && u.page != tuiAddress {
		return true
	}
	if u.page != tuiView {
		u.notice = ""
	}
	next := key.name == "Down" || key.name == "Tab"
	prev := key.name == "Up"
	enter := key.enter()
	switch u.page {
	case tuiHome:
		switch {
		case next || prev:
			u.index = 1 - u.index
		case enter:
			if u.index == 1 {
				u.page = tuiAddress
			} else {
				u.config.Host, u.page = "", tuiConsent
			}
		case key.text == "q":
			return false
		}
	case tuiAddress:
		if enter {
			u.config.Host = strings.TrimSpace(u.config.Host)
			if u.config.Host != "" {
				u.page = tuiConsent
			}
		} else {
			u.editHost(key)
		}
	case tuiConsent:
		if enter {
			u.list(ctx)
		}
	case tuiList:
		switch {
		case key.text == "r":
			u.list(ctx)
		case next && u.index+1 < len(u.targets):
			u.index++
		case prev && u.index > 0:
			u.index--
		case enter && len(u.targets) > 0:
			u.watch(ctx)
		}
	case tuiView:
		switch {
		case u.observing && key.text == "i":
			u.page, u.scroll, u.notice = tuiGrant, 0, ""
		case key.name == "PageUp":
			u.scroll += max(1, u.rows-1)
		case key.name == "PageDown":
			u.scroll = max(0, u.scroll-max(1, u.rows-1))
		case key.name == "Up":
			u.scroll++
		case key.name == "Down":
			u.scroll = max(0, u.scroll-1)
		case key.name == "End":
			u.scroll = 0
		}
	case tuiGrant:
		if enter && u.observing && ctx.Err() == nil {
			u.keyboard = workbench.StartInput(ctx, u.client, u.targets[u.index])
			u.page = tuiWrite
		}
	}
	return true
}

func (u *workbenchTUI) editHost(key tuiKey) {
	host := u.config.Host
	switch {
	case key.name == "Backspace" || key.name == "Raw" && key.text == "\b":
		_, n := utf8.DecodeLastRuneInString(host)
		u.config.Host = host[:len(host)-n]
	case key.name == "InvalidPaste" || key.name == "Paste" && strings.ContainsAny(key.text, "\r\n\t"):
		u.notice = "请粘贴单行主机名"
	case key.name == "" || key.name == "Paste":
		if len(host)+len(key.text) > 255 {
			u.notice = "输入过长"
		} else {
			u.config.Host += key.text
		}
	}
}
