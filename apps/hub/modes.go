package hub

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// Built-in official ModeProfile IDs. Built-in modes use the exact same
// ModeProfile contract as user-created and third-party plugin modes.
const (
	ModeIDAssistant  = "assistant"
	ModeIDCoding     = "coding"
	ModeIDTeam       = "team"
	ModeIDAutomation = "automation"
)

// Supported sidebar layouts that a ModeProfile can request from the host shell.
const (
	ModeSidebarSimple     = "simple"
	ModeSidebarWorktree   = "worktree"
	ModeSidebarTeam       = "team"
	ModeSidebarAutomation = "automation"
)

// Supported memory isolation scopes for a ModeProfile.
const (
	ModeMemoryScopeNone    = "none"
	ModeMemoryScopeProject = "project"
	ModeMemoryScopeUser    = "user"
	ModeMemoryScopeGroup   = "group-isolated"
)

// Coarse capability pack identifiers so users compose modes in 3 clicks
// instead of wiring dozens of low-level tool flags.
const (
	CapabilityPackWeb             = "web"
	CapabilityPackFilesReadOnly   = "files-readonly"
	CapabilityPackCoding          = "coding"
	CapabilityPackGitReadOnly     = "git-readonly"
	CapabilityPackMemory          = "memory"
	CapabilityPackBrowser         = "browser"
	CapabilityPackPlanning        = "planning"
	CapabilityPackInteraction     = "interaction"
	CapabilityPackTeamCollab      = "team-collab"
	CapabilityPackAutomationProbe = "automation-probe"
)

// ModeUIProfile declares how the host shell arranges native slots for a mode.
// Modes can only compose host-owned slots and panels; they never replace the
// host layout tree or per-row task list renderer.
type ModeUIProfile struct {
	Sidebar          string   `json:"sidebar"`
	RightPanels      []string `json:"rightPanels,omitempty"`
	ComposerControls []string `json:"composer,omitempty"`
	ShowStatusBar    bool     `json:"showStatusBar"`
	ShowKanbanToggle bool     `json:"showKanbanToggle,omitempty"`
	DefaultRightOpen bool     `json:"defaultRightOpen,omitempty"`
	StarterPrompts   []string `json:"starterPrompts,omitempty"`
}

// ModeAIProfile declares the exact AI capability allowlist for a mode.
// Switching modes atomically prunes tools, skills, memory scope, and prompt
// fragments so prompts only promise actually mounted capabilities.
type ModeAIProfile struct {
	CapabilityPacks []string `json:"capabilityPacks,omitempty"`
	Skills          []string `json:"skills,omitempty"`
	IsolatePlugins  bool     `json:"isolatePlugins,omitempty"`
	AllowedMCP      []string `json:"allowedMcp,omitempty"`
	AllowedAEP      []string `json:"allowedAep,omitempty"`
	MemoryScope     string   `json:"memoryScope"`
	PromptFragments []string `json:"promptFragments,omitempty"`
	ToolSearchOnly  bool     `json:"toolSearchOnly,omitempty"`
	DefaultModel    string   `json:"defaultModel,omitempty"`
	DraftOnlySend   bool     `json:"draftOnlySend,omitempty"`
}

// ModeProfile is the open, declarative mode.json contract shared identically by
// built-in modes, user-composed modes, and third-party plugin modes.
type ModeProfile struct {
	SchemaVersion int           `json:"schemaVersion"`
	ID            string        `json:"id"`
	Name          string        `json:"name"`
	ShortName     string        `json:"shortName,omitempty"`
	Icon          string        `json:"icon,omitempty"`
	Builtin       bool          `json:"builtin,omitempty"`
	PluginID      string        `json:"pluginId,omitempty"`
	Hidden        bool          `json:"hidden,omitempty"`
	Order         int           `json:"order,omitempty"`
	UI            ModeUIProfile `json:"ui"`
	AI            ModeAIProfile `json:"ai"`
}

