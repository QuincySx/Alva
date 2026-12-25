package herdr

import (
	"bufio"
	"cmp"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"slices"
	"strings"
	"time"
)

// hc connect carries the same generation 1 protocol locally and over SSH.
// Listing uses line mode. Stream observation and input use separate framed connections.
const (
	coreMessageLimit = 1 << 20
	coreData         = 0
	coreCredit       = 1
	coreClose        = 2
	coreResize       = 3
)

var (
	errCoreUnsupported = errors.New("herdr-core 暂不支持此终端协议")
	errCoreReply       = errors.New("herdr-core 返回了无效的响应")
	errCoreChanged     = errors.New("herdr-core 终端已结束或已更换，请刷新列表")
)

type coreConn struct {
	r        *bufio.Reader
	w        io.Writer
	id       uint64
	framed   bool
	resize   bool
	instance string
}

func coreConnect(ctx context.Context, run runner, framed bool, use func(*coreConn) error) error {
	return run(ctx, []string{"connect"}, func(r io.Reader, w io.Writer) error {
		c := &coreConn{r: bufio.NewReaderSize(r, coreMessageLimit), w: w}
		var hello struct {
			Generation int
			Framed     bool
			Core       struct{ ID string }
			Methods    []string
			Features   []string
		}
		if err := c.call("hello", map[string]any{"generation": 1, "framed": framed}, &hello); err != nil {
			return err
		}
		if hello.Generation != 1 || hello.Core.ID == "" || !framed && hello.Framed {
			return errors.New("herdr-core 协议版本或能力不兼容")
		}
		if framed && (!hello.Framed || !slices.Contains(hello.Methods, "terminal.attach")) {
			return errCoreUnsupported
		}
		c.framed = framed
		c.resize = slices.Contains(hello.Features, "resize_notifications")
		var server struct{ PID uint32 }
		if err := c.call("server.status", struct{}{}, &server); err != nil {
			return err
		}
		if server.PID == 0 {
			return errCoreReply
		}
		c.instance = fmt.Sprintf("%s/%d", hello.Core.ID, server.PID)
		return use(c)
	})
}

func (c *coreConn) call(method string, params any, result any) error {
	c.id++
	request, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": c.id, "method": method, "params": params})
	if err != nil {
		return err
	}
	var payload []byte
	if c.framed {
		if err = c.writeFrame(0, coreData, request); err != nil {
			return err
		}
		// The attach reply precedes stream data. No further RPCs on this connection.
		var kind byte
		kind, payload, err = c.readPacket(0)
		if err == nil && kind != coreData {
			return errCoreReply
		}
	} else {
		if _, err = c.w.Write(append(request, '\n')); err != nil {
			return err
		}
		payload, err = c.r.ReadSlice('\n')
		if errors.Is(err, bufio.ErrBufferFull) {
			return errors.New("herdr-core 返回的数据超过 1 MiB")
		}
	}
	if err != nil {
		return err
	}
	reply := struct {
		JSONRPC string
		ID      uint64
		Result  json.RawMessage
		Error   *struct {
			Code int
			Data struct{ Kind string }
		}
	}{}
	if json.Unmarshal(payload, &reply) != nil || reply.JSONRPC != "2.0" || reply.ID != c.id {
		return errCoreReply
	}
	if reply.Error != nil {
		if reply.Error.Code == -32601 || reply.Error.Code == -32602 && (method == "hello" || method == "terminal.attach") {
			return errCoreUnsupported
		}
		switch reply.Error.Data.Kind {
		case "unavailable", "finished", "not_found":
			return errCoreChanged
		default:
			return fmt.Errorf("herdr-core 调用 %s 失败", method)
		}
	}
	if len(reply.Result) == 0 || reply.Result[0] != '{' || json.Unmarshal(reply.Result, result) != nil {
		return errCoreReply
	}
	return nil
}

type coreTerminal struct {
	Address, State, Title, Name string
	CreatedMS                   int64 `json:"created_ms"`
	PID                         uint32
	Cols, Rows                  uint16
	Argv                        []string
	Status                      struct{ State, Title, App string }
	Foreground                  struct{ Name string }
}

func (c *coreConn) terminal(t coreTerminal) (Terminal, bool) {
	// A core also lists terminals on other machines under machine/address.
	// Only this host was selected. A kept terminal without a PID is restarting.
	if t.State != "live" || t.PID == 0 || t.CreatedMS <= 0 || t.Address == "" || strings.Contains(t.Address, "/") {
		return Terminal{}, false
	}
	var program string
	if len(t.Argv) > 0 && t.Argv[0] != "" {
		program = path.Base(strings.ReplaceAll(t.Argv[0], "\\", "/"))
	}
	return Terminal{
		ID:       t.Address,
		CoreName: t.Name,
		Title:    cmp.Or(t.Name, t.Status.Title, t.Title, t.Status.App, t.Foreground.Name, program, t.Address),
		Status:   cmp.Or(t.Status.State, t.State),
		Identity: fmt.Sprintf("%s/%s/%d/%d", c.instance, t.Address, t.CreatedMS, t.PID),
	}, true
}

