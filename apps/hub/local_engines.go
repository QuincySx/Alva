// INPUT: context and pure values for user-enabled local Agent CLI executables
// OUTPUT: LocalEngine, LocalEngines, LocalEngineCandidate, ErrLocalEnginesConflict, the per-vendor LocalEngineDisclosure and the application-scoped LocalEnginesStore port
// POS: [L7 Hub product] One local-engine enablement policy independent of detection, SQLite, adapters and UI; stores paths, never credentials
package hub

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

var ErrLocalEnginesConflict = errors.New("local engine settings changed; reload before saving")

// MaxLocalEngines bounds the enabled set to the three supported vendors.
const MaxLocalEngines = 3

// LocalEngine is one locally installed Agent CLI the user explicitly chose to
// use with its own local account. It records where the executable is and the
// PATH it needs to run; the CLI alone reads ConfigDirectory. No credential,
// login or session value is ever stored here.
type LocalEngine struct {
	Vendor  string `json:"vendor"`
	Command string `json:"command"`
	// Version is the display line `--version` printed when the user enabled it.
	Version string `json:"version,omitempty"`
	// Path is the PATH (absolute directories) the CLI process runs with.
	Path string `json:"path"`
	// ConfigDirectory is the CLI's own configuration directory: Codex CODEX_HOME,
	// Pi PI_CODING_AGENT_DIR, and for Claude the default ~/.claude it resolves
	// itself under the native HOME (no CLAUDE_CONFIG_DIR is set). Only the CLI
	// reads it; Alva checks that it exists.
	ConfigDirectory     string `json:"config_directory,omitempty"`
	Transport           string `json:"transport"`
	CodexSandbox        string `json:"codex_sandbox,omitempty"`
	CodexApprovalPolicy string `json:"codex_approval_policy,omitempty"`
	EnabledAt           int64  `json:"enabled_at"`
}

// LocalEngines is the committed application-level set with a positive CAS revision.
type LocalEngines struct {
	Revision uint64        `json:"revision"`
	Engines  []LocalEngine `json:"engines"`
}

// LocalEngineCandidate is one detection result: an executable location and the
// `--version` line it printed under Path. Problem explains why it is unusable.
type LocalEngineCandidate struct {
	Vendor          string `json:"vendor"`
	Name            string `json:"name"`
	Command         string `json:"command,omitempty"`
	Version         string `json:"version,omitempty"`
	Path            string `json:"path,omitempty"`
	ConfigDirectory string `json:"config_directory,omitempty"`
	Problem         string `json:"problem,omitempty"`
}

// Usable reports whether the candidate ran `--version` successfully.
func (c LocalEngineCandidate) Usable() bool {
	return c.Problem == "" && c.Command != "" && c.Version != "" && c.Path != ""
}

// LocalEnginesStore is an optional application configuration port beside
// ConnectionsStore; it never widens the six-method ExecutionStore.
type LocalEnginesStore interface {
	LocalEngines(context.Context) (LocalEngines, error)
	SaveLocalEngines(context.Context, uint64, []LocalEngine) (LocalEngines, error)
}

// LocalEngineVendors is the display order of supported local Agent CLIs.
var LocalEngineVendors = []string{"codex", "claude", "pi"}

// LocalEngineName is the product display name of a supported vendor.
func LocalEngineName(vendor string) string {
	switch vendor {
	case "codex":
		return "Codex"
	case "claude":
		return "Claude Code"
	case "pi":
		return "Pi"
	}
	return vendor
}

func localText(value string, max int, required bool) bool {
	if value == "" {
		return !required
	}
	return len(value) <= max && utf8.ValidString(value) && !strings.ContainsAny(value, "\x00\r\n")
}

func localAbsolute(value string) bool {
	return localText(value, 4096, true) && filepath.IsAbs(value)
}

// ValidLocalPath accepts a non-empty list of absolute directories.
func ValidLocalPath(path string) bool {
	if !localText(path, 32<<10, true) {
		return false
	}
	for _, directory := range filepath.SplitList(path) {
		if !filepath.IsAbs(directory) {
			return false
		}
	}
	return true
}

func (e LocalEngine) Validate() error {
	if e.Vendor != "codex" && e.Vendor != "claude" && e.Vendor != "pi" {
		return errors.New("unsupported local engine vendor")
	}
	if !localAbsolute(e.Command) {
		return errors.New("local engine requires an absolute executable")
	}
	if !ValidLocalPath(e.Path) {
		return errors.New("local engine PATH must contain explicit absolute directories")
	}
	if e.ConfigDirectory != "" && !localAbsolute(e.ConfigDirectory) {
		return errors.New("local engine configuration directory must be absolute")
	}
	if !localText(e.Version, 512, false) || e.EnabledAt < 0 {
		return errors.New("invalid local engine display facts")
	}
	switch e.Vendor {
	case "codex":
		if e.Transport != "app-server" && e.Transport != "exec" {
			return errors.New("Codex transport must be app-server or exec")
		}
		if e.Transport == "exec" {
			if e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
				return errors.New("Codex native policy requires app-server transport")
			}
		} else if (e.CodexSandbox != "readOnly" && e.CodexSandbox != "workspaceWrite") || (e.CodexApprovalPolicy != "onRequest" && e.CodexApprovalPolicy != "unlessTrusted" && e.CodexApprovalPolicy != "never") {
			return errors.New("invalid Codex native policy")
		}
	case "claude":
		if e.Transport != "stream-json" && e.Transport != "exec" || e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
			return errors.New("Claude transport must be stream-json or exec")
		}
	case "pi":
		if e.Transport != "rpc" && e.Transport != "exec" || e.CodexSandbox != "" || e.CodexApprovalPolicy != "" {
			return errors.New("Pi transport must be rpc or exec")
		}
	}
	return nil
}

