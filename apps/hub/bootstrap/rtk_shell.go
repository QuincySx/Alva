package bootstrap

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/localcli"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type rtkAddonPrefs struct {
	RTKAlvaEnabled bool `json:"rtk_alva_enabled"`
}

type rtkShellRewriter struct {
	dataDir string
	// Test seams (nil in production).
	enabledFn func() bool
	lookupBin func(context.Context) string
	rewriteFn func(ctx context.Context, bin, cmd string) (string, bool)
}

func newRTKShellMiddleware(dataDir string) abi.Middleware {
	r := &rtkShellRewriter{dataDir: dataDir}
	return core.PrepareTool("rtk-shell-rewrite", r.PrepareTool)
}

func (r *rtkShellRewriter) enabled() bool {
	if r.enabledFn != nil {
		return r.enabledFn()
	}
	if r.dataDir == "" {
		return false
	}
	raw, err := os.ReadFile(filepath.Join(r.dataDir, "desktop-core", "addons.json"))
	if err != nil {
		return false
	}
	var prefs rtkAddonPrefs
	if json.Unmarshal(raw, &prefs) != nil {
		return false
	}
	return prefs.RTKAlvaEnabled
}

func (r *rtkShellRewriter) findRTK(ctx context.Context) string {
	if r.lookupBin != nil {
		return r.lookupBin(ctx)
	}
	if path, err := exec.LookPath("rtk"); err == nil && filepath.IsAbs(path) {
		return path
	}
	env := localcli.CurrentEnvironment()
	if env.Shell != "" && env.Home != "" {
		if pathEnv, err := localcli.LoginShellPath(ctx, env.Shell, env.Home); err == nil {
			for _, dir := range filepath.SplitList(pathEnv) {
				if dir == "" {
					continue
				}
				candidate := filepath.Join(dir, "rtk")
				if isExecutableFile(candidate) {
					return candidate
				}
			}
		}
	}
	candidates := []string{"/opt/homebrew/bin/rtk", "/usr/local/bin/rtk"}
	if env.Home != "" {
		candidates = append([]string{
			filepath.Join(env.Home, ".local", "bin", "rtk"),
			filepath.Join(env.Home, ".local", "share", "mise", "shims", "rtk"),
		}, candidates...)
	}
	for _, candidate := range candidates {
		if isExecutableFile(candidate) {
			return candidate
		}
	}
	return ""
}

func isExecutableFile(path string) bool {
	info, err := os.Stat(path)
	return err == nil && !info.IsDir() && info.Mode()&0o111 != 0
}

func (r *rtkShellRewriter) rewriteCommand(ctx context.Context, bin, cmd string) (string, bool) {
	if r.rewriteFn != nil {
		return r.rewriteFn(ctx, bin, cmd)
	}
	tctx, cancel := context.WithTimeout(ctx, 600*time.Millisecond)
	defer cancel()
	c := exec.CommandContext(tctx, bin, "rewrite", cmd)
	var stdout bytes.Buffer
	c.Stdout = &stdout
	if err := c.Run(); err != nil {
		return "", false
	}
	out := strings.TrimSpace(stdout.String())
	if out == "" || out == cmd {
		return "", false
	}
	return out, true
}

func rtkShouldSkipCommand(cmd string) bool {
	trimmed := strings.TrimSpace(cmd)
	if trimmed == "" || strings.ContainsAny(trimmed, "\r\n") || strings.Contains(trimmed, "<<") {
		return true
	}
	if strings.HasPrefix(trimmed, "rtk ") || trimmed == "rtk" {
		return true
	}
	// Already using an absolute or quoted rtk binary.
	fields := strings.Fields(trimmed)
	if len(fields) > 0 {
		base := filepath.Base(strings.Trim(fields[0], `"'`))
		if base == "rtk" {
			return true
		}
	}
	return false
}

func rtkQuotePosix(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

func (r *rtkShellRewriter) PrepareTool(ctx context.Context, _ abi.ToolPreparationContext, call wire.ToolCall) (abi.ToolPreparation, error) {
	if call.Name != "execute_shell" || len(call.Arguments) == 0 || !r.enabled() {
		return abi.ToolPreparation{}, nil
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(call.Arguments, &fields); err != nil || fields == nil {
		return abi.ToolPreparation{}, nil
	}
	// Never wrap background or stdin-driven interactive commands.
	if rawBG, ok := fields["run_in_background"]; ok {
		var bg bool
		if json.Unmarshal(rawBG, &bg) == nil && bg {
			return abi.ToolPreparation{}, nil
		}
	}
	if rawStdin, ok := fields["stdin"]; ok {
		var stdin string
		if json.Unmarshal(rawStdin, &stdin) == nil && stdin != "" {
			return abi.ToolPreparation{}, nil
		}
	}
	rawCmd, ok := fields["command"]
	if !ok {
		return abi.ToolPreparation{}, nil
	}
	var cmd string
	if err := json.Unmarshal(rawCmd, &cmd); err != nil || rtkShouldSkipCommand(cmd) {
		return abi.ToolPreparation{}, nil
	}
	bin := r.findRTK(ctx)
	if bin == "" {
		return abi.ToolPreparation{}, nil
	}
	rewritten, changed := r.rewriteCommand(ctx, bin, cmd)
	if !changed || !strings.HasPrefix(rewritten, "rtk ") {
		return abi.ToolPreparation{}, nil
	}
	// Pin the resolved absolute rtk path so Alva's minimal isolated shell PATH
	// always resolves the binary cleanly.
	effective := rtkQuotePosix(bin) + rewritten[len("rtk"):]
	encoded, err := json.Marshal(effective)
	if err != nil {
		return abi.ToolPreparation{}, nil
	}
	fields["command"] = encoded
	updated, err := json.Marshal(fields)
	if err != nil {
		return abi.ToolPreparation{}, nil
	}
	return abi.ToolPreparation{Arguments: updated}, nil
}
