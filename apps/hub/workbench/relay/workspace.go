package relay

import (
	"context"
	"errors"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"golang.org/x/net/websocket"
)

const MaxTabs = 16

// Old brokers ignore this optional upgrade header. Old viewers still
// select with f1, so they will never receive an unknown activity opcode.
const activityHeader = "Alva-Workspace-Activity"

type TabActivity byte

const (
	TabIdle TabActivity = iota
	TabRunning
	TabWaiting
)

// Tab is a host-side grant. Only a label, invitation-local index, kind
// and activity are published. Selection never accepts a path or host ID.
type Tab struct {
	Label        string
	Conversation GUIHandler
	Activity     func(context.Context) TabActivity
	Client       workbench.Client
	Terminal     workbench.Terminal
}

func ShareWorkspace(ctx context.Context, cfg Config, tabs []Tab, announce func(string) error) error {
	bad := errors.New("invalid workspace invitation")
	if len(tabs) == 0 || len(tabs) > MaxTabs || announce == nil || cfg.Lifetime <= 0 || cfg.Lifetime > time.Hour || cfg.FilesRoot != "" || cfg.TerminalID != "" || cfg.Backend != "" {
		return bad
	}
	h := host{vt: cfg.VTStream}
	for _, tab := range tabs {
		if (tab.Client != nil && tab.Label == "") || len(tab.Label) > 256 || !utf8.ValidString(tab.Label) || (tab.Conversation == nil) == (tab.Client == nil) {
			return bad
		}
		if tab.Client != nil && (tab.Terminal.ID == "" || tab.Terminal.Identity == "") {
			return bad
		}
		h.tabs = append(h.tabs, host{redactTarget: true, label: tab.Label, gui: tab.Conversation, activity: tab.Activity, backend: "hc", target: tab.Terminal, client: tab.Client, allowInput: cfg.AllowInput, vt: cfg.VTStream})
	}
	remote, err := cfg.remote(ctx)
	if err != nil {
		return err
	}
	tls, err := cfg.viewerTLS()
	if err != nil {
		return err
	}
	if remote != nil {
		return remote.share(ctx, h, cfg.Lifetime, announce)
	}
	return serve(ctx, h, cfg, tls, announce)
}

// Time-multiplex subscriptions on a single authenticated socket. Switching
// cancels and joins the old watch and input owner before acknowledging the
// next slot. The viewer stops sending actions until the ack arrives.
func (h host) switchboard(ctx context.Context, conn *websocket.Conn, read func() ([]byte, error), write func(any) error) {
	if !h.channels {
		return
	}
	manifest := payload{syncwire.Version, 0xf0, byte(len(h.tabs))}
	for _, tab := range h.tabs {
		manifest.flags(tab.gui != nil)
		manifest.text(tab.label)
	}
	if write([]byte(manifest)) != nil {
		return
	}
	incoming := make(chan []byte)
	life, stop := context.WithCancel(ctx)
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		defer stop()
		for {
			msg, err := read()
			if err != nil {
				return
			}
			select {
			case incoming <- msg:
			case <-life.Done():
				return
			}
		}
	}()
	defer func() { stop(); interrupt(conn); <-drained }()
	var cancel context.CancelFunc
	var finished chan struct{}
	var mailbox chan []byte
	clear := func() {
		if cancel != nil {
			cancel()
			<-finished
			cancel = nil
			finished = nil
			mailbox = nil
		}
	}
	defer clear()
	var activity <-chan uint32
	var joined chan struct{}
	defer func() {
		if joined != nil {
			stop()
			<-joined
		}
	}()
	for {
		select {
		case <-life.Done():
			return
		case <-finished:
			clear()
			if write([]byte{1, 0xf3}) != nil {
				return
			}
		case mask := <-activity:
			// Waiting is a subset of active. Omit its two bytes when empty.
			frame := []byte{syncwire.Version, 0xf4, byte(mask), byte(mask >> 8)}
			if mask>>16 != 0 {
				frame = append(frame, byte(mask>>16), byte(mask>>24))
			}
			if write(frame) != nil {
				return
			}
		case msg := <-incoming:
			if len(msg) == 2 && msg[0] == syncwire.Version && msg[1] == 0xf4 {
				if activity != nil {
					return
				}
				out := make(chan uint32)
				joined = make(chan struct{})
				activity = out
				go func() { defer close(joined); h.watchActivity(life, out) }()
				continue
			}
			if len(msg) == 3 && msg[0] == 1 && msg[1] == 0xf1 {
				index := msg[2]
				if int(index) >= len(h.tabs) {
					return
				}
				clear()
				if write([]byte{1, 0xf2, index}) != nil {
					return
				}
				tab := h.tabs[index]
				tab.path = h.path
				tab.channels = true
				tab.vt = tab.vt && h.vt
				child, release := context.WithCancel(life)
				cancel = release
				ch := make(chan []byte, 4)
				mailbox = ch
				done := make(chan struct{})
				finished = done
				go func() {
					defer close(done)
					tab.serveTab(child, conn, func(ctx context.Context) ([]byte, error) {
						select {
						case <-ctx.Done():
							return nil, ctx.Err()
						case m := <-ch:
							return m, nil
						}
					}, write, false)
				}()
				continue
			}
			if mailbox == nil {
				continue
			}
			select {
			case mailbox <- msg:
			case <-life.Done():
				return
			case <-finished:
				clear()
				if write([]byte{1, 0xf3}) != nil {
					return
				}
			}
		}
	}
}

// Observe only the granted slots. This path never attaches a PTY, reads
// transcripts or acquires input. A slow check cannot block tab switching.
func (h host) watchActivity(ctx context.Context, out chan<- uint32) {
	var last uint32
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		var mask uint32
		for i, t := range h.tabs {
			if ctx.Err() != nil {
				return
			}
			if t.gui == nil || t.activity == nil {
				continue
			}
			switch t.activity(ctx) {
			case TabWaiting:
				mask |= 1 << (16 + i)
				fallthrough
			case TabRunning:
				mask |= 1 << i
			}
		}
		if mask != last {
			select {
			case <-ctx.Done():
				return
			case out <- mask:
				last = mask
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
		}
	}
}
