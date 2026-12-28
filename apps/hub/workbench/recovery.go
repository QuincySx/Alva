package workbench

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/user"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"

	"github.com/QuincySx/Alva/integration/protocol/herdr"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

const coreServiceDir = "service"

var coreName = regexp.MustCompile("^alva-[a-z2-7]{26}$")

var resolveCorePath = corePath

var processLaunchToken = rand.Text()

func validCoreName(s string) bool { return coreName.MatchString(s) }

func corePath() (string, error) {
	for _, base := range localDirectories() {
		if filepath.IsAbs(base) {
			if f, e := exec.LookPath(filepath.Join(base, "hc")); e == nil {
				return f, nil
			}
		}
	}
	return "", errors.New("未找到 herdr-core (hc)，请先安装")
}

// Bind before opening any views. Keep the socket short even with long macOS
// application-support paths. Persistent state belongs to this profile alone.
func (h *Core) Bind(directory string) error {
	if !filepath.IsAbs(directory) {
		return errors.New("无效的工作台目录")
	}
	state, err := privatefs.EnsureDir(filepath.Join(directory, "desktop-core"))
	if err != nil {
		return err
	}
	// Keep the daemon lock namespace paired with the persistent socket layout.
	// An old hc with an unlinked /tmp socket may still hold its own core.lock.
	// Leave its processes alone. Workspace checkpoints stay in desktop-core.
	if _, err := privatefs.EnsureDir(filepath.Join(state, coreServiceDir)); err != nil {
		return err
	}
	h.state = state
	return nil
}

// The host starts with an isolated HOME. Use the OS account so it and the
// desktop derive the same address before the private handshake. Live IPC
// must not disappear when the user empties TMPDIR or /tmp.
func coreRuntimeRoot() (string, error) {
	account, err := user.Current()
	if err != nil {
		return "", err
	}
	if !filepath.IsAbs(account.HomeDir) {
		return "", errors.New("无法确定工作台通信目录")
	}
	root := filepath.Join(account.HomeDir, ".alva-run")
	// Leave room for the longest hc holder socket on macOS (sun_path[104]).
	if runtime.GOOS == "darwin" && len(root)+len("/alva-hc-0123456789abcdef01/herdr-core/default.holder.01234567.sock") >= 104 {
		root = filepath.Join("/Users/Shared", ".alva-run-"+account.Uid)
	}
	return privatefs.EnsureDir(root)
}

func (h *Core) prepare() error {
	if h.dir != "" {
		// A previously stopped core keeps its address for reattachment.
		_, err := privatefs.EnsureDir(h.dir)
		return err
	}
	root, err := coreRuntimeRoot()
	if err != nil {
		return err
	}
	if h.state == "" {
		h.dir, err = os.MkdirTemp(root, "alva-hc-")
	} else {
		sum := sha256.Sum256([]byte(h.state))
		h.dir, err = privatefs.EnsureDir(filepath.Join(root, fmt.Sprintf("alva-hc-%x", sum[:9])))
	}
	return err
}
func (h *Core) environment() []string {
	root := h.dir
	if h.state != "" {
		root = filepath.Join(h.state, coreServiceDir)
	}
	return []string{"HOME=" + root, "XDG_CONFIG_HOME=" + root, "XDG_STATE_HOME=" + root, "XDG_DATA_HOME=" + root, "XDG_RUNTIME_DIR=" + h.dir, "PATH=/usr/bin:/bin:/usr/sbin:/sbin", "SHELL=/bin/sh", "TERM=xterm-256color", "LANG=en_US.UTF-8"}
}

// Park detaches only the clients. Explicit tab closure still kills the program.
func (h *Core) Park(names ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == "" {
		return
	}
	h.park = make(map[string]bool, len(names))
	for _, name := range names {
		if validCoreName(name) {
			h.park[name] = true
			_ = h.removeUnparkedLocked(name)
		}
	}
	for name := range h.owned {
		if !h.park[name] {
			_ = h.recordUnparkedLocked(name)
		}
	}
}

const unparkedDirName = "unparked"

type unparkedRecord struct {
	Name  string `json:"name"`
	PID   int    `json:"pid"`
	Token string `json:"token,omitempty"`
}

func (h *Core) unparkedDir() string {
	if h.state == "" {
		return ""
	}
	return filepath.Join(h.state, unparkedDirName)
}