// Validate checks ModeProfile schema invariants.
func (m ModeProfile) Validate() error {
	id := strings.TrimSpace(m.ID)
	if id == "" {
		return errors.New("mode id is required")
	}
	for _, r := range id {
		if !((r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '-' || r == '_') {
			return fmt.Errorf("mode id %q must use lowercase a-z, 0-9, '-' or '_'", id)
		}
	}
	if strings.TrimSpace(m.Name) == "" {
		return errors.New("mode name is required")
	}
	switch m.UI.Sidebar {
	case ModeSidebarSimple, ModeSidebarWorktree, ModeSidebarTeam, ModeSidebarAutomation:
	default:
		return fmt.Errorf("unsupported mode sidebar layout %q", m.UI.Sidebar)
	}
	switch m.AI.MemoryScope {
	case "", ModeMemoryScopeNone, ModeMemoryScopeProject, ModeMemoryScopeUser, ModeMemoryScopeGroup:
	default:
		return fmt.Errorf("unsupported memory scope %q", m.AI.MemoryScope)
	}
	return nil
}

// DisplayShortName returns the compact label for the top segmented mode bar.
func (m ModeProfile) DisplayShortName() string {
	if s := strings.TrimSpace(m.ShortName); s != "" {
		return s
	}
	return strings.TrimSpace(m.Name)
}

// Clone returns a deep copy of the ModeProfile.
func (m ModeProfile) Clone() ModeProfile {
	out := m
	out.UI.RightPanels = append([]string(nil), m.UI.RightPanels...)
	out.UI.ComposerControls = append([]string(nil), m.UI.ComposerControls...)
	out.UI.StarterPrompts = append([]string(nil), m.UI.StarterPrompts...)
	out.AI.CapabilityPacks = append([]string(nil), m.AI.CapabilityPacks...)
	out.AI.Skills = append([]string(nil), m.AI.Skills...)
	out.AI.AllowedMCP = append([]string(nil), m.AI.AllowedMCP...)
	out.AI.AllowedAEP = append([]string(nil), m.AI.AllowedAEP...)
	out.AI.PromptFragments = append([]string(nil), m.AI.PromptFragments...)
	return out
}

// DecodeModeProfileJSON parses and validates a declarative mode.json file.
func DecodeModeProfileJSON(raw []byte) (ModeProfile, error) {
	var profile ModeProfile
	if err := json.Unmarshal(raw, &profile); err != nil {
		return ModeProfile{}, err
	}
	if profile.SchemaVersion == 0 {
		profile.SchemaVersion = 1
	}
	if profile.AI.MemoryScope == "" {
		profile.AI.MemoryScope = ModeMemoryScopeProject
	}
	if err := profile.Validate(); err != nil {
		return ModeProfile{}, err
	}
	return profile, nil
}

// BuiltinModeProfiles returns the 4 official preinstalled ModeProfile manifests.
// They follow the exact same contract as user-created and plugin-provided modes.
func BuiltinModeProfiles() []ModeProfile {
	return []ModeProfile{
		{
			SchemaVersion: 1,
			ID:            ModeIDCoding,
			Name:          "编码工作台",
			ShortName:     "编码",
			Icon:          "terminal",
			Builtin:       true,
			Order:         1,
			UI: ModeUIProfile{
				Sidebar:          ModeSidebarWorktree,
				RightPanels:      []string{"project-files", "git-diff", "cli-history", "checks"},
				ComposerControls: []string{"files", "permission", "translate", "sparkle"},
				ShowStatusBar:    true,
				ShowKanbanToggle: true,
				DefaultRightOpen: false,
				StarterPrompts: []string{
					"检查当前分支改动并运行相关测试",
					"梳理仓库架构与关键调用链",
					"排查最近一次失败构建的根因",
				},
			},
			AI: ModeAIProfile{
				CapabilityPacks: []string{
					CapabilityPackCoding,
					CapabilityPackGitReadOnly,
					CapabilityPackPlanning,
					CapabilityPackInteraction,
				},
				MemoryScope:    ModeMemoryScopeProject,
				ToolSearchOnly: true,
			},
		},
		{
			SchemaVersion: 1,
			ID:            ModeIDAssistant,
			Name:          "极简助理",
			ShortName:     "助理",
			Icon:          "sparkles",
			Builtin:       true,
			Order:         2,
			UI: ModeUIProfile{
				Sidebar:          ModeSidebarSimple,
				RightPanels:      []string{"web-reader", "html-preview", "side-chat"},
				ComposerControls: []string{"files", "permission", "tools-popover", "translate", "sparkle"},
				ShowStatusBar:    true,
				DefaultRightOpen: false,
				StarterPrompts: []string{
					"帮我整理一份文档要点与行动清单",
					"联网检索并对比几个技术方案",
					"把这段草稿润色成清晰汇报",
				},
			},
			AI: ModeAIProfile{
				CapabilityPacks: []string{
					CapabilityPackWeb,
					CapabilityPackFilesReadOnly,
					CapabilityPackMemory,
					CapabilityPackInteraction,
				},
				MemoryScope:    ModeMemoryScopeUser,
				ToolSearchOnly: true,
			},
		},
		{
			SchemaVersion: 1,
			ID:            ModeIDTeam,
			Name:          "Bot 团队",
			ShortName:     "团队",
			Icon:          "users-round",
			Builtin:       true,
			Order:         3,
			UI: ModeUIProfile{
				Sidebar:          ModeSidebarTeam,
				RightPanels:      []string{"group-detail", "group-todos", "github-pr"},
				ComposerControls: []string{"files", "permission", "translate", "sparkle"},
				ShowStatusBar:    true,
				DefaultRightOpen: true,
				StarterPrompts: []string{
					"在项目群同步当前迭代进展与阻塞",
					"让评审伙伴核对当前 PR 的交付证据",
					"整理待办清单并分配给对应伙伴",
				},
			},
			AI: ModeAIProfile{
				CapabilityPacks: []string{
					CapabilityPackTeamCollab,
					CapabilityPackFilesReadOnly,
					CapabilityPackGitReadOnly,
					CapabilityPackInteraction,
				},
				MemoryScope:    ModeMemoryScopeGroup,
				ToolSearchOnly: true,
				DraftOnlySend:  true,
			},
		},
		{
			SchemaVersion: 1,
			ID:            ModeIDAutomation,
			Name:          "自动化值守",
			ShortName:     "值守",
			Icon:          "calendar",
			Builtin:       true,
			Order:         4,
			UI: ModeUIProfile{
				Sidebar:          ModeSidebarAutomation,
				RightPanels:      []string{"automation-runs", "checks"},
				ComposerControls: []string{"permission"},
				ShowStatusBar:    true,
				DefaultRightOpen: false,
				StarterPrompts: []string{
					"新建一个带前置无模型探针的定时巡检",
					"查看最近一次有变化的后台运行记录",
					"配置后台权限边界与每日预算上限",
				},
			},
			AI: ModeAIProfile{
				CapabilityPacks: []string{
					CapabilityPackAutomationProbe,
					CapabilityPackFilesReadOnly,
					CapabilityPackWeb,
					CapabilityPackInteraction,
				},
				MemoryScope:    ModeMemoryScopeNone,
				ToolSearchOnly: true,
			},
		},
	}
}

// ModeHandoffBrief represents a sanitized cross-mode handoff payload used to
// spin up a clean new session in another mode without mutating the original
// session's prefix cache or tool catalog.
type ModeHandoffBrief struct {
	SourceSessionID string   `json:"sourceSessionId"`
	SourceModeID    string   `json:"sourceModeId"`
	TargetModeID    string   `json:"targetModeId"`
	TargetWorkspace string   `json:"targetWorkspace,omitempty"`
	Title           string   `json:"title"`
	Summary         string   `json:"summary"`
	References      []string `json:"references,omitempty"`
}
