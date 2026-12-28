package workbench

import (
	"context"
	"crypto/rand"
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/platform/system/localpty"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

// Core owns a private herdr-core namespace. Never stop the user's default
// server. Ephemeral servers stop with the last view. Bound servers also own
// the workspace document and stop at profile shutdown.
type Core struct {
	mu    sync.Mutex
	dir   string
	count int
	state string
	park  map[string]bool
	owned map[string]bool
}

// NewManagedCore ensures stateDir, resolves herdr-core (hc), binds a Core to
// stateDir, and prepares its isolated runtime directory.
func NewManagedCore(stateDir string) (*Core, string, error) {
	root, err := privatefs.EnsureDir(stateDir)
	if err != nil {
		return nil, "", err
	}
	hc, err := resolveCorePath()
	if err != nil {
		return nil, "", err
	}
	c := &Core{}
	if err = c.Bind(root); err != nil {
		return nil, "", err
	}
	if err := c.PrepareRuntime(); err != nil {
		return nil, "", err
	}
	return c, hc, nil
}

// PrepareRuntime creates the private socket directory before an external
// launcher starts hc, including a restart on the same Core after StopIdle.
func (h *Core) PrepareRuntime() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.prepare()
}

// Dir returns the prepared private runtime directory for this Core.
func (h *Core) Dir() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.dir
}

// Environment returns the isolated environment slice for this Core's daemon.
func (h *Core) Environment() []string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return h.environment()
}

func (h *Core) Open(dir string, cfg CLILaunch) (*Local, error) {
	return h.open(dir, cfg, "alva-"+strings.ToLower(rand.Text()), false)
}

func (h *Core) Restore(dir string, cfg CLILaunch, name string) (*Local, error) {
	if !validCoreName(name) {
		return nil, errors.New("终端身份无效")
	}
	return h.open(dir, cfg, name, true)
}

