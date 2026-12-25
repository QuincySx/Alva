package workbench

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/platform/system/localpty"
)

func TestLocalRequiresExplicitDirectory(t *testing.T) {
	dir := t.TempDir()
	bad := filepath.Join(dir, "file")
	if err := os.WriteFile(bad, nil, 0600); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{"", ".", bad, filepath.Join(dir, "missing")} {
		if _, err := testShell(path); err == nil {
			t.Fatalf("accepted %q", path)
		}
	}
	if !LocalSupported {
		if _, err := testShell(dir); err == nil {
			t.Fatal("offered a shell without PTY or VT support")
		}
	}
}

func TestLocalProgramScreenKeysResizeAndShutdown(t *testing.T) {
	if !LocalSupported {
		t.Skip("local terminal unavailable")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Second)
	defer cancel()
	dir := t.TempDir()
	stopping := make(chan struct{})
	finish := make(chan struct{}, 1)
	defer close(finish)
	run := func(ctx context.Context, initial localpty.Size, resize <-chan localpty.Size, input <-chan []byte, output func([]byte) error) error {
		if initial != (localpty.Size{Cols: 96, Rows: 26}) {
			return errors.New("incorrect initial size")
		}
		if err := output([]byte("\x1b[?2004hAlva")); err != nil {
			return err
		}
		for {
			select {
			case <-ctx.Done():
				close(stopping)
				<-finish
				return ctx.Err()
			case b := <-input:
				if err := output(b); err != nil {
					return err
				}
			case s := <-resize:
				if s != (localpty.Size{Cols: 90, Rows: 20}) {
					return errors.New("incorrect resized grid")
				}
				if err := output([]byte("\r\nresized")); err != nil {
					return err
				}
			}
		}
	}
	if _, err := NewLocalProgram(dir, "", run); err == nil {
		t.Fatal("accepted an unnamed program")
	}
	if _, err := NewLocalProgram(dir, "Alva", nil); err == nil {
		t.Fatal("accepted a nil program")
	}
	local, err := NewLocalProgram(dir, "Alva", run)
	if err != nil {
		t.Fatal(err)
	}
	local.Resize(96, 26)
	done := make(chan error, 1)
	frames := make(chan Screen, 8)
	go func() {
		done <- local.Watch(ctx, local.Terminal(), func(s Screen) { frames <- s })
	}()
	wait := func(want string, rows int) {
		t.Helper()
		for {
			select {
			case s := <-frames:
				if len(s.Lines) == rows && s.BracketedPaste && slices.Contains(s.Lines, want) {
					return
				}
			case err := <-done:
				t.Fatalf("unexpected early exit: %v", err)
			case <-ctx.Done():
				t.Fatalf("timed out waiting for %q", want)
			}
		}
	}
	wait("Alva", 26)
	k := StartInput(ctx, local, local.Terminal())
	if err := k.Write([]byte(" 你好")); err != nil {
		t.Fatal(err)
	}
	wait("Alva 你好", 26)
	local.Resize(90, 20)
	wait("resized", 20)
	cancel()
	select {
	case <-stopping:
	case <-time.After(2 * time.Second):
		t.Fatal("program never received cancellation")
	}
	select {
	case <-done:
		t.Fatal("watch returned before program cleanup")
	default:
	}
	finish <- struct{}{}
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err := k.Wait(); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestLocalInteractiveShell(t *testing.T) {
	if !LocalSupported {
		t.Skip("PTY or VT disabled")
	}
	dir := t.TempDir()
	t.Setenv("HOME", dir)
	t.Setenv("TMPDIR", dir)
	t.Setenv("ZDOTDIR", dir)
	t.Setenv("PATH", "/usr/bin:/bin")
	t.Setenv("SHELL", "/nonexistent")
	t.Setenv("PS1", "alva> ")
	bin := filepath.Join(dir, ".local", "share", "mise", "installs", "example", "latest", "node_modules", ".bin")
	if err := os.MkdirAll(bin, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(bin, "alva-find-cli"), []byte("#!/bin/sh\necho cli-from-mise\n"), 0700); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{".zshrc", ".bashrc", ".profile"} {
		if err := os.WriteFile(filepath.Join(dir, file), []byte("exit 25\n"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	local, err := testShell(dir)
	if err != nil {
		t.Fatal(err)
	}
	term := local.Terminal()
	list, err := local.List(ctx)
	if err != nil || !slices.Equal(list, []Terminal{term}) || term.Identity == "" || term.Title == "" || local.session.started {
		t.Fatalf("list before attach: %+v, %v", list, err)
	}
	other, err := testShell(dir)
	if err != nil {
		t.Fatal(err)
	}
	if err := local.Watch(ctx, other.Terminal(), func(Screen) {}); err == nil {
		t.Fatal("accepted a different terminal")
	}

	local.Resize(110, 30)
	local.Resize(105, 29)
	frames := make(chan Screen, 16)
	done := make(chan error, 1)
	go func() {
		done <- local.Watch(ctx, term, func(s Screen) {
			select {
			case frames <- s:
			case <-ctx.Done():
			}
		})
	}()
	wait := func(match func(Screen) bool) Screen {
		t.Helper()
		var s Screen
		for {
			select {
			case s = <-frames:
				if match(s) {
					return s
				}
			case err := <-done:
				t.Fatalf("shell exited: %v, last screen %q", err, s.Lines)
			case <-ctx.Done():
				t.Fatalf("timeout, last screen %q", s.Lines)
			}
		}
	}
	first := wait(func(s Screen) bool { return strings.TrimSpace(strings.Join(s.Lines, "")) != "" })
	if first.Renderer != "libghostty-vt" || len(first.Lines) != 29 {
		t.Fatalf("initial frame: %+v", first)
	}
	if err := local.Control(ctx, other.Terminal(), nil, nil); err == nil {
		t.Fatal("accepted keys for a different terminal")
	}

	attach := func() *Keyboard {
		t.Helper()
		k := StartInput(ctx, local, term)
		select {
		case <-k.Ready():
		case <-k.Done():
			t.Fatal(k.Wait())
		case <-ctx.Done():
			t.Fatal(ctx.Err())
		}
		return k
	}
	keys := attach()
	if err := local.Control(ctx, term, nil, nil); err == nil {
		t.Fatal("two simultaneous keyboard owners")
	}
	if err := keys.Write([]byte("test -t 0 && test . -ef \"$HOME\" && printf '\\033[31m%s%s\\033[0m\\n' local_ tty\r")); err != nil {
		t.Fatal(err)
	}
	red := wait(func(s Screen) bool { return slices.Contains(s.Lines, "local_tty") })
	row := slices.Index(red.Lines, "local_tty")
	if len(red.Runs[row]) != 1 || red.Runs[row][0].FG < 0 {
		t.Fatalf("missing colored output: %+v", red.Runs[row])
	}
	if err := keys.Write([]byte("alva-find-cli\r")); err != nil {
		t.Fatal(err)
	}
	wait(func(s Screen) bool { return slices.Contains(s.Lines, "cli-from-mise") })

	keys.Cancel()
	if !errors.Is(keys.Wait(), context.Canceled) || keys.Write([]byte("exit\r")) == nil {
		t.Fatal("revoked keyboard remained live")
	}
	local.Resize(96, 26)
	local.Resize(88, 25)
	wait(func(s Screen) bool { return len(s.Lines) == 25 })
	keys = attach()
	if err := keys.Write([]byte("stty size\r")); err != nil {
		t.Fatal(err)
	}
	wait(func(s Screen) bool { return slices.Contains(s.Lines, "25 88") })
	if err := keys.Write([]byte("exit 0\r")); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	if !errors.Is(keys.Wait(), context.Canceled) {
		t.Fatal("keyboard survived shell exit")
	}
	if local.Watch(ctx, term, func(Screen) {}) == nil {
		t.Fatal("replayed a completed terminal")
	}
}

func TestHiddenTerminalRetainsOutputWithoutPublishingFrames(t *testing.T) {
	if !LocalSupported {
		t.Skip("requires PTY and VT")
	}
	ctx, cancel := context.WithTimeout(t.Context(), 12*time.Second)
	defer cancel()
	fed := make(chan struct{})
	local, err := NewLocalProgram(t.TempDir(), "hidden", func(ctx context.Context, _ localpty.Size, _ <-chan localpty.Size, _ <-chan []byte, output func([]byte) error) error {
		if err := output([]byte("before\r\nafter")); err != nil {
			return err
		}
		close(fed)
		<-ctx.Done()
		return ctx.Err()
	})
	if err != nil {
		t.Fatal(err)
	}
	local.SetVisible(false)
	frames := make(chan Screen, 2)
	done := make(chan error, 1)
	go func() { done <- local.Watch(ctx, local.Terminal(), func(s Screen) { frames <- s }) }()
	defer func() { cancel(); <-done }()
	select {
	case <-fed:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	select {
	case <-frames:
		t.Fatal("published a hidden frame")
	case <-time.After(80 * time.Millisecond):
	}
	local.SetVisible(true)
	select {
	case s := <-frames:
		if !strings.Contains(strings.Join(s.Lines, "\n"), "after") {
			t.Fatal("missed hidden output")
		}
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
}

// NewLocal validates the working directory. Only Watch can launch a program.
func testShell(dir string) (*Local, error) {
	path := "/bin/zsh"
	if runtime.GOOS != "darwin" {
		path = "/bin/bash"
		if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
			path = "/bin/sh"
		}
	}
	return NewLocalProgram(dir, filepath.Base(path), localProcess(func() *exec.Cmd {
		return localShell(dir, path)
	}))
}

func localProcess(command func() *exec.Cmd) Program {
	return func(ctx context.Context, initial localpty.Size, resize <-chan localpty.Size, input <-chan []byte, output func([]byte) error) error {
		return localpty.Run(ctx, command(), initial, resize, input, nil, output)
	}
}
