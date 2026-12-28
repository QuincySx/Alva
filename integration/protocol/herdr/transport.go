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

var hostPart = regexp.MustCompile(`^[a-zA-Z0-9_][a-zA-Z0-9_.-]*$`)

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

// OpenSSH passes the command through a remote shell. Keep it constant:
// terminal identities and input travel only over the protocol on stdin.
func sshArgs(host string) ([]string, error) {
	if !validHost(host) {
		return nil, errors.New("SSH 主机无效")
	}
	return []string{"-T", "-a", "-x", "-S", "none", "-oBatchMode=yes", "-oStrictHostKeyChecking=yes",
		"-oUpdateHostKeys=no", "-oClearAllForwardings=yes", "-oPermitLocalCommand=no",
		"-oConnectTimeout=8", "-oServerAliveInterval=10", "-oServerAliveCountMax=2", "--", host, "hc", "connect"}, nil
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

func commandRunner(host string) runner {
	return func(ctx context.Context, use func(io.Reader, io.Writer) error) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		home, err := os.UserHomeDir()
		if err != nil || !filepath.IsAbs(home) {
			return errors.New("无法定位用户目录")
		}
		name, args := "hc", []string{"connect"}
		vars := []string{"HOME", "USERPROFILE", "USER", "LOGNAME", "TMPDIR", "TEMP", "SystemRoot"}
		if host != "" {
			name = "ssh"
			args, err = sshArgs(host)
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
		return runPipes(ctx, path, home, args, env, use)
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
	return &Client{run: func(ctx context.Context, use func(io.Reader, io.Writer) error) error {
		return runPipes(ctx, exe, dir, []string{"connect"}, env, use)
	}}
}

func runPipes(ctx context.Context, path, home string, args []string, env map[string]string, use func(io.Reader, io.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	p, err := process.Start(process.Config{Command: path, Cwd: home, Args: args, Env: env})
	if err != nil {
		return errors.New("无法启动 hc")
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
		case strings.Contains(reason, "command not found"), strings.Contains(reason, "hc: not found"):
			err = errors.New("远端找不到 hc，请检查非交互式 SSH 的 PATH")
		case errors.Is(err, io.EOF), errors.Is(err, io.ErrUnexpectedEOF):
			err = errors.New("hc 连接已关闭，请检查主机、服务和终端状态")
		}
	}
	return errors.Join(err, closeErr)
}
