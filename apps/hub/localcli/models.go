package localcli

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
)

const discoverModelsTimeout = 12 * time.Second
const maxDiscoveredModels = 64

// DiscoverModels queries an already-enabled local CLI for the models available
// to its configured account. It never runs for unapproved CLIs.
func DiscoverModels(ctx context.Context, saved hub.LocalEngine) ([]string, error) {
	if err := saved.Validate(); err != nil {
		return nil, err
	}
	switch saved.Vendor {
	case "codex":
		return discoverCodexModels(ctx, saved)
	case "pi":
		return discoverPiModels(ctx, saved)
	case "antigravity", "antigravity-cli":
		return discoverAgyModels(ctx, saved)
	case "codex-acp", "claude-acp":
		return discoverACPModels(ctx, saved)
	case "claude":
		return hub.SuggestedLocalModels("claude"), nil
	default:
		return hub.SuggestedLocalModels(saved.Vendor), nil
	}
}

func discoverEnv(saved hub.LocalEngine) []string {
	if saved.Vendor == "codex" {
		// Keep a narrow subset of the native Codex execution allowlist. The
		// subscription must come from the selected profile, never a GUI API key.
		env := []string{"PATH=" + saved.Path, "CODEX_HOME=" + saved.ConfigDirectory}
		for _, key := range []string{
			"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ",
			"USERPROFILE", "SYSTEMROOT", "APPDATA", "LOCALAPPDATA", "TEMP", "TMP",
			"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
			"MISE_DATA_DIR", "MISE_CONFIG_DIR", "MISE_CACHE_DIR", "VOLTA_HOME", "NVM_DIR", "ASDF_DATA_DIR",
			"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
			"SSL_CERT_FILE", "SSL_CERT_DIR", "NODE_EXTRA_CA_CERTS",
		} {
			if value, ok := os.LookupEnv(key); ok {
				env = append(env, key+"="+value)
			}
		}
		return env
	}
	env := append(withoutKey(os.Environ(), "PATH"), "PATH="+saved.Path)
	switch saved.Vendor {
	case "codex-acp":
		if saved.ConfigDirectory != "" {
			env = append(withoutKey(env, "CODEX_HOME"), "CODEX_HOME="+saved.ConfigDirectory)
		}
	case "pi":
		if saved.ConfigDirectory != "" {
			env = append(withoutKey(env, "PI_CODING_AGENT_DIR"), "PI_CODING_AGENT_DIR="+saved.ConfigDirectory)
		}
	case "claude", "claude-acp":
		env = withoutKey(env, "CLAUDE_CONFIG_DIR")
		env = withoutKey(env, "CLAUDE_SECURESTORAGE_CONFIG_DIR")
	}
	return env
}

func discoverCodexModels(ctx context.Context, saved hub.LocalEngine) ([]string, error) {
	if saved.ConfigDirectory == "" {
		return nil, errors.New("请先选择 Codex 账号目录")
	}
	runCtx, cancel := context.WithTimeout(ctx, discoverModelsTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, saved.Command, "app-server")
	cmd.Env = discoverEnv(saved)
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	// An npm launcher can leave app-server holding the other ends of both
	// pipes. Unblock I/O on cancellation even if the launcher exits first.
	cmd.Cancel = func() error {
		_ = stdin.Close()
		_ = stdout.Close()
		return cmd.Process.Kill()
	}
	if err := cmd.Start(); err != nil {
		if runCtx.Err() != nil {
			return nil, runCtx.Err()
		}
		return nil, errors.New("无法启动 Codex 获取模型")
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	enc := json.NewEncoder(stdin)
	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 8<<10), 2<<20)
	call := func(id int, method string, params, result any) error {
		if err := enc.Encode(map[string]any{"id": id, "method": method, "params": params}); err != nil {
			return errors.New("无法向 Codex 发送请求")
		}
		for scanner.Scan() {
			var frame struct {
				ID, Result, Error json.RawMessage
				Method            string
			}
			if json.Unmarshal(scanner.Bytes(), &frame) != nil || frame.Method != "" || string(frame.ID) != strconv.Itoa(id) {
				continue
			}
			// Server error messages can contain account details.
			if len(frame.Error) != 0 && string(frame.Error) != "null" {
				if method == "initialize" {
					return errors.New("Codex 初始化失败")
				}
				return errors.New("Codex 无法提供模型列表")
			}
			if string(frame.Result) == "null" || json.Unmarshal(frame.Result, result) != nil {
				return errors.New("Codex 返回了无效响应")
			}
			return nil
		}
		if err := runCtx.Err(); err != nil {
			return err
		}
		return errors.New("Codex 未返回模型列表")
	}
	params := map[string]any{"clientInfo": map[string]string{"name": "alva", "version": "1.0.0"}}
	if err := call(1, "initialize", params, &struct{}{}); err != nil {
		return nil, err
	}
	if err := enc.Encode(map[string]any{"method": "initialized", "params": struct{}{}}); err != nil {
		return nil, errors.New("Codex 初始化失败")
	}
	params = map[string]any{"limit": maxDiscoveredModels, "includeHidden": false}
	var models []string
	seen := map[string]bool{}
	for id := 2; ; id++ {
		var page codexModelPage
		if err := call(id, "model/list", params, &page); err != nil {
			return nil, err
		}
		if page.Data == nil && page.Models == nil {
			return nil, errors.New("Codex 返回了无效模型列表")
		}
		models = page.appendModels(models)
		cursor := page.NextCursor
		if cursor == "" || len(models) == maxDiscoveredModels {
			return models, nil
		}
		if seen[cursor] || len(seen) >= maxDiscoveredModels || len(cursor) > 4096 {
			return nil, errors.New("Codex 模型列表分页异常")
		}
		seen[cursor] = true
		params["cursor"] = cursor
	}
}

