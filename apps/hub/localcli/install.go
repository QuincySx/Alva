package localcli

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/internal/clipath"
)

const installTimeout = 3 * time.Minute

// DetectInstallers reports which supported package managers (mise, npm) are
// present in the resolved CLI search directories. It checks executable presence
// only and never runs either tool.
func DetectInstallers(ctx context.Context, env Environment) []string {
	dirs := searchDirectories(ctx, env)
	var methods []string
	for _, method := range []string{hub.LocalInstallMise, hub.LocalInstallNPM} {
		if lookPath(dirs, method) != "" {
			methods = append(methods, method)
		}
	}
	return methods
}

// Install runs the explicit, user-confirmed mise or npm command for spec's
// official npm package under the resolved login PATH.
func Install(ctx context.Context, env Environment, spec hub.EngineSpec, method string) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	binary, args, display, ok := hub.LocalInstallCommand(spec.NPMPackage, method)
	if !ok {
		return fmt.Errorf("不支持通过 %s 安装 %s", method, spec.Name)
	}
	dirs := searchDirectories(ctx, env)
	command := lookPath(dirs, binary)
	if command == "" {
		return fmt.Errorf("未找到 %s，请先安装 %s", binary, binary)
	}
	path := strings.Join(clipath.Unique(append([]string{filepath.Dir(command)}, dirs...)), string(os.PathListSeparator))
	if !hub.ValidLocalPath(path) {
		return errors.New("无法确定安装所需的 PATH")
	}
	timeout := installTimeout
	if env.Timeout > 0 && env.Timeout < timeout {
		timeout = env.Timeout
	}
	runCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, command, args...)
	environ := append(withoutKey(os.Environ(), "PATH"), "PATH="+path)
	if filepath.IsAbs(env.Home) {
		environ = append(withoutKey(environ, "HOME"), "HOME="+env.Home)
		cmd.Dir = env.Home
	}
	cmd.Env = environ
	output := &boundedBuffer{limit: 64 << 10}
	cmd.Stdout, cmd.Stderr = output, output
	cmd.WaitDelay = 2 * time.Second
	if err := cmd.Run(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		detail := installFailureLine(output.Bytes())
		if detail != "" {
			return fmt.Errorf("%s 失败：%s", display, detail)
		}
		return fmt.Errorf("%s 失败：%w", display, err)
	}
	return nil
}

func installFailureLine(output []byte) string {
	lines := strings.Split(string(output), "\n")
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || !utf8.ValidString(line) || strings.ContainsRune(line, '\x00') {
			continue
		}
		if len([]rune(line)) > 160 {
			return string([]rune(line)[:160]) + "…"
		}
		return line
	}
	return ""
}
