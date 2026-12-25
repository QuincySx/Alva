//go:build darwin || linux

package localpty

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

const Supported = true

// Run starts cmd in a new terminal session. The caller supplies an unstarted
// exec.Command with explicit Dir and Env. Run owns its stdio and lifecycle.
// onReady runs before output. Output callbacks are serialized, independent of
// input, and must copy the bytes if retaining them beyond the call.
func Run(ctx context.Context, cmd *exec.Cmd, initial Size, resize <-chan Size, input <-chan []byte, onReady func(), output func([]byte) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if cmd == nil || output == nil || cmd.Dir == "" || cmd.Env == nil {
		return errors.New("localpty: command, directory, environment and output required")
	}
	fd, err := unix.Open("/dev/ptmx", unix.O_RDWR|unix.O_NOCTTY|unix.O_CLOEXEC|unix.O_NONBLOCK, 0)
	if err != nil {
		return os.NewSyscallError("open /dev/ptmx", err)
	}
	if err := start(cmd, fd, initial); err != nil {
		unix.Close(fd)
		return err
	}

	ctx, cancel := context.WithCancelCause(ctx)
	defer cancel(nil)
	exited := make(chan struct{})
	var waitErr error
	go func() {
		waitErr = cmd.Wait()
		close(exited)
	}()
	if onReady != nil {
		onReady()
	}
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		if err := readOutput(ctx, fd, exited, output); err != nil {
			cancel(err)
		}
	}()
	if err := sendInput(ctx, fd, exited, input, resize); err != nil {
		cancel(err)
	}
	if ctx.Err() != nil {
		stop(cmd.Process, fd)
	}
	<-drained
	// macOS can defer the last slave close until the pending output has
	// been consumed or the master closes. Cancellation stops consumption.
	unix.Close(fd)
	<-exited
	if cause := context.Cause(ctx); cause != nil {
		return cause
	}
	return waitErr
}

func start(cmd *exec.Cmd, fd int, initial Size) error {
	name, err := slaveName(fd)
	if err != nil {
		return os.NewSyscallError("grant PTY", err)
	}
	slave, err := os.OpenFile(name, os.O_RDWR|unix.O_NOCTTY|unix.O_NOFOLLOW, 0)
	if err != nil {
		return err
	}
	defer slave.Close()
	if err = setSize(fd, initial); err != nil {
		return err
	}
	cmd.Stdin, cmd.Stdout, cmd.Stderr = slave, slave, slave
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true, Setctty: true, Ctty: 0}
	return cmd.Start()
}

func setSize(fd int, s Size) error {
	if s.Cols <= 0 || s.Rows <= 0 || s.Cols > 65535 || s.Rows > 65535 {
		return errors.New("localpty: invalid size")
	}
	return unix.IoctlSetWinsize(fd, unix.TIOCSWINSZ, &unix.Winsize{Row: uint16(s.Rows), Col: uint16(s.Cols)})
}

// Poll a nonblocking master so a full input queue or an inherited slave
// descriptor cannot hold cancellation or child exit hostage.
func poll(fd int, event int16) error {
	_, err := unix.Poll([]unix.PollFd{{Fd: int32(fd), Events: event}}, 50)
	if err == unix.EINTR {
		return nil
	}
	return err
}

func readOutput(ctx context.Context, fd int, exited <-chan struct{}, output func([]byte) error) error {
	buf := make([]byte, 16*1024)
	for ctx.Err() == nil {
		n, err := unix.Read(fd, buf)
		switch err {
		case nil:
			if n == 0 {
				return nil
			}
			if err := output(buf[:n]); err != nil {
				return err
			}
		case unix.EINTR:
			continue
		case unix.EIO: // Linux returns EIO when the last slave closes.
			return nil
		case unix.EAGAIN:
			select {
			case <-exited:
				return nil
			default:
			}
			if err := poll(fd, unix.POLLIN); err != nil {
				return err
			}
		default:
			return err
		}
	}
	return nil
}

func sendInput(ctx context.Context, fd int, exited <-chan struct{}, input <-chan []byte, resize <-chan Size) error {
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-exited:
			return nil
		case s, ok := <-resize:
			if !ok {
				resize = nil
				continue
			}
			if err := setSize(fd, s); err != nil {
				return err
			}
		case b, ok := <-input:
			if !ok {
				input = nil
				continue
			}
			for len(b) > 0 {
				select {
				case <-ctx.Done():
					return nil
				case <-exited:
					return nil
				default:
				}
				n, err := unix.Write(fd, b)
				switch err {
				case nil:
					b = b[n:]
				case unix.EINTR:
					continue
				case unix.EAGAIN:
					if err := poll(fd, unix.POLLOUT); err != nil {
						return err
					}
				default:
					return err
				}
			}
		}
	}
}

func stop(p *os.Process, fd int) {
	// The kernel only accepts foreground groups from this terminal's
	// session. In a pipeline the group can outlive its original leader,
	// so querying getsid(group) would miss the remaining processes.
	fg, err := unix.IoctlGetInt(fd, unix.TIOCGPGRP)
	if err == nil && fg > 1 && fg != unix.Getpgrp() && p.Signal(unix.Signal(0)) == nil {
		if unix.Kill(-fg, unix.SIGKILL) == nil && fg != p.Pid {
			// Give a live shell a chance to reap its job. A stopped shell
			// cannot do so, and kill(0) can still see its zombies.
			until := time.Now().Add(50 * time.Millisecond)
			for time.Now().Before(until) && unix.Kill(-fg, 0) == nil {
				time.Sleep(time.Millisecond)
			}
		}
	}
	_ = p.Kill()
}