func openUnparkedRoot(dir string) (*os.Root, error) {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, os.ErrNotExist
	}
	if err != nil {
		return nil, err
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("无效的未驻留终端目录")
	}
	if err := privatefs.CheckDir(dir); err != nil {
		return nil, err
	}
	return os.OpenRoot(dir)
}

func (h *Core) recordUnparkedLocked(name string) error {
	if h.state == "" || !validCoreName(name) {
		return nil
	}
	dir, err := privatefs.EnsureDir(h.unparkedDir())
	if err != nil {
		return err
	}
	data, err := json.Marshal(unparkedRecord{Name: name, PID: os.Getpid(), Token: processLaunchToken})
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".unparked-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	defer os.Remove(tmpName)
	if err = tmp.Chmod(0600); err != nil {
		_ = tmp.Close()
		return err
	}
	if _, err = tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err = tmp.Close(); err != nil {
		return err
	}
	return os.Rename(tmpName, filepath.Join(dir, name))
}

func (h *Core) removeUnparkedLocked(name string) error {
	if h.state == "" || !validCoreName(name) {
		return nil
	}
	root, err := openUnparkedRoot(h.unparkedDir())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Remove(name)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func readUnparkedDir(dir string, excludePID int, excludeToken string) ([]string, error) {
	root, err := openUnparkedRoot(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer root.Close()
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var names []string
	for _, entry := range entries {
		name := entry.Name()
		if !validCoreName(name) || !entry.Type().IsRegular() {
			continue
		}
		if excludePID > 0 {
			f, err := root.Open(name)
			if err != nil {
				continue
			}
			raw, readErr := io.ReadAll(io.LimitReader(f, 4096))
			_ = f.Close()
			if readErr == nil {
				var rec unparkedRecord
				if json.Unmarshal(raw, &rec) == nil && rec.PID == excludePID && rec.Token != "" && rec.Token == excludeToken {
					continue
				}
			}
		}
		names = append(names, name)
	}
	slices.Sort(names)
	return names, nil
}

// confirmTerminalGone runs `hc get <name>` under a fresh bounded context and
// returns true ONLY when hc positively confirms the terminal is absent or no
// longer live. Ambiguous failures, timeouts, or spawn errors return false so
// callers keep the unparked marker and surface the failure.
func confirmTerminalGone(command func(context.Context, ...string) *exec.Cmd, name string) bool {
	checkCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	raw, err := command(checkCtx, "get", name).Output()
	if checkCtx.Err() != nil {
		return false
	}
	if err == nil {
		var info struct {
			Name  string `json:"name"`
			State string `json:"state"`
		}
		return json.Unmarshal(raw, &info) == nil && info.Name == name && info.State == "exited"
	}
	var exitErr *exec.ExitError
	if !errors.As(err, &exitErr) {
		return false
	}
	msg := strings.TrimPrefix(strings.TrimSpace(string(exitErr.Stderr)), "error: ")
	return msg == fmt.Sprintf("no terminal %q", name) || msg == fmt.Sprintf("no such terminal %q", name) || msg == fmt.Sprintf("terminal %q not found", name)
}

// Unparked returns the sorted terminal identities currently recorded as
// unparked under this bound core's private registry.
func (h *Core) Unparked() ([]string, error) {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == "" {
		return nil, errors.New("未绑定工作台")
	}
	return readUnparkedDir(h.unparkedDir(), 0, "")
}

// HasStaleUnparked reports whether unparked terminal records left by another
// (crashed) UI process exist under this bound core's private registry.
func (h *Core) HasStaleUnparked() bool {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == "" {
		return false
	}
	names, err := readUnparkedDir(h.unparkedDir(), os.Getpid(), processLaunchToken)
	return err == nil && len(names) > 0
}

// SweepUnparked terminates only unparked desktop-core terminals recorded by a
// crashed UI session under directory. It never stops the hc server over parked
// or shared terminals and never removes bound runtime directories.
func SweepUnparked(ctx context.Context, directory string) error {
	var h Core
	if err := h.Bind(directory); err != nil {
		return err
	}
	return h.sweepUnparked(ctx, 0, "")
}

// SweepStaleUnparked terminates unparked desktop-core terminals left behind by
// an earlier UI process, skipping any owned by the current process instance.
func (h *Core) SweepStaleUnparked(ctx context.Context) error {
	return h.sweepUnparked(ctx, os.Getpid(), processLaunchToken)
}

func (h *Core) sweepUnparked(ctx context.Context, excludePID int, excludeToken string) error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.state == "" {
		return errors.New("未绑定工作台")
	}
	names, err := readUnparkedDir(h.unparkedDir(), excludePID, excludeToken)
	if err != nil || len(names) == 0 {
		return err
	}
	hc, err := resolveCorePath()
	if err != nil {
		return err
	}
	if err = h.prepare(); err != nil {
		return err
	}
	root := h.dir
	env := h.environment()
	command := func(parent context.Context, a ...string) *exec.Cmd {
		cmd := exec.CommandContext(parent, hc, a...)
		cmd.Env = env
		cmd.Dir = root
		cmd.WaitDelay = time.Second
		return cmd
	}
	run := func(parent context.Context, a ...string) error {
		bound, cancel := context.WithTimeout(parent, 5*time.Second)
		defer cancel()
		return command(bound, a...).Run()
	}
	var errs error
	for _, name := range names {
		if ctx.Err() != nil {
			return errors.Join(errs, ctx.Err())
		}
		if killErr := run(ctx, "kill", name); killErr != nil {
			if ctx.Err() != nil || !confirmTerminalGone(command, name) {
				errs = errors.Join(errs, fmt.Errorf("终端 %s 未确认退出: %w", name, killErr))
				continue
			}
		}
		_ = run(ctx, "rm", name)
		_ = h.removeUnparkedLocked(name)
	}
	return errs
}

// Workspace exchanges a versioned document of opaque Hub references and
// terminal identities via hc connect. No messages or credentials go to a PTY.
func (h *Core) Workspace(ctx context.Context, write []byte) ([]byte, error) {
	var result []byte
	err := h.connect(ctx, func(ctx context.Context, r io.Reader, w io.Writer) error {
		var err error
		result, err = herdr.ExchangeDocument(ctx, r, w, "alva.workspace.v1", write)
		return err
	})
	return result, err
}
func (h *Core) ShellDirectories(ctx context.Context, names []string) map[string]string {
	if len(names) == 0 {
		return nil
	}
	var dirs map[string]string
	_ = h.connect(ctx, func(ctx context.Context, r io.Reader, w io.Writer) error {
		var err error
		dirs, err = herdr.ShellDirectories(ctx, r, w, names)
		return err
	})
	return dirs
}
func (h *Core) connect(ctx context.Context, use func(context.Context, io.Reader, io.Writer) error) error {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	for !h.mu.TryLock() {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(10 * time.Millisecond):
		}
	}
	defer h.mu.Unlock()
	if h.state == "" {
		return errors.New("未绑定工作台")
	}
	hc, err := resolveCorePath()
	if err != nil {
		return err
	}
	if err = h.prepare(); err != nil {
		return err
	}
	cmd := exec.CommandContext(ctx, hc, "connect")
	cmd.Dir = h.dir
	cmd.Env = h.environment()
	cmd.WaitDelay = time.Second
	in, err := cmd.StdinPipe()
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := cmd.StdoutPipe()
	if err != nil {
		return err
	}
	defer out.Close()
	if err := cmd.Start(); err != nil {
		return err
	}
	err = use(ctx, out, in)
	_ = in.Close()
	if err != nil {
		cancel()
	}
	return errors.Join(err, cmd.Wait())
}

// Release only this stopped owner's empty socket directories. Rmdir cannot
// unlink a socket, a file, a symlink, or a directory that gained a new entry.
// A leftover folder must never turn a successful shutdown into a failure.
func releaseEmptyRuntime(dir string) {
	if privatefs.CheckDir(dir) != nil {
		return
	}
	_ = syscall.Rmdir(filepath.Join(dir, "herdr-core"))
	_ = syscall.Rmdir(dir)
}

func (h *Core) StopIdle() error {
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.dir == "" || h.state == "" || h.count != 0 || len(h.park) > 0 {
		return nil
	}
	if err := privatefs.CheckDir(h.dir); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	hc, err := resolveCorePath()
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, hc, "server", "stop")
	cmd.Dir = h.dir
	cmd.Env = h.environment()
	if err := cmd.Run(); err != nil {
		return err
	}
	releaseEmptyRuntime(h.dir)
	return nil
}
