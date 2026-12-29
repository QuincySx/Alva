//go:build darwin

package caffeinate

import (
	"os"
	"os/exec"
	"strconv"
)

func startPlatformAssertion(mode Mode) (func(), error) {
	args := []string{"-i", "-w", strconv.Itoa(os.Getpid())}
	if mode == ModeDisplayAwake {
		args = []string{"-d", "-i", "-w", strconv.Itoa(os.Getpid())}
	}
	cmd := exec.Command("/usr/bin/caffeinate", args...)
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	return func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}, nil
}
