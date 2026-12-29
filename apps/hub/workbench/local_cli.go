package workbench

import (
	"errors"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CLILaunch contains only launch metadata. The CLI process owns its
// account, credentials, model selection and session files. GUI model
// choices apply only to Hub requests, never to interactive CLI launches.
type CLILaunch struct {
	Resume                         bool
	SessionID                      string
	Vendor                         string
	Model                          string // optional explicit model ID chosen at launch time
	Command, Path, ConfigDirectory string
	Sandbox, Approval              string
}

func (cfg CLILaunch) Title() string {
	switch cfg.Vendor {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "pi":
		return "Pi"
	case "antigravity-cli":
		return "Antigravity CLI"
	}
	return ""
}

type cliInvocation struct {
	Args, Env []string
}

// hc send enters one line through a real interactive terminal. Reject editing
// keys and quote every non-literal word, including a selected binary path.
var shellLiteral = regexp.MustCompile(`^[a-zA-Z0-9_./:-]+$`)

func (cmd *cliInvocation) line() (string, error) {
	words := make([]string, len(cmd.Args))
	for i, word := range cmd.Args {
		if !utf8.ValidString(word) || strings.IndexFunc(word, unicode.IsControl) >= 0 {
			return "", errors.New("CLI 启动参数包含无效字符")
		}
		if !shellLiteral.MatchString(word) {
			word = "'" + strings.ReplaceAll(word, "'", `'\''`) + "'"
		}
		words[i] = word
	}
	return strings.Join(words, " "), nil
}

func (cfg CLILaunch) command() (*cliInvocation, error) {
	if cfg.Title() == "" || cfg.Vendor != "codex" && (cfg.Sandbox != "" || cfg.Approval != "") {
		return nil, errors.New("无可用的本机交互式 CLI")
	}
	args, err := cfg.arguments()
	if err != nil {
		return nil, err
	}
	if cfg.Path == "" {
		cfg.Path = strings.Join(localDirectories(), string(os.PathListSeparator))
	}
	if cfg.Path == "" {
		return nil, errors.New("CLI 的 PATH 不能为空")
	}
	for _, path := range filepath.SplitList(cfg.Path) {
		if !filepath.IsAbs(path) || strings.ContainsAny(path, "\x00\r\n") {
			return nil, errors.New("CLI 的 PATH 必须由绝对目录组成")
		}
	}
	// Let the shell report missing executables. Never substitute a different
	// installation if the user selected an absolute path.
	if cfg.Command == "" {
		switch cfg.Vendor {
		case "codex":
			cfg.Command = "codex"
		case "antigravity-cli":
			cfg.Command = "agy"
		default:
			return nil, errors.New("请指定本机 CLI 的路径")
		}
	} else if !filepath.IsAbs(cfg.Command) || strings.IndexFunc(cfg.Command, unicode.IsControl) >= 0 {
		return nil, errors.New("CLI 命令必须是绝对路径")
	}
	if cfg.Vendor == "codex" && cfg.ConfigDirectory == "" {
		cfg.ConfigDirectory = os.Getenv("CODEX_HOME")
	}
	if cfg.ConfigDirectory != "" && (!filepath.IsAbs(cfg.ConfigDirectory) || strings.ContainsAny(cfg.ConfigDirectory, "\x00\r\n")) {
		return nil, errors.New("CLI 配置目录必须是绝对路径")
	}
	cmd := &cliInvocation{Args: append([]string{cfg.Command}, args...)}
	// Keep the user's login and toolchain intact without forwarding API keys,
	// server credentials or any Codex thread identifiers from the parent app.
	cmd.Env = []string{"PATH=" + cfg.Path, "TERM=xterm-256color", "COLORTERM=truecolor"}
	if cfg.ConfigDirectory != "" {
		switch cfg.Vendor {
		case "codex":
			cmd.Env = append(cmd.Env, "CODEX_HOME="+cfg.ConfigDirectory)
		case "pi":
			cmd.Env = append(cmd.Env, "PI_CODING_AGENT_DIR="+cfg.ConfigDirectory)
		case "claude", "antigravity-cli":
			// These CLI logins are tied to native HOME. In particular setting
			// CLAUDE_CONFIG_DIR changes the keychain entry even for ~/.claude.
			home, err := os.UserHomeDir()
			profile := ".claude"
			if cfg.Vendor == "antigravity-cli" {
				profile = ".gemini/antigravity-cli"
			}
			if err != nil || filepath.Clean(cfg.ConfigDirectory) != filepath.Join(home, profile) {
				return nil, errors.New("所选 CLI 账号目录与当前用户不匹配")
			}
		}
	}
	if cfg.Vendor == "antigravity-cli" {
		cmd.Env = append(cmd.Env, "AGY_CLI_DISABLE_AUTO_UPDATE=1")
	}
	for _, name := range cliEnvironment {
		if value, ok := os.LookupEnv(name); ok {
			cmd.Env = append(cmd.Env, name+"="+value)
		}
	}
	return cmd, nil
}

func (cfg CLILaunch) arguments() ([]string, error) {
	var args []string
	if cfg.Vendor == "antigravity-cli" {
		args = append(args, "--settings", `{"useG1Credits":false}`, "--sandbox")
	}
	if cfg.Model != "" {
		if len(cfg.Model) > 256 || !utf8.ValidString(cfg.Model) || strings.ContainsAny(cfg.Model, " \t\r\n\x00") {
			return nil, errors.New("CLI 模型名称无效")
		}
		switch cfg.Vendor {
		case "codex", "claude", "pi":
			args = append(args, "--model", cfg.Model)
		}
	}
	if cfg.Sandbox != "" {
		sandbox := map[string]string{"readOnly": "read-only", "workspaceWrite": "workspace-write"}[cfg.Sandbox]
		if sandbox == "" {
			return nil, errors.New("Codex 沙箱设置无效")
		}
		args = append(args, "--sandbox", sandbox)
	}
	if cfg.Approval != "" {
		approval := map[string]string{"onRequest": "on-request", "unlessTrusted": "untrusted", "never": "never"}[cfg.Approval]
		if approval == "" {
			return nil, errors.New("Codex 审批设置无效")
		}
		args = append(args, "--ask-for-approval", approval)
	}
	if cfg.Resume {
		if cfg.SessionID != "" && !ValidSessionID(cfg.SessionID) {
			return nil, errors.New("无效的会话 ID")
		}
		switch cfg.Vendor {
		case "codex":
			args = append(args, "resume")
		case "claude":
			args = append(args, "--resume")
		case "pi":
			if cfg.SessionID != "" {
				return nil, errors.New("请用 Pi 选择会话")
			}
			args = append(args, "--resume")
		case "antigravity-cli":
			if cfg.SessionID == "" {
				return nil, errors.New("需要会话 ID")
			}
			args = append(args, "--conversation")
		default:
			return nil, errors.New("不支持恢复")
		}
		if cfg.SessionID != "" {
			args = append(args, cfg.SessionID)
		}
	}
	return args, nil
}

var sessionUUID = regexp.MustCompile("(?i)^[a-f0-9]{8}(-[a-f0-9]{4}){3}-[a-f0-9]{12}$")

func ValidSessionID(id string) bool { return sessionUUID.MatchString(id) }

var cliEnvironment = []string{
	"HOME", "USER", "LOGNAME", "SHELL", "TMPDIR", "LANG", "LC_ALL", "LC_CTYPE", "TZ",
	"XDG_CONFIG_HOME", "XDG_CACHE_HOME", "XDG_DATA_HOME", "XDG_RUNTIME_DIR",
	"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "NO_PROXY", "http_proxy", "https_proxy", "all_proxy", "no_proxy",
	"SSL_CERT_FILE", "SSL_CERT_DIR", "SSH_AUTH_SOCK",
}
