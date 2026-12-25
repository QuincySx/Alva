package herdr

import (
	"bufio"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
	"sync"
	"time"
)

const classicLimit = 4 << 20

var errFrame = errors.New("herdr 终端画面无效或更新不连续，请重新打开")

type paneSize struct{ Width, Height int }

func (s paneSize) valid() bool {
	return s.Width > 0 && s.Width <= 1024 && s.Height > 0 && s.Height <= 512 && s.Width*s.Height <= 196608
}

type classicSnapshot struct {
	Workspaces []struct {
		ID    string `json:"workspace_id"`
		Label string
	}
	Layouts []struct {
		Panes []struct {
			ID   string `json:"pane_id"`
			Rect paneSize
		}
	}
	Panes []struct {
		Workspace    string `json:"workspace_id"`
		ID           string `json:"pane_id"`
		Target       string `json:"terminal_id"`
		Status       string `json:"agent_status"`
		Cwd          string
		Label        string
		Title        string
		Agent        string
		DisplayAgent string `json:"display_agent"`
		Scroll       struct {
			Rows int `json:"viewport_rows"`
		}
	}
}

func snapshot(ctx context.Context, run runner) (classicSnapshot, error) {
	var response struct {
		Result struct{ Snapshot classicSnapshot }
	}
	err := run(ctx, []string{"api", "snapshot"}, func(r io.Reader, _ io.Writer) error {
		data, err := io.ReadAll(io.LimitReader(r, classicLimit+1))
		if err != nil {
			return err
		}
		if len(data) == 0 {
			return io.EOF
		}
		if len(data) > classicLimit || json.Unmarshal(data, &response) != nil || response.Result.Snapshot.Panes == nil {
			return errors.New("无法读取 herdr 工作台快照")
		}
		return nil
	})
	return response.Result.Snapshot, err
}

func classicList(ctx context.Context, run runner) ([]Terminal, error) {
	snap, err := snapshot(ctx, run)
	if err != nil {
		return nil, err
	}
	names := make(map[string]string, len(snap.Workspaces))
	for _, w := range snap.Workspaces {
		names[w.ID] = w.Label
	}
	out := make([]Terminal, 0, len(snap.Panes))
	for _, p := range snap.Panes {
		// Pane numbers are reusable. Never fall back to a pane number when the
		// server did not supply a stable direct-terminal address.
		if !classicTarget(p.Target) {
			return nil, errors.New("herdr 未提供稳定终端标识，请检查版本")
		}
		title := cmp.Or(p.Label, p.Title, p.DisplayAgent, p.Agent)
		if title == "" && p.Cwd != "" {
			title = path.Base(p.Cwd)
		}
		if group := names[p.Workspace]; group != "" && group != title {
			if title != "" {
				title = " · " + title
			}
			title = group + title
		}
		if title == "" {
			title = p.ID
		}
		out = append(out, Terminal{ID: p.ID, Identity: p.Target, Status: p.Status, Title: title})
	}
	return out, nil
}

func classicTarget(id string) bool {
	return len(id) > 5 && len(id) < 256 && strings.HasPrefix(id, "term_") && commandWord.MatchString(id)
}

type frame struct {
	Type, Encoding, Reason string
	Width, Height          int
	Seq                    uint64
	Full                   bool
	Bytes                  []byte
}

func (f frame) valid() bool {
	return f.Type == "terminal.frame" && f.Encoding == "ansi" && (paneSize{f.Width, f.Height}).valid() && len(f.Bytes) > 0
}

// v0.9.5 exposes outer layout rectangles and viewport rows, but no
// viewport columns. Use the standard pane borders and primary-screen
// scrollbar gutter. Custom themes/alternate screens can differ by a column.
func (s paneSize) viewport(rows int) (paneSize, bool) {
	if rows <= 0 || rows > s.Height {
		return s, false
	}
	switch s.Height - rows {
	case 2:
		s.Width -= 2
	case 0:
	default:
		return s, false
	}
	s.Height = rows
	if s.Width > 4 {
		s.Width--
	}
	return s, s.valid()
}

// Control changes the PTY to the requested size (120×40 when omitted).
// Re-read the live layout before each attach and never write via a stale pane.
func (s classicSnapshot) streamArgs(t Terminal, mode string) ([]string, error) {
	for _, p := range s.Panes {
		if p.ID != t.ID || p.Target != t.Identity {
			continue
		}
		args := []string{"terminal", "session", mode, t.Identity}
		for _, l := range s.Layouts {
			for _, pane := range l.Panes {
				if pane.ID != t.ID || !pane.Rect.valid() {
					continue
				}
				size, ok := pane.Rect.viewport(p.Scroll.Rows)
				if !ok && mode == "observe" {
					size = pane.Rect
				} else if !ok {
					return nil, errors.New("终端尺寸已变化，请刷新工作台后再输入")
				}
				return append(args, "--cols", strconv.Itoa(size.Width), "--rows", strconv.Itoa(size.Height)), nil
			}
		}
		if mode == "observe" {
			return args, nil
		}
		return nil, errors.New("缺少终端尺寸，当前仅支持查看")
	}
	return nil, errors.New("终端已关闭或已替换，请刷新工作台")
}

