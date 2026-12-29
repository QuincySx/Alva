package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/sdk/agent/core"
)

// ModeContextPlugin contributes the resolved ModeProfile capability summary
// and cache-stable MEMORY.md snapshot as a separate system prompt part.
type ModeContextPlugin struct {
	CapabilitySummary string
	MemorySnapshot    string
}

func (ModeContextPlugin) Name() string { return "hub-mode-context" }

func (p ModeContextPlugin) Register(_ context.Context, r *core.Registrar) error {
	var parts []string
	if s := strings.TrimSpace(p.CapabilitySummary); s != "" {
		parts = append(parts, s)
	}
	if m := strings.TrimSpace(p.MemorySnapshot); m != "" {
		parts = append(parts, m)
	}
	if len(parts) == 0 {
		return nil
	}
	return r.SystemPrompt(strings.Join(parts, "\n\n"))
}

// ApplyModePolicyToSettings projects a ModeResolvedPolicy onto a session's
// effective hub.Settings without ever granting capabilities the host disabled.
func ApplyModePolicyToSettings(settings hub.Settings, policy ModeResolvedPolicy) hub.Settings {
	out := settings
	if !policy.Tools.Shell.Enabled {
		out.Tools.Shell.Enabled = false
	}
	if !policy.Tools.Web.Enabled {
		out.Tools.Web.Enabled = false
	}
	if !policy.Tools.Planning {
		out.Tools.Planning = false
	}
	if !policy.Tools.Notebook {
		out.Tools.Notebook = false
	}
	if !policy.Tools.Interaction {
		out.Tools.Interaction = false
	}
	if !policy.Tools.Utility {
		out.Tools.Utility = false
	}
	if !policy.EnableSubagents {
		out.SubagentsEnabled = false
	}
	if !policy.EnableBrowser {
		out.Browser.Enabled = false
	}
	if !policy.EnableMemory {
		out.PersistentMemory = false
	}
	return out
}

// HasExplicitSessionMode reports whether sessionID has an explicit birth-mode
// binding stored in the service.
func (s *ModeService) HasExplicitSessionMode(sessionID string) bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	_, ok := s.sessionModes[strings.TrimSpace(sessionID)]
	return ok
}

// ModeResolvedPolicy is the concrete, deterministic AI capability projection
// derived from a ModeProfile. Prompts generated from this policy only promise
// capabilities that are actually mounted.
type ModeResolvedPolicy struct {
	ModeID            string
	Tools             hub.ToolSettings
	MemoryScope       string
	EnableMemory      bool
	EnableSubagents   bool
	EnableBrowser     bool
	EnableCoding      bool
	ReadOnlyFiles     bool
	DraftOnlySend     bool
	ToolSearchOnly    bool
	AllowedSkills     []string
	AllowedMCP        []string
	MountedPackNames  []string
	CapabilitySummary string
}

// ModeService owns the open ModeProfile registry (4 official built-in modes +
// user custom mode.json files + plugin-contributed modes), active mode
// selection, per-session birth-mode binding, and cross-mode handoff briefs.
type ModeService struct {
	mu           sync.RWMutex
	dir          string
	activeModeID string
	profiles     map[string]hub.ModeProfile
	builtins     map[string]hub.ModeProfile
	sessionModes map[string]string
}

// NewModeService creates a ModeService backed by an optional directory for
// persisting custom mode.json manifests and session mode bindings. Passing an
// empty dir runs purely in-memory (ideal for headless tests).
func NewModeService(dir string) (*ModeService, error) {
	s := &ModeService{
		dir:          strings.TrimSpace(dir),
		activeModeID: hub.ModeIDCoding,
		profiles:     make(map[string]hub.ModeProfile),
		builtins:     make(map[string]hub.ModeProfile),
		sessionModes: make(map[string]string),
	}
	for _, m := range hub.BuiltinModeProfiles() {
		s.builtins[m.ID] = m.Clone()
		s.profiles[m.ID] = m.Clone()
	}
	if s.dir != "" {
		if err := s.loadFromDisk(); err != nil {
			return nil, err
		}
	}
	return s, nil
}

type modeStateFile struct {
	ActiveModeID string            `json:"activeModeId,omitempty"`
	SessionModes map[string]string `json:"sessionModes,omitempty"`
}

func (s *ModeService) loadFromDisk() error {
	entries, err := os.ReadDir(s.dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".json") {
			continue
		}
		full := filepath.Join(s.dir, entry.Name())
		raw, err := os.ReadFile(full)
		if err != nil {
			return err
		}
		if entry.Name() == "_state.json" {
			var st modeStateFile
			if err := json.Unmarshal(raw, &st); err == nil {
				if st.ActiveModeID != "" {
					s.activeModeID = st.ActiveModeID
				}
				for sid, mid := range st.SessionModes {
					s.sessionModes[sid] = mid
				}
			}
			continue
		}
		profile, err := hub.DecodeModeProfileJSON(raw)
		if err != nil {
			continue
		}
		if _, isBuiltin := s.builtins[profile.ID]; isBuiltin {
			profile.Builtin = true
		}
		s.profiles[profile.ID] = profile
	}
	if _, ok := s.profiles[s.activeModeID]; !ok {
		s.activeModeID = hub.ModeIDCoding
	}
	return nil
}

