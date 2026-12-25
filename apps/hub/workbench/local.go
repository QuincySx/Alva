package workbench

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/QuincySx/Alva/apps/hub/internal/clipath"
	"github.com/QuincySx/Alva/platform/system/ghosttyvt"
	"github.com/QuincySx/Alva/platform/system/localpty"
)

const LocalSupported = localpty.Supported && ghosttyvt.Enabled

// Local owns one desktop-only program. Reuse the same view and keyboard grant
// checks as a remote client, but never publish this session to the relay.
type Local struct {
	core *Core
	*client
	session *localSession
}

// Program runs once for the lifetime of a local view. It must draw an initial
// screen before waiting for input, honor cancellation and join its workers
// before returning. Output is a synchronous stream of terminal bytes.
type Program func(ctx context.Context, initial localpty.Size, resize <-chan localpty.Size, input <-chan []byte, output func([]byte) error) error

type localSession struct {
	run    Program
	target Terminal
	input  chan []byte
	resize chan localpty.Size
	hidden atomic.Bool
	redraw chan struct{}

	mu      sync.Mutex
	size    localpty.Size
	started bool
}

// NewLocalProgram binds a local program to a private terminal. The caller
// passes the same working directory into the program without a process chdir.
func NewLocalProgram(dir, title string, run Program) (*Local, error) {
	if !LocalSupported {
		return nil, errors.New("当前版本不支持本机终端")
	}
	if run == nil || strings.TrimSpace(title) == "" || strings.ContainsAny(title, "\x00\r\n") {
		return nil, errors.New("本机终端需要有效的程序和名称")
	}
	if !filepath.IsAbs(dir) {
		return nil, errors.New("本机终端需要绝对目录路径")
	}
	info, err := os.Stat(dir)
	if err != nil {
		return nil, err
	}
	if !info.IsDir() {
		return nil, errors.New("本机终端需要有效的工作目录")
	}
	s := &localSession{
		run:    run,
		target: Terminal{ID: "local", Title: title, Status: "live", Identity: rand.Text()},
		redraw: make(chan struct{}, 1), input: make(chan []byte), resize: make(chan localpty.Size, 1),
		size: localpty.Size{Cols: 100, Rows: 32},
	}
	return &Local{client: &client{remote: s}, session: s}, nil
}

func (l *Local) Terminal() Terminal { return l.session.target }

// SetVisible pauses grid snapshots only. Always feed the VT stream so
// cursor modes, escape sequences and screen contents stay synchronized.
func (l *Local) SetVisible(visible bool) {
	s := l.session
	if s.hidden.Swap(!visible) && visible {
		select {
		case s.redraw <- struct{}{}:
		default:
		}
	}
}

// Resize coalesces layout changes, including those before Watch starts.
func (l *Local) Resize(cols, rows int) {
	if cols < 1 || rows < 1 {
		return
	}
	size := localpty.Size{Cols: min(cols, 512), Rows: min(rows, 384)}
	s := l.session
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.size == size {
		return
	}
	s.size = size
	if s.started {
		select {
		case <-s.resize:
		default:
		}
		s.resize <- size
	}
}

func (s *localSession) List(ctx context.Context) ([]Terminal, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return []Terminal{s.target}, nil
}

func localShell(dir, path string) *exec.Cmd {
	return interactiveShell(dir, path, append(os.Environ(), "TERM=xterm-256color", "COLORTERM=truecolor", "PATH="+strings.Join(localDirectories(), string(os.PathListSeparator))))
}

func interactiveShell(dir, path string, env []string) *exec.Cmd {
	args := []string{"-i"}
	switch path {
	case "/bin/zsh":
		args = []string{"-f", "-i"}
	case "/bin/bash":
		args = []string{"--noprofile", "--norc", "-i"}
	}
	cmd := exec.Command(path, args...)
	cmd.Dir = dir
	cmd.Env = append(env, "SHELL="+path, "HISTFILE=/dev/null", "ENV=", "BASH_ENV=", "INPUTRC=/dev/null", "PROMPT_COMMAND=")
	return cmd
}

func localDirectories() []string {
	// Finder starts applications with a short PATH. Keep explicitly supplied
	// directories first and add the same install locations as CLI discovery.
	dirs := filepath.SplitList(os.Getenv("PATH"))
	if home, err := os.UserHomeDir(); err == nil && filepath.IsAbs(home) {
		dirs = append(dirs, clipath.KnownDirectories(home)...)
	}
	return clipath.Unique(dirs)
}

func (s *localSession) Control(ctx context.Context, t Terminal, input <-chan []byte, ready func()) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if t != s.target {
		return errors.New("本机终端控制已失效")
	}
	if ready != nil {
		ready()
	}
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case data, ok := <-input:
			if !ok || ctx.Err() != nil {
				return ctx.Err()
			}
			if len(data) > maxStroke {
				return errors.New("终端输入过长")
			}
			if len(data) != 0 {
				select {
				case <-ctx.Done():
					return ctx.Err()
				case s.input <- data:
				}
			}
		}
	}
}

func (s *localSession) Watch(ctx context.Context, t Terminal, emit func(Screen)) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	s.mu.Lock()
	if t != s.target || s.started {
		s.mu.Unlock()
		return errors.New("本机终端已启动或标识无效")
	}
	s.started = true
	initial := s.size
	s.mu.Unlock()

	vt, err := ghosttyvt.New(initial.Cols, initial.Rows)
	if err != nil {
		return err
	}
	defer vt.Close()

	ctx, cancel := context.WithCancel(ctx)
	output := make(chan []byte)
	resize := make(chan localpty.Size)
	done := make(chan error, 1)
	go func() {
		done <- s.run(ctx, initial, resize, s.input, func(data []byte) error {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case output <- bytes.Clone(data):
				return nil
			}
		})
	}()
	defer func() {
		cancel()
		if done != nil {
			<-done
		}
	}()

	// Only this goroutine touches libghostty. Decode every byte, but copy
	// the visible grid at most once per frame, independently of keystrokes.
	draw := func() error {
		frame, err := vt.Screen()
		if err == nil {
			emit(frame)
		}
		return err
	}
	var frame <-chan time.Time
	var visible bool
	var pending chan<- localpty.Size
	var size localpty.Size
	for {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			done = nil
			if visible && (frame != nil || s.hidden.Load()) && ctx.Err() == nil {
				err = errors.Join(err, draw())
			}
			return err
		case data := <-output:
			if err := vt.Feed(data); err != nil {
				return err
			}
			visible = true
		case size = <-s.resize:
			if err := vt.Resize(size.Cols, size.Rows); err != nil {
				return err
			}
			pending = resize
			continue
		case pending <- size:
			pending = nil
		case <-s.redraw:
			if !visible {
				continue
			}
		case <-frame:
			if s.hidden.Load() {
				frame = nil
				continue
			}
			if err := draw(); err != nil {
				return err
			}
			frame = nil
			continue
		}
		if visible && frame == nil && !s.hidden.Load() {
			frame = time.After(time.Second / 60)
		}
	}
}