func (h *Core) open(dir string, cfg CLILaunch, name string, restore bool) (*Local, error) {
	hc, err := resolveCorePath()
	if err != nil {
		return nil, err
	}
	shell := "/bin/zsh"
	if runtime.GOOS != "darwin" {
		shell = "/bin/bash"
		if _, err := os.Stat(shell); err != nil {
			shell = "/bin/sh"
		}
	}
	var target *exec.Cmd
	title := "终端"
	var initialLine string
	if cfg.Vendor == "" {
		target = localShell(dir, shell)
	} else {
		title = cfg.Title()
		if !restore {
			cli, err := cfg.command()
			if err != nil {
				return nil, err
			}
			initialLine, err = cli.line()
			if err != nil {
				return nil, err
			}
			// Retain the CLI's selected profile and environment allowlist. Never
			// forward GUI credentials to the interactive shell.
			target = interactiveShell(dir, shell, cli.Env)
		}
	}
	local, err := NewLocalProgram(dir, title, func(ctx context.Context, initial localpty.Size, resize <-chan localpty.Size, input <-chan []byte, output func([]byte) error) (result error) {
		h.mu.Lock()
		if err := h.prepare(); err != nil {
			h.mu.Unlock()
			return err
		}
		root := h.dir
		env := h.environment()
		command := func(ctx context.Context, a ...string) *exec.Cmd {
			cmd := exec.CommandContext(ctx, hc, a...)
			cmd.Env = env
			cmd.Dir = root
			cmd.WaitDelay = time.Second
			return cmd
		}
		bound, cancel := context.WithTimeout(ctx, 5*time.Second)
		live := false
		if restore {
			if raw, e := command(bound, "get", name).Output(); e == nil {
				var t struct {
					Name  string `json:"name"`
					State string `json:"state"`
				}
				live = json.Unmarshal(raw, &t) == nil && t.Name == name && t.State == "live"
			}
		}
		cancel()
		if restore && !live && cfg.Vendor != "" {
			h.mu.Unlock()
			// A stopped CLI is a normal, resumable tab. Only a user action
			// may start another interactive process.
			return nil
		}
		var args []string
		if !live {
			args = []string{"run", "--bg", "--no-parent", "--no-notify", "--name", name, "--cwd", dir, "--", "/usr/bin/env", "-u", "XDG_CONFIG_HOME", "-u", "XDG_STATE_HOME", "-u", "XDG_DATA_HOME", "-u", "XDG_RUNTIME_DIR"}
			for _, v := range target.Env {
				key, _, _ := strings.Cut(v, "=")
				if slices.Contains(cliEnvironment, key) || slices.Contains([]string{"PATH", "TERM", "COLORTERM", "HISTFILE", "INPUTRC", "BASH_ENV", "ENV", "PROMPT_COMMAND", "XDG_STATE_HOME", "CODEX_HOME", "PI_CODING_AGENT_DIR", "AGY_CLI_DISABLE_AUTO_UPDATE"}, key) {
					args = append(args, v)
				}
			}
			args = append(args, target.Args...)
		}
		run := func(parent context.Context, a ...string) error {
			bound, cancel := context.WithTimeout(parent, 10*time.Second)
			defer cancel()
			return command(bound, a...).Run()
		}
		owned := live
		h.count++
		delete(h.park, name)
		defer func() {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.count--
			delete(h.owned, name)
			if h.park[name] {
				if h.state != "" {
					_ = h.removeUnparkedLocked(name)
				}
				return
			}
			if h.count == 0 && h.state == "" {
				if err := run(context.Background(), "server", "stop"); err != nil {
					result = errors.Join(result, errors.New("herdr-core 未确认停止"))
					return
				}
				h.dir = ""
				result = errors.Join(result, os.RemoveAll(root))
			} else if owned {
				killed := run(context.Background(), "kill", name) == nil
				if !killed && !confirmTerminalGone(command, name) {
					result = errors.Join(result, errors.New("终端未确认退出"))
				} else {
					killed = true
					_ = run(context.Background(), "rm", name)
				}
				if killed && h.state != "" {
					_ = h.removeUnparkedLocked(name)
				}
			}
		}()
		var err error
		if !live {
			startCtx, stop := context.WithTimeout(ctx, 10*time.Second)
			_, err = command(startCtx, args...).Output()
			if err != nil {
				var exit *exec.ExitError
				reason := "终端服务未能创建进程"
				if errors.Is(startCtx.Err(), context.DeadlineExceeded) {
					reason = "终端服务启动超时"
				} else if errors.As(err, &exit) {
					// Never expose raw stderr: it may echo environment values or CLI arguments.
					msg := strings.ToLower(string(exit.Stderr))
					switch {
					case strings.Contains(msg, "permission denied"):
						reason = "没有执行权限"
					case strings.Contains(msg, "no such file"):
						reason = "启动程序或工作目录不存在"
					case strings.Contains(msg, "connection refused"):
						reason = "终端服务未响应"
					case strings.Contains(msg, "already exists"):
						reason = "终端名称已被占用"
					default:
						reason = fmt.Sprintf("终端服务退出码 %d", exit.ExitCode())
					}
				}
				err = fmt.Errorf("%s 启动失败 · %s", title, reason)
			}
			stop()
			owned = err == nil
		}
		var recordErr error
		if owned {
			if h.owned == nil {
				h.owned = make(map[string]bool)
			}
			h.owned[name] = true
			if h.state != "" {
				if recErr := h.recordUnparkedLocked(name); recErr != nil {
					recordErr = fmt.Errorf("记录未驻留终端失败: %w", recErr)
				}
			}
		}
		h.mu.Unlock()
		if err != nil {
			return err
		}
		if recordErr != nil {
			return recordErr
		}
		// Submit only on first creation, before the user can type. Reattachment
		// must never type into an existing shell or a running CLI.
		if !live && initialLine != "" {
			if err := run(ctx, "send", name, initialLine); err != nil {
				return errors.New("终端未能提交启动命令")
			}
		}
		client := exec.Command(hc, "attach", name)
		client.Env = env
		client.Dir = root
		return localpty.Run(ctx, client, initial, resize, input, nil, output)
	})
	if err == nil {
		local.session.target.Identity = name
		local.core = h
	}
	return local, err
}
