//go:build darwin

package remotedesktop

import (
	"context"
	"errors"
	"fmt"
	"image/jpeg"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

func platformCaptureFrame(ctx context.Context, target CaptureTarget, displayID uint32, _ int) ([]byte, int, int, error) {
	tmp := filepath.Join(os.TempDir(), fmt.Sprintf("alva-rd-%d.jpg", os.Getpid()))
	defer os.Remove(tmp)

	args := []string{"-x", "-t", "jpg"}
	if displayID > 0 {
		args = append(args, "-D", strconv.FormatUint(uint64(displayID), 10))
	}
	args = append(args, tmp)
	cmd := exec.CommandContext(ctx, "/usr/sbin/screencapture", args...)
	if out, err := cmd.CombinedOutput(); err != nil {
		return nil, 0, 0, fmt.Errorf("screencapture failed: %w (%s)", err, strings.TrimSpace(string(out)))
	}
	raw, err := os.ReadFile(tmp)
	if err != nil {
		return nil, 0, 0, err
	}
	cfg, err := jpeg.DecodeConfig(strings.NewReader(string(raw)))
	if err != nil {
		return raw, 0, 0, nil
	}
	return raw, cfg.Width, cfg.Height, nil
}

func platformInjectInput(_ context.Context, _ InputEvent) error {
	return errors.New("native macOS input helper not attached in headless runtime")
}

// platformIsScreenLocked checks macOS CGSession via ioreg (fast, zero-CGO) to
// detect true LoginWindow lock so Alva reports honest degradation instead of black frames.
func platformIsScreenLocked() bool {
	out, err := exec.Command("/usr/sbin/ioreg", "-n", "Root", "-d1").Output()
	if err != nil {
		return false
	}
	return strings.Contains(string(out), `"CGSSessionScreenIsLocked" = Yes`)
}
