//go:build darwin || linux || freebsd || netbsd || openbsd || dragonfly

package hubtui

import (
	"context"
	"errors"
	"io"
	"os"
	"os/signal"
	"syscall"

	"golang.org/x/sys/unix"
	"golang.org/x/term"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// Run launches the standalone interactive herdr workbench TUI.
func Run(ctx context.Context, input io.Reader, output io.Writer) (result error) {
	in, inputOK := input.(*os.File)
	out, outputOK := output.(*os.File)
	if !inputOK || !outputOK || !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		return errors.New("herdr 工作台需要交互式终端 (TTY)")
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	ctx, cancel := signal.NotifyContext(ctx, syscall.SIGHUP, syscall.SIGTSTP)
	defer cancel()
	fd := int(in.Fd())
	before, err := term.MakeRaw(fd)
	if err != nil {
		return err
	}
	defer func() {
		_, err := io.WriteString(out, "\x1b[0m\x1b[?1004l\x1b[?2004l\x1b[?25h\x1b[?1049l")
		result = errors.Join(result, err, term.Restore(fd, before))
	}()
	if _, err := io.WriteString(out, "\x1b[?1049h\x1b[?25l\x1b[?2004h\x1b[?1004h"); err != nil {
		return err
	}

	u := workbenchTUI{connect: workbench.New, config: workbench.Config{Backend: "herdr"}}
	defer u.stop()
	var keys tuiDecoder
	var buf [4096]byte
	var w, h int
	var lastPaint string
	fds := []unix.PollFd{{Fd: int32(fd), Events: unix.POLLIN}}
	dirty := true
	// Read on the REPL's own goroutine. Polling keeps a cancelled TUI from
	// leaving a pending Read behind that could steal the next line.
	for ctx.Err() == nil {
		width, height, err := term.GetSize(int(out.Fd()))
		if err != nil {
			return err
		}
		if u.update() || dirty || width != w || height != h {
			w, h, dirty = width, height, false
			if u.page == tuiWrite && !u.fits(w, h) {
				u.revoke()
			}
			paint := u.draw(w, h)
			if paint != lastPaint {
				if _, err := io.WriteString(out, paint); err != nil {
					return err
				}
				lastPaint = paint
			}
		}
		ready, err := unix.Poll(fds, 40)
		if errors.Is(err, unix.EINTR) {
			continue
		}
		if err != nil {
			return err
		}
		n := 0
		if ready != 0 {
			if fds[0].Revents&unix.POLLIN == 0 {
				return io.EOF
			}
			n, err = unix.Read(fd, buf[:])
			if errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN) {
				continue
			}
			if err != nil {
				return err
			}
			if n == 0 {
				return io.EOF
			}
		}
		running, repaint := u.input(ctx, keys.feed(buf[:n]), w, h)
		if !running {
			return nil
		}
		dirty = dirty || repaint
	}
	return ctx.Err()
}