func (l LocalEngines) Validate() error {
	if l.Revision == 0 || l.Revision > math.MaxInt64 {
		return errors.New("local engine settings revision required")
	}
	if len(l.Engines) > MaxLocalEngines {
		return errors.New("at most three local engines")
	}
	seen := make(map[string]bool, len(l.Engines))
	for _, engine := range l.Engines {
		if err := engine.Validate(); err != nil {
			return err
		}
		if seen[engine.Vendor] {
			return errors.New("local engine vendors must be unique")
		}
		seen[engine.Vendor] = true
	}
	return nil
}

// Find returns the enabled engine of vendor.
func (l LocalEngines) Find(vendor string) (LocalEngine, bool) {
	for _, engine := range l.Engines {
		if engine.Vendor == vendor {
			return engine, true
		}
	}
	return LocalEngine{}, false
}

func (l LocalEngines) Clone() LocalEngines {
	l.Engines = append([]LocalEngine(nil), l.Engines...)
	return l
}

// LocalEngineDisclosure is the truthful part of the "使用本机账号" confirmation:
// which account the CLI uses and how its actions reach approval. It lives
// beside DefaultLocalEngine because both describe exactly what bootstrap
// starts for that vendor; the UI only renders the lines.
func LocalEngineDisclosure(candidate LocalEngineCandidate) []string {
	name, directory := LocalEngineName(candidate.Vendor), candidate.ConfigDirectory
	switch candidate.Vendor {
	case "claude":
		// Native HOME without CLAUDE_CONFIG_DIR; stream-json with
		// --permission-mode manual --permission-prompt-tool stdio --safe-mode.
		return []string{
			"账号：" + name + " 以你的用户目录运行，使用与终端里相同的登录和设置（含 " + directory + "），会话记录也由它保存在那里。这些只由 " + name + " 自己读写，Alva 不读取、不保存其中的登录信息。",
			"审批：你在 " + name + " 设置里的允许/拒绝规则先生效，其余需要确认的操作会在 Alva 弹出审批卡。",
			"以安全模式启动：不加载你的 CLAUDE.md、Skills、已安装的插件、hooks、MCP 服务器和自定义命令；组织管理的策略仍然生效。",
		}
	case "pi":
		// PI_CODING_AGENT_DIR with the private HOME and explicit PATH only; rpc
		// with the bundled approval extension and every other discovery off.
		return []string{
			"账号：使用本机 " + name + " 的登录与模型设置（" + directory + "）。该目录只由 " + name + " 自己读取，Alva 不读取、不保存其中的登录信息；终端里设置的 API Key 环境变量不会带入。",
			"审批：" + name + " 每次运行 bash、编辑或写文件都会在 Alva 弹出审批卡；读取和搜索直接执行。",
			"不加载 " + name + " 的扩展、MCP、Skills、提示模板和项目上下文文件。",
		}
	}
	lines := []string{"账号：使用本机 " + name + " 的登录（" + directory + "）。该目录只由 " + name + " 自己读取，Alva 不读取、不保存其中的登录信息。"}
	if engine, err := DefaultLocalEngine(candidate, 0); err == nil && engine.CodexSandbox == "workspaceWrite" && engine.CodexApprovalPolicy == "onRequest" {
		lines = append(lines, "默认策略：只有工作区可写、网络关闭；需要更多权限时 "+name+" 会先请你批准。")
	}
	return lines
}

// DefaultLocalEngine turns a usable detection into the enablement record with
// each vendor's default transport and, for Codex, the same native defaults as
// the --codex-sandbox/--codex-approval-policy flags.
func DefaultLocalEngine(candidate LocalEngineCandidate, enabledAt int64) (LocalEngine, error) {
	if !candidate.Usable() {
		return LocalEngine{}, errors.New("local engine was not detected as runnable")
	}
	engine := LocalEngine{Vendor: candidate.Vendor, Command: candidate.Command, Version: candidate.Version, Path: candidate.Path, ConfigDirectory: candidate.ConfigDirectory, EnabledAt: enabledAt}
	switch candidate.Vendor {
	case "codex":
		engine.Transport, engine.CodexSandbox, engine.CodexApprovalPolicy = "app-server", "workspaceWrite", "onRequest"
	case "claude":
		engine.Transport = "stream-json"
	case "pi":
		engine.Transport = "rpc"
	}
	if utf8.RuneCountInString(engine.Version) > 120 {
		engine.Version = string([]rune(engine.Version)[:120])
	}
	return engine, engine.Validate()
}