func coreList(ctx context.Context, run runner) ([]Terminal, error) {
	var out []Terminal
	err := coreConnect(ctx, run, false, func(c *coreConn) error {
		var list struct{ Terminals []coreTerminal }
		if err := c.call("terminal.list", struct{}{}, &list); err != nil {
			return err
		}
		if list.Terminals == nil {
			return errCoreReply
		}
		for _, t := range list.Terminals {
			if term, ok := c.terminal(t); ok {
				out = append(out, term)
			}
		}
		return nil
	})
	return out, err
}

func (c *coreConn) matches(t Terminal, record coreTerminal) bool {
	term, ok := c.terminal(record)
	return ok && term.ID == t.ID && term.Identity == t.Identity
}

func (c *coreConn) check(t Terminal) (coreTerminal, error) {
	var record coreTerminal
	if t.ID == "" || strings.Contains(t.ID, "/") || !strings.HasPrefix(t.Identity, c.instance+"/"+t.ID+"/") {
		return record, errCoreChanged
	}
	if err := c.call("terminal.get", map[string]string{"terminal": t.ID}, &record); err != nil {
		return record, err
	}
	if !c.matches(t, record) {
		return record, errCoreChanged
	}
	return record, nil
}

func coreWatchText(ctx context.Context, run runner, t Terminal, emit func(Screen)) error {
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timeout := errors.New("herdr-core 画面响应超时，请重新连接")
	watchdog := time.AfterFunc(15*time.Second, func() { cancel(timeout) })
	defer watchdog.Stop()
	err := coreConnect(ctx, run, false, func(c *coreConn) error {
		if _, err := c.check(t); err != nil {
			return err
		}
		tick := time.NewTicker(300 * time.Millisecond)
		defer tick.Stop()
		var prev *string
		for {
			// Zero history avoids scrolling a full-screen program to reconstruct history.
			var read struct{ Text *string }
			if err := c.call("terminal.read", map[string]any{"terminal": t.ID, "lines": 0}, &read); err != nil {
				return err
			}
			if read.Text == nil || strings.Count(*read.Text, "\n") > 4096 {
				return errCoreReply
			}
			// A kept address can restart in place. Discard a frame from a replacement.
			if _, err := c.check(t); err != nil {
				return err
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			watchdog.Reset(12 * time.Second)
			if prev == nil || *prev != *read.Text {
				prev = read.Text
				emit(Screen{Lines: strings.Split(strings.TrimSuffix(*read.Text, "\n"), "\n")})
			}
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-tick.C:
			}
		}
	})
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

func (c *coreConn) writeFrame(channel uint32, kind byte, data []byte) error {
	if len(data) > coreMessageLimit {
		return errors.New("herdr-core 单次输入不能超过 1 MiB")
	}
	buf := make([]byte, 9+len(data))
	binary.LittleEndian.PutUint32(buf, channel)
	buf[4] = kind
	binary.LittleEndian.PutUint32(buf[5:], uint32(len(data)))
	copy(buf[9:], data)
	n, err := c.w.Write(buf)
	if err == nil && n != len(buf) {
		return io.ErrShortWrite
	}
	return err
}

func (c *coreConn) readPacket(channel uint32) (byte, []byte, error) {
	var h [9]byte
	if _, err := io.ReadFull(c.r, h[:]); err != nil {
		return 0, nil, err
	}
	n := binary.LittleEndian.Uint32(h[5:])
	if binary.LittleEndian.Uint32(h[:]) != channel || n > coreMessageLimit {
		return 0, nil, errCoreReply
	}
	data := make([]byte, n)
	_, err := io.ReadFull(c.r, data)
	return h[4], data, err
}

func (c *coreConn) attach(t Terminal, observe bool) (uint32, error) {
	if observe && !c.resize {
		return 0, errCoreUnsupported
	}
	record, err := c.check(t)
	if err != nil {
		return 0, err
	}
	if record.Cols == 0 || record.Rows == 0 {
		return 0, errCoreReply
	}
	args := map[string]any{"terminal": t.ID, "cols": record.Cols, "rows": record.Rows, "history": 0, "observe": observe}
	if observe {
		args["resize_notifications"] = true
	}
	var attached struct {
		Channel  uint32
		Terminal coreTerminal
		Resize   bool `json:"resize_notifications"`
	}
	if err := c.call("terminal.attach", args, &attached); err != nil {
		return 0, err
	}
	if attached.Channel == 0 || !c.matches(t, attached.Terminal) {
		return 0, errCoreChanged
	}
	if observe && !attached.Resize {
		if err := c.writeFrame(attached.Channel, coreClose, nil); err != nil {
			return 0, err
		}
		return 0, errCoreUnsupported
	}
	return attached.Channel, nil
}
