package relay

import (
	"context"
	"encoding/json"
	"errors"
	"github.com/QuincySx/Alva/apps/hub/workbench/link"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"strings"
	"sync"
	"time"
	"unicode"

	"golang.org/x/net/websocket"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/platform/system/strictjson"
)

// Keep the existing ready message layout for both JSON and binary viewers.
const terminalBackend = "hc"

// The host alone owns the target identity. A viewer cannot supply a
// replacement ID, command, URL, or host path.
type host struct {
	routes       *routeOwner
	dev          func(context.Context, *publicStream)
	path         link.Path
	tabs         []host
	label        string
	activity     func(context.Context) TabActivity
	redactTarget bool
	vt           bool
	channels     bool
	gui          GUIHandler
	files        *projectfiles.Browser
	device       string
	target       workbench.Terminal
	client       workbench.Client
	allowInput   bool
}

type action struct {
	bracketed   bool
	hidden      bool
	channels    bool
	Seq         uint64 `json:"seq"`
	Gzip        bool   `json:"gzip"`
	Path        string `json:"path"`
	Request     uint64 `json:"request"`
	Offset      int    `json:"offset"`
	Revision    string `json:"revision"`
	Type        string `json:"type"`
	Key         string `json:"key"`
	Text        string `json:"text"`
	Application bool   `json:"application"`
}

func (h host) connect(ctx context.Context, authority, token string, registered func() error) error {
	config, err := websocket.NewConfig("ws://"+authority+"/host", "http://"+authority)
	if err != nil {
		return err
	}
	if len(h.tabs) > 0 {
		config.Header.Set(activityHeader, "1")
	}
	for ctx.Err() == nil {
		conn, err := config.DialContext(ctx)
		if err != nil {
			return err
		}
		err = h.accept(ctx, conn, token, registered)
		if err != nil {
			return err
		}
		// The previous observation and keyboard have joined. Register the
		// replacement immediately so a browser reload can reconnect.
	}
	return ctx.Err()
}

func (h host) accept(ctx context.Context, conn *websocket.Conn, token string, registered func() error) error {
	conn.MaxPayloadBytes = 64 << 10
	defer conn.Close()
	stop := context.AfterFunc(ctx, func() { _ = conn.SetDeadline(time.Now()) })
	defer stop()
	_ = conn.SetDeadline(time.Now().Add(5 * time.Second))
	if err := websocket.JSON.Send(conn, map[string]string{"type": "join", "token": token}); err != nil {
		return err
	}
	var state struct {
		Type     string
		VT       bool
		Channels bool
	}
	if err := websocket.JSON.Receive(conn, &state); err != nil {
		return err
	}
	if state.Type == "busy" {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(100 * time.Millisecond):
			return nil
		}
	}
	if state.Type != "waiting" {
		return errors.New("中继未接受工作台连接")
	}
	if err := registered(); err != nil {
		return err
	}
	_ = conn.SetDeadline(time.Time{})
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if err := websocket.JSON.Receive(conn, &state); err != nil {
		return nil
	}
	if state.Type != "connected" {
		return errors.New("中继配对失败")
	}
	h.channels = state.Channels
	h.vt = h.vt && state.VT
	var writeMu sync.Mutex
	h.session(ctx, conn, func() ([]byte, error) {
		var f wireFrame
		if err := applicationFrame.Receive(conn, &f); err != nil {
			return nil, err
		}
		if f.binary != (h.gui != nil || h.channels) {
			return nil, errWire
		}
		return f.data, nil
	}, func(msg any) error {
		writeMu.Lock()
		defer writeMu.Unlock()
		if b, ok := msg.([]byte); ok {
			return (wireFrame{b, true}).send(conn)
		}
		b, err := json.Marshal(msg)
		if err != nil {
			return err
		}
		return sendText(conn, b)
	})
	return nil
}

