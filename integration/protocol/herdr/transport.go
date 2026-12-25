package herdr

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/QuincySx/Alva/platform/system/process"
)

var (
	hostPart    = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)
	commandWord = regexp.MustCompile(`^[A-Za-z0-9_][A-Za-z0-9_.:-]*$`)
)

func validHost(host string) bool {
	if len(host) > 320 {
		return false
	}
	user, name, ok := strings.Cut(host, "@")
	if !ok {
		name = host
	} else if !hostPart.MatchString(user) {
		return false
	}
	if hostPart.MatchString(name) {
		return true
	}
	a, err := netip.ParseAddr(name)
	return err == nil && a.Is6() && a.Zone() == ""
}

// OpenSSH passes the command through a remote shell. Only fixed operations
// and a restricted terminal id can appear there. Text travels over stdin.
func sshArgs(host, backend string, args []string) ([]string, error) {
	if !validHost(host) {
		return nil, errors.New("SSH 主机无效")
	}
	for _, arg := range append([]string{backend}, args...) {
		if arg != "--cols" && arg != "--rows" && !commandWord.MatchString(arg) {
			return nil, errors.New("远端命令参数无效")
		}
	}
	flags := []string{"-T", "-a", "-x", "-S", "none", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
		"-oUpdateHostKeys=no", "-oClearAllForwardings=yes", "-oPermitLocalCommand=no",
		"-oConnectTimeout=8", "-oServerAliveInterval=10", "-oServerAliveCountMax=2", "--", host, backend}
	return append(flags, args...), nil
}

func executable(home, name string) (string, error) {
	// Desktop launches may not inherit the interactive shell's PATH.
	for _, dir := range append(filepath.SplitList(process.SafePath), filepath.Join(home, ".local", "bin")) {
		if path, err := exec.LookPath(filepath.Join(dir, name)); err == nil && filepath.IsAbs(path) {
			return path, nil
		}
	}
	return "", fmt.Errorf("未找到 %s，请检查安装位置", name)
}

func commandRunner(backend, host string) runner {
	return func(ctx context.Context, args []string, use func(io.Reader, io.Writer) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return errors.New("无法定位用户目录")
		}
		name := backend
		vars := []string{"HOME", "USERPROFILE", "USER", "LOGNAME", "TMPDIR", "TEMP", "SystemRoot"}
		if host != "" {
			name = "ssh"
			args, err = sshArgs(host, backend, args)
			if err != nil {
				return err
			}
			vars = append(vars, "SSH_AUTH_SOCK")
		} else {
			vars = append(vars, "XDG_CONFIG_HOME", "XDG_STATE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR", "SHELL")
		}
		path, err := executable(home, name)
		if err != nil {
			return err
		}
		env := make(map[string]string)
		for _, k := range vars {
			if s, ok := os.LookupEnv(k); ok {
				env[k] = s
			}
		}
		return runPipes(ctx, backend, path, home, args, env, use)
	}
}

// PrivateCore connects only to the owner's explicit private hc environment.
func PrivateCore(exe, dir string, environment []string) *Client {
	env := map[string]string{}
	for _, entry := range environment {
		k, v, ok := strings.Cut(entry, "=")
		if ok {
			env[k] = v
		}
	}
	return &Client{core: true, run: func(ctx context.Context, args []string, use func(io.Reader, io.Writer) error) error {
		return runPipes(ctx, "hc", exe, dir, args, env, use)
	}}
}

func runPipes(ctx context.Context, backend, path, home string, args []string, env map[string]string, use func(io.Reader, io.Writer) error) error {
	p, err := process.Start(process.Config{Command: path, Cwd: home, Args: args, Env: env})
	if err != nil {
		return fmt.Errorf("无法启动 %s", backend)
	}
	stop := context.AfterFunc(ctx, p.BeginClose)
	defer stop()
	// Drain stderr so the child never blocks. Never display its raw contents.
	diagnostic := make(chan string, 1)
	go func() {
		var buf bytes.Buffer
		_, _ = io.Copy(&buf, io.LimitReader(p.Stderr, 4096))
		_, _ = io.Copy(io.Discard, p.Stderr)
		diagnostic <- buf.String()
	}()
	err = use(p.Stdout, p.Stdin)
	closeErr := p.Close(context.Background())
	reason := <-diagnostic
	if ctx.Err() != nil {
		err = ctx.Err()
	} else if err != nil {
		switch {
		case strings.Contains(reason, "Host key verification failed"), strings.Contains(reason, "REMOTE HOST IDENTIFICATION HAS CHANGED"):
			err = errors.New("SSH 主机身份未验证或已变化，请在系统终端核对")
		case strings.Contains(reason, "Permission denied"):
			err = errors.New("SSH 登录失败，请检查主机别名和密钥")
		case strings.Contains(reason, "command not found"), strings.Contains(reason, backend+": not found"):
			err = fmt.Errorf("远端找不到 %s，请检查非交互式 SSH 的 PATH", backend)
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			err = fmt.Errorf("%s 连接已关闭，请检查主机、服务和终端状态", backend)
		}
	}
	return errors.Join(err, closeErr)
}