func (s *ModeService) persistProfileLocked(profile hub.ModeProfile) error {
	if s.dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	raw, err := json.MarshalIndent(profile, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, profile.ID+".json"), raw, 0o600)
}

func (s *ModeService) persistStateLocked() error {
	if s.dir == "" {
		return nil
	}
	if err := os.MkdirAll(s.dir, 0o700); err != nil {
		return err
	}
	st := modeStateFile{
		ActiveModeID: s.activeModeID,
		SessionModes: s.sessionModes,
	}
	raw, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(s.dir, "_state.json"), raw, 0o600)
}

// ActiveMode returns the currently selected desktop/workspace mode.
func (s *ModeService) ActiveMode() hub.ModeProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if m, ok := s.profiles[s.activeModeID]; ok {
		return m.Clone()
	}
	return s.builtins[hub.ModeIDCoding].Clone()
}

// SetActiveMode switches the active UI/workspace mode without stopping any
// running background sessions.
func (s *ModeService) SetActiveMode(id string) (hub.ModeProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.profiles[strings.TrimSpace(id)]
	if !ok {
		return hub.ModeProfile{}, fmt.Errorf("mode %q not found", id)
	}
	if m.Hidden {
		m.Hidden = false
		s.profiles[m.ID] = m
		_ = s.persistProfileLocked(m)
	}
	s.activeModeID = m.ID
	if err := s.persistStateLocked(); err != nil {
		return hub.ModeProfile{}, err
	}
	return m.Clone(), nil
}