func classicStream(ctx context.Context, run runner, t Terminal, mode string, consume func(context.Context, frame, io.Writer) (bool, error)) error {
	if !classicTarget(t.Identity) {
		return errors.New("终端标识无效，请刷新列表")
	}
	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	timer := time.AfterFunc(15*time.Second, func() { cancel(errors.New("等待 herdr 首屏超时")) })
	defer timer.Stop()
	snap, err := snapshot(ctx, run)
	if err != nil {
		return err
	}
	args, err := snap.streamArgs(t, mode)
	if err != nil {
		return err
	}
	err = run(ctx, args, func(r io.Reader, w io.Writer) error {
		// Stop accepting keys as soon as the peer closes, before the
		// process owner starts joining the pipes.
		stream, stop := context.WithCancel(ctx)
		defer stop()
		scan := bufio.NewScanner(r)
		scan.Buffer(nil, classicLimit)
		first := true
		for scan.Scan() {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			var f frame
			if json.Unmarshal(scan.Bytes(), &f) != nil {
				return errFrame
			}
			if first {
				timer.Stop()
				if f.Type == "terminal.closed" {
					if mode == "control" {
						return errors.New("无法取得输入权，请检查终端是否仍在运行或已被占用")
					}
					return errors.New("终端已关闭或不可观察，请刷新列表")
				}
				if !f.Full || !f.valid() {
					return errFrame
				}
				first = false
			}
			done, err := consume(stream, f, w)
			if done || err != nil {
				return err
			}
		}
		if err := scan.Err(); err != nil {
			return err
		}
		return io.EOF
	})
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return err
}

func classicWatch(ctx context.Context, run runner, t Terminal, emit func(Screen)) error {
	var grid repaint
	var vt vtScreen
	defer func() {
		if vt != nil {
			vt.Close()
		}
	}()
	var width, height int
	var seq uint64
	return classicStream(ctx, run, t, "observe", func(_ context.Context, f frame, _ io.Writer) (bool, error) {
		if f.Type == "terminal.closed" {
			return true, errors.New("终端连接已结束")
		}
		if vtEnabled() {
			if !f.valid() || (!f.Full && (vt == nil || f.Width != width || f.Height != height || f.Seq != seq+1)) {
				return false, errFrame
			}
			if f.Full {
				if vt != nil {
					vt.Close()
					vt = nil
				}
				next, err := newVT(f.Width, f.Height)
				if err != nil {
					return false, err
				}
				vt, width, height = next, f.Width, f.Height
			}
			seq = f.Seq
			if err := vt.Feed(f.Bytes); err != nil {
				return false, err
			}
			s, err := vt.Screen()
			if err == nil {
				emit(s)
			}
			return false, err
		}
		s, err := grid.apply(f)
		if err == nil {
			emit(s)
		}
		return false, err
	})
}

// Keep draining display frames even when idle. A full frame on the control
// connection grants permission to write to this terminal, without takeover.
// On a broken pipe, terminate both halves without opening another session.
func classicControl(ctx context.Context, run runner, t Terminal, input <-chan []byte, onReady func()) error {
	ctx, cancel := context.WithCancelCause(ctx)
	var writer sync.WaitGroup
	defer writer.Wait()
	defer cancel(nil)
	releasing := make(chan struct{})
	started := false
	return classicStream(ctx, run, t, "control", func(stream context.Context, f frame, w io.Writer) (bool, error) {
		if f.Type == "terminal.closed" {
			select {
			case <-releasing:
				if f.Reason == "detached" {
					return true, nil
				}
			default:
			}
			return true, errors.New("终端控制已断开，请核对画面")
		}
		if !f.valid() {
			return false, errFrame
		}
		if !started {
			if err := stream.Err(); err != nil {
				return false, err
			}
			if onReady != nil {
				onReady()
			}
			started = true
			writer.Go(func() {
				if err := writeClassic(stream, cancel, w, input, releasing, 12*time.Second); err != nil && stream.Err() == nil {
					cancel(err)
				}
			})
		}
		return false, nil
	})
}

func writeClassic(ctx context.Context, cancel context.CancelCauseFunc, w io.Writer, input <-chan []byte, releasing chan<- struct{}, timeout time.Duration) error {
	enc := json.NewEncoder(w)
	// A quiet shell may remain attached indefinitely. A blocked write may
	// not. Cancel the transport so the process owner closes its stdin pipe.
	write := func(event any) error {
		timer := time.AfterFunc(timeout, func() { cancel(errors.New("终端写入超时，请核对画面")) })
		defer timer.Stop()
		return enc.Encode(event)
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case data, ok := <-input:
			if err := ctx.Err(); err != nil {
				return err
			}
			if !ok {
				close(releasing)
				if err := write(map[string]string{"type": "terminal.release"}); err != nil {
					return err
				}
				select {
				case <-ctx.Done():
					return nil
				case <-time.After(5 * time.Second):
					return errors.New("释放终端控制超时")
				}
			}
			if len(data) == 0 {
				continue
			}
			if err := write(map[string]any{"type": "terminal.input", "bytes": data}); err != nil {
				return err
			}
		}
	}
}