func discoverACPModels(ctx context.Context, saved hub.LocalEngine) ([]string, error) {
	runCtx, cancel := context.WithTimeout(ctx, discoverModelsTimeout)
	defer cancel()
	cmd := exec.CommandContext(runCtx, saved.Command)
	cmd.Env = discoverEnv(saved)
	cmd.WaitDelay = time.Second
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	defer func() {
		_ = stdin.Close()
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	}()
	cwd, _ := os.UserHomeDir()
	if !filepath.IsAbs(cwd) {
		cwd = os.TempDir()
	}
	enc := json.NewEncoder(stdin)
	_ = enc.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      1,
		"method":  "initialize",
		"params": map[string]any{
			"protocolVersion": 1,
			"clientInfo":      map[string]any{"name": "alva", "version": "1.0.0"},
		},
	})
	_ = enc.Encode(map[string]any{
		"jsonrpc": "2.0",
		"id":      2,
		"method":  "session/new",
		"params":  map[string]any{"cwd": cwd, "mcpServers": []any{}},
	})

	scanner := bufio.NewScanner(stdout)
	scanner.Buffer(make([]byte, 8<<10), 2<<20)
	for scanner.Scan() {
		var frame struct {
			ID     json.RawMessage `json:"id"`
			Result json.RawMessage `json:"result"`
		}
		if json.Unmarshal(scanner.Bytes(), &frame) != nil {
			continue
		}
		if strings.TrimSpace(string(frame.ID)) != "2" {
			continue
		}
		return parseACPModelOptions(frame.Result), nil
	}
	return nil, errors.New(hub.LocalEngineName(saved.Vendor) + " 未返回模型列表")
}

func discoverPiModels(ctx context.Context, saved hub.LocalEngine) ([]string, error) {
	home, _ := os.UserHomeDir()
	out := runBounded(ctx, discoverModelsTimeout, saved.Command, []string{"--list-models"}, discoverEnv(saved), home, 256<<10)
	if len(out) == 0 {
		return nil, errors.New("Pi 未返回模型列表")
	}
	return parsePiModelTable(string(out)), nil
}

func discoverAgyModels(ctx context.Context, saved hub.LocalEngine) ([]string, error) {
	home, _ := os.UserHomeDir()
	out := runBounded(ctx, discoverModelsTimeout, saved.Command, []string{"models"}, discoverEnv(saved), home, 256<<10)
	if len(out) == 0 {
		return nil, errors.New("Antigravity 未返回模型列表")
	}
	return parseAgyModelLines(string(out)), nil
}

type codexModel struct {
	ID, Model string
	Hidden    bool
}

type codexModelPage struct {
	Data, Models []codexModel
	NextCursor   string
}

func (page codexModelPage) appendModels(ids []string) []string {
	for _, entry := range append(page.Data, page.Models...) {
		if entry.Hidden {
			continue
		}
		// Codex accepts the model slug. The preset ID can differ.
		id := strings.TrimSpace(entry.Model)
		if id == "" {
			id = strings.TrimSpace(entry.ID)
		}
		if id != "" {
			ids = append(ids, id)
		}
	}
	return sanitizeDiscoveredModels(ids)
}

func parseACPModelOptions(raw json.RawMessage) []string {
	var body struct {
		ConfigOptions []struct {
			ID      string `json:"id"`
			Options []struct {
				Value string `json:"value"`
			} `json:"options"`
		} `json:"configOptions"`
		Models struct {
			AvailableModels []struct {
				ModelID string `json:"modelId"`
			} `json:"availableModels"`
		} `json:"models"`
	}
	if json.Unmarshal(raw, &body) != nil {
		return nil
	}
	var ids []string
	for _, opt := range body.ConfigOptions {
		if opt.ID == "model" {
			for _, choice := range opt.Options {
				if v := strings.TrimSpace(choice.Value); v != "" && v != "default" {
					ids = append(ids, v)
				}
			}
		}
	}
	for _, m := range body.Models.AvailableModels {
		if v := strings.TrimSpace(m.ModelID); v != "" && v != "default" {
			ids = append(ids, v)
		}
	}
	return sanitizeDiscoveredModels(ids)
}

func parsePiModelTable(text string) []string {
	var ids []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "─") {
			continue
		}
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		provider, model := strings.TrimSpace(fields[0]), strings.TrimSpace(fields[1])
		if strings.EqualFold(provider, "provider") || strings.EqualFold(model, "model") {
			continue
		}
		if strings.Contains(model, "/") {
			ids = append(ids, model)
		} else {
			ids = append(ids, provider+"/"+model)
		}
	}
	return sanitizeDiscoveredModels(ids)
}

func parseAgyModelLines(text string) []string {
	var ids []string
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "-") || strings.HasPrefix(line, "─") || strings.HasPrefix(line, "Available") || strings.HasPrefix(line, "MODEL") {
			continue
		}
		line = strings.TrimLeft(line, "*• ")
		fields := strings.Fields(line)
		if len(fields) == 0 {
			continue
		}
		id := strings.TrimSpace(fields[0])
		if strings.ContainsAny(id, ":/") || strings.Contains(id, "-") {
			ids = append(ids, id)
		}
	}
	return sanitizeDiscoveredModels(ids)
}

func sanitizeDiscoveredModels(models []string) []string {
	out := make([]string, 0, len(models))
	seen := make(map[string]bool, len(models))
	for _, raw := range models {
		id := strings.TrimSpace(raw)
		if id == "" || id == "engine-default" || len(id) > 256 || !utf8.ValidString(id) || strings.ContainsAny(id, "\x00\r\n") || seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) >= maxDiscoveredModels {
			break
		}
	}
	return out
}
