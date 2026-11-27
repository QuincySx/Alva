// INPUT: context and pure values for the application-level Git host access and per-Turn file savepoint choices
// OUTPUT: WorkspaceFeatures, GitAccess, GitCandidate, ErrWorkspaceFeaturesConflict, the WorkspaceFeaturesStore port and the truthful GitAccessDisclosure/TurnChangesDisclosure lines
// POS: [L7 Hub product] Settings counterpart of --git-executable/--git-host-approved and --turn-changes; stores one executable path and two choices, never credentials
package hub

import (
	"context"
	"errors"
	"math"
	"path/filepath"
	"strings"
)

var ErrWorkspaceFeaturesConflict = errors.New("Git and savepoint settings changed; reload before saving")

// WorkspaceFeatures are the application-level choices that otherwise need the
// launch flags --git-executable with --git-host-approved and --turn-changes.
// They are not session capabilities: AppSettings never stores host approval
// and is copied into session overrides, so these live in their own singleton.
type WorkspaceFeatures struct {
	Revision uint64 `json:"revision"`
	// Git is the user's confirmed Git host approval; an empty executable is off.
	Git GitAccess `json:"git"`
	// TurnChanges records bounded per-Turn file savepoints like --turn-changes.
	TurnChanges bool `json:"turn_changes"`
}

// GitAccess is one Git executable the user explicitly approved after the
// confirmation. It is a path and display facts only.
type GitAccess struct {
	Executable string `json:"executable,omitempty"`
	// Version is the `git --version` line shown when the user approved it.
	Version    string `json:"version,omitempty"`
	ApprovedAt int64  `json:"approved_at,omitempty"`
}

// Enabled reports whether the user approved a Git executable.
func (g GitAccess) Enabled() bool { return g.Executable != "" }

// GitCandidate is one Git detection result: an absolute executable and the
// `git --version` line it printed. Problem explains why nothing is usable;
// NeedsCommandLineTools means only the macOS /usr/bin/git shim exists while no
// developer tools are installed, so detection ran nothing.
type GitCandidate struct {
	Command               string `json:"command,omitempty"`
	Version               string `json:"version,omitempty"`
	Problem               string `json:"problem,omitempty"`
	NeedsCommandLineTools bool   `json:"needs_command_line_tools,omitempty"`
}

// Usable reports whether the candidate ran `git --version` successfully.
func (c GitCandidate) Usable() bool {
	return c.Problem == "" && !c.NeedsCommandLineTools && localAbsolute(c.Command) && c.Version != ""
}

// WorkspaceFeaturesStore is an optional application configuration port beside
// LocalEnginesStore; it never widens the six-method ExecutionStore.
type WorkspaceFeaturesStore interface {
	WorkspaceFeatures(context.Context) (WorkspaceFeatures, error)
	SaveWorkspaceFeatures(context.Context, uint64, WorkspaceFeatures) (WorkspaceFeatures, error)
}

func (g GitAccess) Validate() error {
	if g.Executable == "" {
		if g.Version != "" || g.ApprovedAt != 0 {
			return errors.New("disabled Git access keeps no executable facts")
		}
		return nil
	}
	if !localAbsolute(g.Executable) || filepath.Clean(g.Executable) != g.Executable {
		return errors.New("Git access requires an absolute executable")
	}
	if g.ApprovedAt <= 0 {
		return errors.New("Git access requires the user's confirmation")
	}
	if !localText(g.Version, 512, false) {
		return errors.New("invalid Git display facts")
	}
	return nil
}

func (w WorkspaceFeatures) Validate() error {
	if w.Revision == 0 || w.Revision > math.MaxInt64 {
		return errors.New("Git and savepoint settings revision required")
	}
	return w.Git.Validate()
}

// GitAccessFromCandidate turns a usable detection into the approval record.
func GitAccessFromCandidate(candidate GitCandidate, approvedAt int64) (GitAccess, error) {
	if !candidate.Usable() {
		return GitAccess{}, errors.New("Git was not detected as runnable")
	}
	access := GitAccess{Executable: filepath.Clean(candidate.Command), Version: strings.TrimSpace(candidate.Version), ApprovedAt: approvedAt}
	if len([]rune(access.Version)) > 120 {
		access.Version = string([]rune(access.Version)[:120])
	}
	return access, access.Validate()
}

// GitAccessDisclosure is the truthful body of the "启用 Git 访问" confirmation:
// it describes the Git access used by the desktop. It lives beside the policy
// so the UI only renders the lines.
func GitAccessDisclosure(candidate GitCandidate) []string {
	return []string{
		"可执行文件：" + candidate.Command + "（" + candidate.Version + "）",
		"用途：读取 Git 仓库与已有工作树的信息；在你选择隔离时为 Worker 新建 Alva 私有工作树和对应分支；比较改动，并在你确认采纳后把改动按原字节写回项目。",
		"每一次隔离、采纳和移除都需要你单独操作并确认；启用本身不会对任何仓库执行操作。",
		"Alva 不会自动提交、合并、推送或重置；不运行仓库的 hooks 和 clean/smudge 过滤器，不读取凭据，也不联网。",
		"「项目文件」、文件标签和「Git 改动」通过 Git 只读查看文件状态与差异。查询读取你的全局 Git 配置以应用忽略规则。",
		"开启改动保存点时，Git 仓库里的快照会写入 Alva 私有引用 refs/alva/turns 与对象，不改动分支、暂存区和 HEAD。",
	}
}

// TurnChangesDisclosure explains what a savepoint is, its bounds and where it
// lives (apps/hub/worktree TurnSnapshots and product.TurnChangesService).
func TurnChangesDisclosure(dataDirectory string) []string {
	location := "Alva 数据目录下的 turn-changes"
	if dataDirectory != "" {
		location = filepath.Join(dataDirectory, "turn-changes")
	}
	return []string{
		"发送被接受后、这一轮开始前记录工作区文件快照，结束后记录改动；可在消息上「查看改动」并撤销。",
		"有上限：每轮最多 4096 个文件、单个文件 20 MiB、合计 128 MiB，不支持符号链接；Git 仓库只记录未被忽略的文件，且需要 Git 访问。超出上限时这一轮照常运行，只是不记录保存点，并在这一轮上提示原因。",
		"保存位置：" + location + "（Git 仓库另写入私有引用）。保存点不会自动删除；累计达到 1024 个快照或 1 GiB 后不再记录新的保存点，发送不受影响。",
		"撤销前会核对文件：自那以后被改过就拒绝撤销。不会撤销对话记录、Git 提交或工作区之外的操作。",
	}
}
