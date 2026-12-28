//go:build desktop

package main

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// HubCore owns an independent herdr-core profile so closing the last PTY
// cannot stop the desktop database host. No target selector, terminal client,
// or input grant can attach to the Hub through the terminal namespace.
type HubCore struct {
	core       *workbench.Core
	executable string
}

func NewHubCore(directory string) (*HubCore, error) {
	core, hc, err := workbench.NewManagedCore(filepath.Join(directory, "hub-host"))
	if err != nil {
		return nil, err
	}
	return &HubCore{core: core, executable: hc}, nil
}

func (h *HubCore) Socket() string { return filepath.Join(h.core.Dir(), "hub.sock") }

func (h *HubCore) Start(ctx context.Context, exe string) error {
	if !filepath.IsAbs(exe) {
		return errors.New("需要桌面程序的绝对路径")
	}
	cwd, err := os.Getwd()
	if err != nil {
		return err
	}
	if err := h.core.PrepareRuntime(); err != nil {
		return err
	}
	bound, cancel := context.WithTimeout(ctx, 12*time.Second)
	defer cancel()
	cmd := exec.CommandContext(bound, h.executable, "run", "--bg", "--rm", "--no-parent", "--no-notify", "--name", "alva-hub", "--cwd", cwd, "--", exe, "--internal-hub", h.Socket())
	cmd.Dir = h.core.Dir()
	cmd.Env = h.core.Environment()
	cmd.WaitDelay = time.Second
	if err = cmd.Run(); err != nil {
		return errors.New("herdr-core 无法启动 Hub")
	}
	return nil
}

func (h *HubCore) Stop() error { return h.core.StopIdle() }