// One writer owns the socket. A slow viewer may miss intermediate snapshots,
// never terminal bytes. Closing either stream immediately revokes input.
func (h host) session(parent context.Context, conn *websocket.Conn, read func() ([]byte, error), write func(any) error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	stop := context.AfterFunc(ctx, func() { interrupt(conn) })
	defer stop()
	if len(h.tabs) > 0 {
		h.switchboard(ctx, conn, read, write)
		return
	}
	h.serveTab(ctx, conn, func(context.Context) ([]byte, error) { return read() }, write, true)
}
func (h host) serveTab(parent context.Context, conn *websocket.Conn, receive func(context.Context) ([]byte, error), write func(any) error, exclusive bool) {
	ctx, cancel := context.WithCancel(parent)
	read := func() ([]byte, error) { return receive(ctx) }
	var tasks sync.WaitGroup
	stop := context.AfterFunc(ctx, func() {
		if exclusive {
			interrupt(conn)
		}
	})
	defer func() {
		cancel()
		if exclusive {
			interrupt(conn)
		}
		tasks.Wait()
		stop()
	}()
	if h.gui != nil {
		requests := make(chan GUIAction)
		tasks.Go(func() {
			defer cancel()
			for {
				raw, e := read()
				if e != nil {
					return
				}
				a, e := syncwire.DecodeAction(raw)
				if e != nil {
					return
				}
				select {
				case requests <- a:
				case <-ctx.Done():
					return
				}
			}
		})
		// Per-connection storage. The ordered writer consumes the entire
		// frame before the callback returns. Never reuse across invitations.
		var frame []byte
		h.gui(ctx, requests, func(g syncwire.GUI) bool {
			msg, err := syncwire.EncodeGUIInto(frame, g)
			if err != nil {
				return false
			}
			if cap(msg) <= syncwire.MaxFrameBytes {
				frame = msg
			}
			return ctx.Err() == nil && write(msg) == nil
		})
		return
	}
	observer, canVT := h.client.(workbench.VTObserver)
	var vtOut chan workbench.VTEvent
	var vtGzip bool
	if canVT && h.vt && h.channels {
		if write([]byte{1, 0x3e}) != nil {
			return
		}
		timeout := time.AfterFunc(12*time.Second, cancel)
		answer, e := read()
		timeout.Stop()
		if e != nil || len(answer) != 3 || answer[0] != 1 || answer[1] != 0x3e || answer[2] > 2 {
			return
		}
		if answer[2] != 0 {
			vtOut = make(chan workbench.VTEvent)
			vtGzip = answer[2] == 2 && h.path.Compress()
		}
	}
	events := make(chan action)
	tasks.Go(func() {
		defer cancel()
		for {
			raw, err := read()
			if err != nil {
				return
			}
			var a action
			if h.channels {
				a, err = terminalAction(raw)
				a.channels = true
			} else {
				a, err = strictjson.DecodeObject[action](raw, strictjson.DecodeOptions{MaxBytes: 64 << 10, Required: []string{"type"}, RejectNull: true})
			}
			if err != nil {
				return
			}
			select {
			case events <- a:
			case <-ctx.Done():
				return
			}
		}
	})
	// Keep slow filesystem work off the terminal writer. One in-flight read
	// per viewer, with no replay queue across disconnects.
	requests := make(chan action, 1)
	replies := make(chan fileReply)
	if h.files != nil {
		tasks.Go(func() {
			for {
				select {
				case <-ctx.Done():
					return
				case a := <-requests:
					reply := browse(ctx, h.files, a)
					select {
					case replies <- reply:
					case <-ctx.Done():
						return
					}
				}
			}
		})
	}
	fileBusy := false
	frames := make(chan workbench.Screen, 1)
	ended := make(chan error, 1)
	tasks.Go(func() {
		if vtOut != nil {
			raw := make(chan workbench.VTEvent)
			result := make(chan error, 1)
			go func() {
				defer close(raw)
				result <- observer.WatchVT(ctx, h.target, func(e workbench.VTEvent) error {
					select {
					case raw <- e:
						return nil
					case <-ctx.Done():
						return ctx.Err()
					}
				})
			}()
			batchVT(ctx, raw, vtOut)
			err := <-result
			if !errors.Is(err, workbench.ErrVTUnavailable) || ctx.Err() != nil {
				ended <- err
				return
			}
		}
		ended <- h.client.Watch(ctx, h.target, func(s workbench.Screen) {
			select {
			case <-frames:
			default:
			}
			select {
			case frames <- s:
			case <-ctx.Done():
			}
		})
	})
	send := func(msg any) bool {
		return ctx.Err() == nil && write(msg) == nil
	}
	sendBytes := func(b []byte) bool { return len(b) <= syncwire.MaxFrameBytes && send(b) }
	sendFile := func(reply fileReply) bool {
		if !h.channels {
			return send(reply)
		}
		return sendBytes(reply.metadata()) && (len(reply.body) == 0 || syncwire.WriteBody(syncwire.Stream, fileStream, reply.Request, reply.body, sendBytes))
	}
	notify := func(message string) bool {
		if h.channels {
			p := payload{syncwire.Version, errorData}
			p.text(message)
			return send([]byte(p))
		}
		return send(map[string]any{"type": "error", "message": message})
	}
	state := func(active bool) bool {
		if h.channels {
			p := payload{syncwire.Version, controlData}
			p.flags(active)
			return send([]byte(p))
		}
		return send(map[string]any{"type": "control", "active": active})
	}
	var keyboard *workbench.Keyboard
	var attached, finished <-chan struct{}
	release := func() {
		if keyboard != nil {
			keyboard.Cancel()
			_ = keyboard.Wait()
			keyboard, attached, finished = nil, nil, nil
		}
	}
	defer release()
	ready := false
	var screen workbench.Screen
	var stream renderStream
	sendGrid := func(frame *renderFrame) bool {
		if !h.channels {
			return send(stream.encode(frame))
		}
		op, b := gridBytes(frame, stream.gzip)
		return syncwire.WriteBody(syncwire.Frame, op, frame.Seq, b, sendBytes)
	}
	var sent, acked uint64
	pending, hidden := false, false
	for {
		if pending && !hidden && !stream.blocked() && (!h.channels || stream.seq == stream.painted) {
			pending = false
			// Prefer a snapshot already waiting when an acknowledgement arrives.
			select {
			case screen = <-frames:
			default:
			}
			if frame := stream.next(screen, false); frame != nil && !sendGrid(frame) {
				return
			}
		}
		nextVT := vtOut
		if hidden || sent-acked >= 4 {
			nextVT = nil
		}
		select {
		case e := <-nextVT:
			if !ready {
				if !sendBytes(h.readyData(false)) {
					return
				}
				ready = true
			}
			if len(e.Data) == 0 {
				b := syncwire.AppendU16([]byte{1, 0x3f}, uint16(e.Cols))
				if !sendBytes(syncwire.AppendU16(b, uint16(e.Rows))) {
					return
				}
			} else {
				sent++
				if !writeVT(sent, e.Data, vtGzip, sendBytes) {
					return
				}
			}
		case <-ctx.Done():
			return
		case <-ended:
			release()
			notify("共享终端已断开，请在电脑上核对原终端")
			return
		case <-attached:
			attached = nil
			if !state(true) {
				return
			}
		case <-finished:
			release()
			if !state(false) || !notify("控制连接已结束，已恢复只读") {
				return
			}
		case screen = <-frames:
			if !ready {
				ready = true
				manual := workbench.Config{}.ManualCursor(screen)
				if h.channels {
					if !sendBytes(h.readyData(manual)) {
						return
					}
				} else if !send(map[string]any{"type": "ready", "render": "rows-v1", "device": h.device, "backend": terminalBackend, "target": h.target.ID, "title": h.target.Title, "canBrowse": h.files != nil, "canControl": h.allowInput, "manualCursor": manual}) {
					return
				}
			}
			pending = true
		case reply := <-replies:
			fileBusy = false
			if !sendFile(reply) {
				return
			}
		case a := <-events:
			switch a.Type {
			case "visibility":
				if h.channels {
					hidden = a.hidden
				}
			case "vtAck":
				if a.Seq > sent || a.Seq <= acked {
					return
				}
				acked = a.Seq
				screen.ApplicationCursor = a.Application
				screen.BracketedPaste = a.bracketed
			case "painted":
				stream.ack(a.Seq, a.Gzip && h.path.Compress())
			case "resync":
				if ready && stream.painted != 0 && a.Seq == stream.seq {
					pending = false
					if !sendGrid(stream.next(screen, true)) {
						return
					}
				}
			case "list", "preview":
				if !ready || h.files == nil || fileBusy {
					if !sendFile(fileReply{Type: "files", Request: a.Request, Problem: "项目文件不可用"}) {
						return
					}
					continue
				}
				fileBusy = true
				requests <- a
			case "control":
				if !ready || !h.allowInput {
					if !state(false) || !notify("电脑未授权控制此终端") {
						return
					}
					continue
				}
				if keyboard == nil {
					keyboard = workbench.StartInput(ctx, h.client, h.target)
					attached, finished = keyboard.Ready(), keyboard.Done()
					continue
				}
				if attached == nil && !state(true) {
					return
				}
			case "release":
				release()
				if !state(false) {
					return
				}
			default:
				if keyboard == nil || attached != nil {
					release()
					if !state(false) {
						return
					}
					continue
				}
				data, err := a.encode(screen)
				if err == nil {
					err = keyboard.Write(data)
				}
				if err != nil {
					release()
					if !state(false) || !notify("输入未完成，已恢复只读，请核对终端") {
						return
					}
				}
			}
		}
	}
}

func (a action) encode(s workbench.Screen) ([]byte, error) {
	switch a.Type {
	case "text":
		if len(a.Text) > 0 && len(a.Text) <= 16<<10 && strings.IndexFunc(a.Text, func(r rune) bool {
			return unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r)
		}) < 0 {
			return []byte(a.Text), nil
		}
	case "paste":
		return workbench.Paste(a.Text, s.BracketedPaste)
	case "key":
		if len(a.Key) == 6 && strings.HasPrefix(a.Key, "Ctrl+") && a.Key[5] >= 'A' && a.Key[5] <= 'Z' {
			return []byte{a.Key[5] - 'A' + 1}, nil
		}
		if data := workbench.Key(a.Key, a.Application || s.ApplicationCursor); len(data) > 0 {
			return data, nil
		}
	}
	return nil, errors.New("无效的终端按键")
}
