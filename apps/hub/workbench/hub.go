package workbench

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/QuincySx/Alva/platform/system/privatefs"
)

// HubCore has an independent profile so closing the last PTY cannot stop
// the database owner. No target selector, terminal client or input grant
// can attach to the Hub through the desktop's terminal namespace.
type HubCore struct {
	core       Core
	executable string
}

func NewHubCore(directory string) (*HubCore, error) {
	root, err := privatefs.EnsureDir(filepath.Join(directory, "hub-host"))
	if err != nil {
		return nil, err
	}
	hc, err := resolveCorePath()
	if err != nil {
		return nil, err
	}
	h := &HubCore{executable: hc}
	if err = h.core.Bind(root); err != nil {
		return nil, err
	}
	if err = h.core.prepare(); err != nil {
		return nil, err
	}
	return h, nil
}
func (h *HubCore) Socket() string { return filepath.Join(h.core.dir, "hub.sock") }
func (h *HubCore) Start(ctx context.Context, exe string) error {
	if !filepath.IsAbs(exe) {
		return errors.New("需要桌面程序的绝对路径")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	bound, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bound, h.executable, "run", "--bg", "--rm", "--no-parent", "--no-notify", "--name", "alva-hub", "--cwd", cwd, "--", exe, "--internal-hub", h.Socket())
	cmd.Dir = h.core.dir
	cmd.Env = h.core.environment()
	cmd.WaitDelay = time.Second
	if err = cmd.Run(); err != nil {
		return errors.New("herdr-core 无法启动 Hub")
	}
	return nil
}
func (h *HubCore) Stop() error { return h.core.StopIdle() }