// List returns all registered ModeProfiles in stable order. When includeHidden
// is false, hidden modes are excluded (for the top segmented bar).
func (s *ModeService) List(includeHidden bool) []hub.ModeProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]hub.ModeProfile, 0, len(s.profiles))
	for _, m := range s.profiles {
		if !includeHidden && m.Hidden {
			continue
		}
		out = append(out, m.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			if out[i].Order == 0 {
				return false
			}
			if out[j].Order == 0 {
				return true
			}
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Get returns a copy of a single ModeProfile by ID.
func (s *ModeService) Get(id string) (hub.ModeProfile, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	m, ok := s.profiles[strings.TrimSpace(id)]
	if !ok {
		return hub.ModeProfile{}, false
	}
	return m.Clone(), true
}

// Save registers or updates a ModeProfile (user-created, plugin-provided, or
// customized built-in).
func (s *ModeService) Save(profile hub.ModeProfile) (hub.ModeProfile, error) {
	if profile.SchemaVersion == 0 {
		profile.SchemaVersion = 1
	}
	if profile.AI.MemoryScope == "" {
		profile.AI.MemoryScope = hub.ModeMemoryScopeProject
	}
	if err := profile.Validate(); err != nil {
		return hub.ModeProfile{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, isBuiltin := s.builtins[profile.ID]; isBuiltin {
		profile.Builtin = true
	}
	if profile.Order == 0 {
		profile.Order = len(s.profiles) + 1
	}
	clean := profile.Clone()
	s.profiles[clean.ID] = clean
	if err := s.persistProfileLocked(clean); err != nil {
		return hub.ModeProfile{}, err
	}
	return clean.Clone(), nil
}

// CloneFromTemplate creates a new user-owned mode based on an existing template
// (the 10-second 3-click custom mode flow).
func (s *ModeService) CloneFromTemplate(templateID, newID, newName string) (hub.ModeProfile, error) {
	s.mu.RLock()
	base, ok := s.profiles[strings.TrimSpace(templateID)]
	s.mu.RUnlock()
	if !ok {
		return hub.ModeProfile{}, fmt.Errorf("template mode %q not found", templateID)
	}
	cloned := base.Clone()
	cloned.ID = strings.TrimSpace(newID)
	cloned.Name = strings.TrimSpace(newName)
	cloned.ShortName = cloned.Name
	cloned.Builtin = false
	cloned.PluginID = ""
	cloned.Hidden = false
	cloned.Order = 0
	return s.Save(cloned)
}

// SetHidden hides or shows a mode in the top switcher bar. At least one mode
// must remain visible so the workspace always has a valid destination.
func (s *ModeService) SetHidden(id string, hidden bool) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	m, ok := s.profiles[strings.TrimSpace(id)]
	if !ok {
		return fmt.Errorf("mode %q not found", id)
	}
	if hidden {
		visibleOthers := 0
		for otherID, other := range s.profiles {
			if otherID != m.ID && !other.Hidden {
				visibleOthers++
			}
		}
		if visibleOthers == 0 {
			return errors.New("at least one mode must remain visible")
		}
	}
	m.Hidden = hidden
	s.profiles[m.ID] = m
	if hidden && s.activeModeID == m.ID {
		for _, cand := range s.listLocked(false) {
			s.activeModeID = cand.ID
			break
		}
		_ = s.persistStateLocked()
	}
	return s.persistProfileLocked(m)
}

func (s *ModeService) listLocked(includeHidden bool) []hub.ModeProfile {
	out := make([]hub.ModeProfile, 0, len(s.profiles))
	for _, m := range s.profiles {
		if !includeHidden && m.Hidden {
			continue
		}
		out = append(out, m.Clone())
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Order != out[j].Order {
			return out[i].Order < out[j].Order
		}
		return out[i].ID < out[j].ID
	})
	return out
}

// Delete removes a custom or plugin mode. Built-in modes cannot be deleted
// (hide them instead via SetHidden).
func (s *ModeService) Delete(id string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	id = strings.TrimSpace(id)
	if _, isBuiltin := s.builtins[id]; isBuiltin {
		return fmt.Errorf("built-in mode %q cannot be deleted; hide it instead", id)
	}
	if _, ok := s.profiles[id]; !ok {
		return fmt.Errorf("mode %q not found", id)
	}
	delete(s.profiles, id)
	if s.activeModeID == id {
		s.activeModeID = hub.ModeIDCoding
		_ = s.persistStateLocked()
	}
	if s.dir != "" {
		_ = os.Remove(filepath.Join(s.dir, id+".json"))
	}
	return nil
}

// ResetBuiltin restores a built-in mode back to its factory defaults.
func (s *ModeService) ResetBuiltin(id string) (hub.ModeProfile, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	def, ok := s.builtins[strings.TrimSpace(id)]
	if !ok {
		return hub.ModeProfile{}, fmt.Errorf("mode %q is not a built-in mode", id)
	}
	clean := def.Clone()
	s.profiles[clean.ID] = clean
	if err := s.persistProfileLocked(clean); err != nil {
		return hub.ModeProfile{}, err
	}
	return clean.Clone(), nil
}

// BindSession records the birth mode_id of a session so switching modes never
// silently mutates an existing session's tool catalog or prompt prefix cache.
func (s *ModeService) BindSession(sessionID, modeID string) error {
	sessionID = strings.TrimSpace(sessionID)
	modeID = strings.TrimSpace(modeID)
	if sessionID == "" {
		return errors.New("session id is required")
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if modeID == "" {
		modeID = s.activeModeID
	}
	if _, ok := s.profiles[modeID]; !ok {
		return fmt.Errorf("mode %q not found", modeID)
	}
	// Preserve original birth mode if already bound (cache-stability lock).
	if existing, ok := s.sessionModes[sessionID]; ok && existing != "" {
		return nil
	}
	s.sessionModes[sessionID] = modeID
	return s.persistStateLocked()
}

// EffectiveModeForSession returns the locked birth mode for an existing
// session, falling back to the active mode only for brand-new sessions.
func (s *ModeService) EffectiveModeForSession(sessionID string) hub.ModeProfile {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if mid, ok := s.sessionModes[strings.TrimSpace(sessionID)]; ok {
		if m, exists := s.profiles[mid]; exists {
			return m.Clone()
		}
	}
	if m, ok := s.profiles[s.activeModeID]; ok {
		return m.Clone()
	}
	return s.builtins[hub.ModeIDCoding].Clone()
}

// SessionModeID returns the bound mode ID of a session (empty if unbound).
func (s *ModeService) SessionModeID(sessionID string) string {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.sessionModes[strings.TrimSpace(sessionID)]
}

// FilterSessionsForMode filters sessions for the current sidebar view.
// When showAll is true (e.g. Cmd+K global search or explicit "all modes" filter),
// all sessions are returned untouched. Unbound legacy sessions appear in coding
// when they have a workspace, otherwise in assistant.
func (s *ModeService) FilterSessionsForMode(sessions []hub.Session, modeID string, showAll bool) []hub.Session {
	if showAll {
		return append([]hub.Session(nil), sessions...)
	}
	modeID = strings.TrimSpace(modeID)
	if modeID == "" {
		modeID = s.ActiveMode().ID
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := make([]hub.Session, 0, len(sessions))
	for _, sess := range sessions {
		bound := s.sessionModes[sess.ID]
		if bound == "" {
			if strings.TrimSpace(sess.Workspace) != "" {
				bound = hub.ModeIDCoding
			} else {
				bound = hub.ModeIDAssistant
			}
		}
		if bound == modeID {
			out = append(out, sess)
		}
	}
	return out
}

// BuildHandoffBrief creates a clean, sanitized handoff summary to open a brand-new
// session in targetModeID without mutating the source session's prefix cache.
func (s *ModeService) BuildHandoffBrief(sourceSessionID, targetModeID, targetWorkspace, title, summary string, refs []string) (hub.ModeHandoffBrief, error) {
	sourceMode := s.EffectiveModeForSession(sourceSessionID)
	targetMode, ok := s.Get(targetModeID)
	if !ok {
		return hub.ModeHandoffBrief{}, fmt.Errorf("target mode %q not found", targetModeID)
	}
	cleanSummary := strings.TrimSpace(summary)
	if cleanSummary == "" {
		return hub.ModeHandoffBrief{}, errors.New("handoff summary is required")
	}
	cleanTitle := strings.TrimSpace(title)
	if cleanTitle == "" {
		cleanTitle = fmt.Sprintf("[%s→%s] 任务交接", sourceMode.DisplayShortName(), targetMode.DisplayShortName())
	}
	cleanRefs := make([]string, 0, len(refs))
	for _, r := range refs {
		if t := strings.TrimSpace(r); t != "" {
			cleanRefs = append(cleanRefs, t)
		}
	}
	return hub.ModeHandoffBrief{
		SourceSessionID: strings.TrimSpace(sourceSessionID),
		SourceModeID:    sourceMode.ID,
		TargetModeID:    targetMode.ID,
		TargetWorkspace: strings.TrimSpace(targetWorkspace),
		Title:           cleanTitle,
		Summary:         cleanSummary,
		References:      cleanRefs,
	}, nil
}

// ResolveModePolicy deterministically translates a ModeProfile's coarse
// capability packs into exact ToolSettings and a truthful capability summary
// ("提示词只能承诺实际挂载的能力").
func ResolveModePolicy(profile hub.ModeProfile) ModeResolvedPolicy {
	policy := ModeResolvedPolicy{
		ModeID:         profile.ID,
		MemoryScope:    profile.AI.MemoryScope,
		DraftOnlySend:  profile.AI.DraftOnlySend,
		ToolSearchOnly: profile.AI.ToolSearchOnly,
		AllowedSkills:  append([]string(nil), profile.AI.Skills...),
		AllowedMCP:     append([]string(nil), profile.AI.AllowedMCP...),
	}
	seen := map[string]bool{}
	var mounted []string
	for _, rawPack := range profile.AI.CapabilityPacks {
		pack := strings.TrimSpace(rawPack)
		if pack == "" || seen[pack] {
			continue
		}
		seen[pack] = true
		switch pack {
		case hub.CapabilityPackCoding:
			policy.EnableCoding = true
			policy.Tools.Shell.Enabled = true
			policy.Tools.Utility = true
			mounted = append(mounted, "本地文件读写与编程终端")
		case hub.CapabilityPackFilesReadOnly:
			policy.ReadOnlyFiles = true
			mounted = append(mounted, "只读文件查阅")
		case hub.CapabilityPackGitReadOnly:
			mounted = append(mounted, "Git 只读状态与差异查看")
		case hub.CapabilityPackWeb:
			policy.Tools.Web.Enabled = true
			mounted = append(mounted, "联网搜索与网页抓取")
		case hub.CapabilityPackMemory:
			if profile.AI.MemoryScope != hub.ModeMemoryScopeNone && profile.AI.MemoryScope != hub.ModeMemoryScopeGroup {
				policy.EnableMemory = true
				mounted = append(mounted, "记忆检索")
			}
		case hub.CapabilityPackBrowser:
			policy.EnableBrowser = true
			mounted = append(mounted, "浏览器交互")
		case hub.CapabilityPackPlanning:
			policy.Tools.Planning = true
			mounted = append(mounted, "任务规划")
		case hub.CapabilityPackInteraction:
			policy.Tools.Interaction = true
			mounted = append(mounted, "向用户发起确认与提问")
		case hub.CapabilityPackTeamCollab:
			policy.EnableSubagents = true
			mounted = append(mounted, "团队协作与子任务路由")
		case hub.CapabilityPackAutomationProbe:
			mounted = append(mounted, "前置无模型探针检查")
		}
	}
	// Group-isolated mode strictly disables personal user memory regardless of packs.
	if profile.AI.MemoryScope == hub.ModeMemoryScopeGroup || profile.AI.MemoryScope == hub.ModeMemoryScopeNone {
		policy.EnableMemory = false
	}
	policy.MountedPackNames = mounted
	if len(mounted) == 0 {
		policy.CapabilitySummary = "当前模式仅启用纯对话，未挂载外部工具。"
	} else {
		policy.CapabilitySummary = "当前模式已挂载能力：" + strings.Join(mounted, "、") + "。未挂载的能力不可假装已执行。"
	}
	return policy
}
