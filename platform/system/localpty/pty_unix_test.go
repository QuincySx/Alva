//go:build darwin || linux

package localpty

import (
	"context"
	"errors"
	"fmt"
	"os/exec"
	"runtime"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

func shell(t *testing.T) *exec.Cmd {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("/bin/sh", "-i")
	if runtime.GOOS == "darwin" {
		cmd = exec.Command("/bin/zsh", "-f", "-i")
	}
	cmd.Dir = dir
	cmd.Env = []string{"HOME=" + dir, "PATH=/usr/bin:/bin", "TERM=xterm-256color", "LANG=C", "PS1=ready> ", "HISTFILE=/dev/null"}
	return cmd
}

func TestInteractiveTerminal(t *testing.T) {
	ctx, cancel := context.WithTimeout(t.Context(), 8*time.Second)
	defer cancel()
	input := make(chan []byte, 8)
	resize := make(chan Size)
	received := make(chan string, 32)
	done := make(chan error, 1)
	cmd := shell(t)
	go func() {
		ready := false
		done <- Run(ctx, cmd, Size{Cols: 88, Rows: 34}, resize, input, func() {
			ready = true
		}, func(b []byte) error {
			if !ready {
				return errors.New("output before ready")
			}
			select {
			case received <- string(b):
				return nil
			case <-ctx.Done():
				return ctx.Err()
			}
		})
	}()
	var output strings.Builder
	waitFor := func(token string) {
		t.Helper()
		for !strings.Contains(output.String(), token) {
			select {
			case s := <-received:
				output.WriteString(s)
			case err := <-done:
				t.Fatalf("exit before %q: %v, output %q", token, err, output.String())
			case <-ctx.Done():
				t.Fatalf("timeout before %q: output %q", token, output.String())
			}
		}
		output.Reset()
	}
	waitFor("ready>")
	input <- []byte("test -t 0 && test -t 1 && test -t 2 && stty size\r")
	waitFor("34 88")
	select {
	case resize <- Size{Cols: 109, Rows: 43}:
	case <-ctx.Done():
		t.Fatal(ctx.Err())
	}
	input <- []byte("stty size\r")
	waitFor("43 109")
	input <- []byte("sh -c 'printf \"running-%s\\n\" job; exec sleep 30'\r")
	waitFor("running-job")
	input <- []byte{3}
	waitFor("ready>")
	input <- []byte("printf 'back-%s\\n' ok\r")
	waitFor("back-ok")
	input <- []byte("exit 0\r")
	if err := <-done; err != nil {
		t.Fatalf("exit: %v", err)
	}
}

func TestCancelForeground(t *testing.T) {
	for _, tc := range []struct {
		name        string
		pipeline    bool
		stopped     bool
		outputFails bool
	}{
		{name: "context"},
		{name: "output", outputFails: true},
		{name: "pipeline", pipeline: true},
		{name: "stopped-shell", stopped: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
			defer cancel()
			input := make(chan []byte, 1)
			sinkErr := errors.New("output disconnected")
			cmd := shell(t)
			var output strings.Builder
			var pid int
			var canceled time.Time
			err := Run(ctx, cmd, Size{80, 24}, nil, input, func() {
				var prefix, job string
				if tc.pipeline {
					prefix = "true | "
					job = "cat >/dev/null; "
				}
				if tc.stopped {
					job = fmt.Sprintf("kill -STOP %d; ", cmd.Process.Pid)
				}
				input <- []byte(prefix + "sh -c 'trap \"\" HUP; " + job + "echo child:$$; exec sleep 10'\r")
			}, func(data []byte) error {
				output.Write(data)
				start := strings.LastIndex(output.String(), "child:")
				if start < 0 {
					return nil
				}
				marker := output.String()[start+len("child:"):]
				if !strings.Contains(marker, "\r") {
					return nil
				}
				if _, err := fmt.Sscanf(marker, "%d", &pid); err != nil {
					return nil // The command itself may be echoed first.
				}
				canceled = time.Now()
				if tc.outputFails {
					return sinkErr
				}
				cancel()
				return nil
			})
			want := context.Canceled
			if tc.outputFails {
				want = sinkErr
			}
			if !errors.Is(err, want) || pid <= 1 {
				t.Fatalf("Run = %v, want %v, output %q", err, want, output.String())
			}
			if cmd.ProcessState == nil {
				t.Fatal("Run returned before reaping shell")
			}
			if elapsed := time.Since(canceled); elapsed > 2*time.Second {
				t.Fatalf("shutdown took %v", elapsed)
			}
			if tc.stopped {
				// The orphaned job may stay a zombie until PID 1 reaps it.
				return
			}
			if err := unix.Kill(pid, 0); err != unix.ESRCH {
				t.Fatalf("foreground process %d remains: %v", pid, err)
			}
		})
	}
}

func TestTimeoutBlockedInput(t *testing.T) {
	cmd := shell(t)
	cmd.Path = "/bin/sh"
	cmd.Args = []string{"sh", "-c", "stty raw -echo; printf blocked; exec sleep 20"}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	input := make(chan []byte, 1)
	sent := false
	err := Run(ctx, cmd, Size{80, 24}, nil, input, nil, func(data []byte) error {
		if !sent {
			input <- make([]byte, 1<<20)
			sent = true
		}
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) || !sent || cmd.ProcessState == nil {
		t.Fatalf("blocked input: err=%v, sent=%v, state=%v", err, sent, cmd.ProcessState)
	}
}

func TestCanceledBeforeStart(t *testing.T) {
	cmd := shell(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	err := Run(ctx, cmd, Size{80, 24}, nil, nil, nil, func([]byte) error { return nil })
	if !errors.Is(err, context.Canceled) || cmd.Process != nil {
		t.Fatalf("err=%v, process=%v", err, cmd.Process)
	}
}
