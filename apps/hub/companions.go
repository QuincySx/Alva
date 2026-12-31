package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"path/filepath"
	"strings"
	"unicode/utf8"
)

const LocalCompanionOwner = "local"

var ErrCompanionConflict = errors.New("companion configuration changed; reload before saving")
var ErrCompanionDisabled = errors.New("companion or group is disabled")

// CompanionProfile is configuration only. Saving it grants no account, tool,
// filesystem or billing access. Actual capabilities belong to its Hub session.
type CompanionProfile struct {
	ID               string           `json:"id"`
	OwnerID          string           `json:"owner_id"`
	Revision         uint64           `json:"revision"`
	Name             string           `json:"name"`
	Role             string           `json:"role"`
	Target           Target           `json:"target"`
	PermissionPolicy PermissionPolicy `json:"permission_policy"`
	Workspace        string           `json:"workspace,omitempty"`
	Skills           []CompanionSkill `json:"skills,omitempty"`
	IsolatePlugins   bool             `json:"isolate_plugins,omitempty"`
	AllowedMCP       []string         `json:"allowed_mcp,omitempty"`
	AllowedAEP       []string         `json:"allowed_aep,omitempty"`
	Enabled          bool             `json:"enabled"`
	Deleted          bool             `json:"deleted,omitempty"`
	CreatedAt        int64            `json:"created_at"`
	UpdatedAt        int64            `json:"updated_at"`
}

func (p CompanionProfile) Validate() error {
	if p.ID != "" && !companionText(p.ID, 128) || p.Deleted && p.Enabled {
		return errors.New("invalid companion identity/state")
	}
	if !companionText(p.OwnerID, 128) || !companionText(p.Name, 128) || len(p.Role) > 8192 || !utf8.ValidString(p.Role) || strings.ContainsRune(p.Role, 0) {
		return errors.New("bounded companion owner, name and role required")
	}
	if p.Workspace != "" && (!filepath.IsAbs(p.Workspace) || filepath.Clean(p.Workspace) != p.Workspace) {
		return errors.New("companion workspace must be an explicit absolute path")
	}
	if len(p.Skills) > 8 {
		return errors.New("at most 8 pinned companion Skills")
	}
	seen := map[string]bool{}
	for _, s := range p.Skills {
		if !companionText(s.SourceSessionID, 128) || !companionText(s.SourceBranchID, 128) || !companionText(s.Name, 128) || len(s.SHA256) != 64 || seen[s.Name] {
			return errors.New("invalid or duplicate pinned companion Skill")
		}
		if _, err := hex.DecodeString(s.SHA256); err != nil {
			return errors.New("Skill SHA256 must be hexadecimal")
		}
		seen[s.Name] = true
	}
	if err := validateCompanionPluginIDs("MCP", p.AllowedMCP); err != nil {
		return err
	}
	if err := validateCompanionPluginIDs("AEP", p.AllowedAEP); err != nil {
		return err
	}
	if err := p.Target.Validate(); err != nil {
		return err
	}
	if err := p.PermissionPolicy.Validate(); err != nil {
		return err
	}
	if p.PermissionPolicy.Effective() == PermissionFull {
		return errors.New("companion profiles cannot grant Full access; approve it separately on the actual session")
	}
	return nil
}
func companionText(s string, n int) bool {
	return strings.TrimSpace(s) != "" && len(s) <= n && utf8.ValidString(s) && !strings.ContainsAny(s, "\x00\r\n")
}

func validateCompanionPluginIDs(kind string, ids []string) error {
	if len(ids) > 32 {
		return errors.New("at most 32 allowed " + kind + " bindings per companion")
	}
	seen := make(map[string]bool, len(ids))
	for _, id := range ids {
		if !companionText(id, 128) || seen[id] {
			return errors.New("invalid or duplicate allowed " + kind + " binding")
		}
		seen[id] = true
	}
	return nil
}

type CompanionSkill struct {
	SourceSessionID string `json:"source_session_id"`
	SourceBranchID  string `json:"source_branch_id"`
	Name            string `json:"name"`
	SHA256          string `json:"sha256"`
	GroupAllowed    bool   `json:"group_allowed"`
}

// CompanionContextMode selects which group replies accompany a member's
// request. It does not change who speaks, session history or tool permissions.
type CompanionContextMode string

const (
	CompanionContextHistory     CompanionContextMode = "" // Groups saved before mode selection.
	CompanionContextAuto        CompanionContextMode = "auto"
	CompanionContextRelay       CompanionContextMode = "relay"
	CompanionContextBoard       CompanionContextMode = "board"
	CompanionContextIndependent CompanionContextMode = "independent"
	CompanionContextCritic      CompanionContextMode = "critic"
	CompanionContextRefine      CompanionContextMode = "refine"
	CompanionContextLead        CompanionContextMode = "lead"
	CompanionContextTriage      CompanionContextMode = "triage"
	CompanionContextVote        CompanionContextMode = "vote"
	CompanionContextHandoff     CompanionContextMode = "handoff"
	CompanionContextBlackboard  CompanionContextMode = "blackboard"
)

const (
	MaxCompanionRoundSteps      = 16
	MaxCompanionRefineRevisions = 2
	MaxCompanionHandoffHops     = 4
	MaxBlackboardEntriesPerKind = 32
	MaxBlackboardBytes          = 12 << 10
)

func (m CompanionContextMode) Valid() bool {
	switch m {
	case CompanionContextAuto, CompanionContextHistory, CompanionContextRelay, CompanionContextBoard,
		CompanionContextIndependent, CompanionContextCritic, CompanionContextRefine, CompanionContextLead,
		CompanionContextTriage, CompanionContextVote, CompanionContextHandoff, CompanionContextBlackboard:
		return true
	}
	return false
}

// CanAutoSelect checks the actual speakers, including any mention filter.
func (m CompanionContextMode) CanAutoSelect(speakers int) bool {
	if speakers < 2 || !m.Valid() || m == CompanionContextAuto {
		return false
	}
	if (m == CompanionContextLead || m == CompanionContextVote) && speakers < 3 {
		return false
	}
	return true
}

// EffectiveContextMode returns the active collaboration mode for this round,
// resolving Auto after slot 0 has committed its selection.
func (r CompanionRound) EffectiveContextMode() CompanionContextMode {
	if r.ContextMode == CompanionContextAuto && r.SelectedMode != "" {
		return r.SelectedMode
	}
	return r.ContextMode
}

// CompanionRoundMessageID returns the deterministic message ID for slot in r.
// The first occurrence of a companion preserves the legacy "<round>-<companion>"
// ID; later revisions/revisits append "-r<n>" to avoid primary-key collisions.
func CompanionRoundMessageID(roundID string, members []CompanionConversation, slot int) string {
	if slot < 0 || slot >= len(members) {
		return ""
	}
	cid := members[slot].CompanionID
	occ := 0
	for i := 0; i < slot; i++ {
		if members[i].CompanionID == cid {
			occ++
		}
	}
	if occ == 0 {
		return roundID + "-" + cid
	}
	return roundID + "-" + cid + "-r" + itoaSmall(occ)
}

func itoaSmall(n int) string {
	if n == 0 {
		return "0"
	}
	var buf [12]byte
	i := len(buf)
	for n > 0 {
		i--
		buf[i] = byte('0' + n%10)
		n /= 10
	}
	return string(buf[i:])
}

// CompanionBlackboardEntry is one structured entry written to a round's shared
// blackboard by a participating companion.
type CompanionBlackboardEntry struct {
	Author string `json:"author"`
	Slot   int    `json:"slot"`
	Text   string `json:"text"`
}

// CompanionBlackboard is the versioned, typed shared state for Blackboard
// collaboration rounds, replacing raw chat concatenation with structured slots.
type CompanionBlackboard struct {
	Version   int                        `json:"version"`
	Facts     []CompanionBlackboardEntry `json:"facts,omitempty"`
	Decisions []CompanionBlackboardEntry `json:"decisions,omitempty"`
	Blockers  []CompanionBlackboardEntry `json:"blockers,omitempty"`
	Artifacts []CompanionBlackboardEntry `json:"artifacts,omitempty"`
}

func (b *CompanionBlackboard) Validate() error {
	if b == nil {
		return nil
	}
	if b.Version < 0 {
		return errors.New("blackboard version must be non-negative")
	}
	total := 0
	for _, list := range [][]CompanionBlackboardEntry{b.Facts, b.Decisions, b.Blockers, b.Artifacts} {
		if len(list) > MaxBlackboardEntriesPerKind {
			return errors.New("blackboard section exceeds 32 entries")
		}
		for _, e := range list {
			if strings.TrimSpace(e.Text) == "" || !utf8.ValidString(e.Text) || strings.ContainsRune(e.Text, 0) || e.Slot < 0 {
				return errors.New("invalid blackboard entry")
			}
			total += len(e.Author) + len(e.Text)
		}
	}
	if total > MaxBlackboardBytes {
		return errors.New("blackboard exceeds 12 KiB budget")
	}
	return nil
}

func (b *CompanionBlackboard) Clone() *CompanionBlackboard {
	if b == nil {
		return nil
	}
	return &CompanionBlackboard{
		Version:   b.Version,
		Facts:     append([]CompanionBlackboardEntry(nil), b.Facts...),
		Decisions: append([]CompanionBlackboardEntry(nil), b.Decisions...),
		Blockers:  append([]CompanionBlackboardEntry(nil), b.Blockers...),
		Artifacts: append([]CompanionBlackboardEntry(nil), b.Artifacts...),
	}
}

type CompanionGroup struct {
	ID            string               `json:"id"`
	OwnerID       string               `json:"owner_id"`
	Revision      uint64               `json:"revision"`
	Name          string               `json:"name"`
	Members       []string             `json:"members"`
	ScopeRevision uint64               `json:"scope_revision"`
	ReplyMode     string               `json:"reply_mode"`
	ReplyLimit    int                  `json:"reply_limit"`
	ContextMode   CompanionContextMode `json:"context_mode,omitempty"`
	Workspace     string               `json:"workspace"`
	Enabled       bool                 `json:"enabled"`
	Deleted       bool                 `json:"deleted,omitempty"`
	CreatedAt     int64                `json:"created_at"`
	UpdatedAt     int64                `json:"updated_at"`
}

// RoundMembers resolves a single round in saved roster order. An explicit
// selection narrows the audience without changing the group or its triggers.
func (g CompanionGroup) RoundMembers(mentions []string) ([]string, error) {
	if len(mentions) == 0 && g.ReplyMode == "all" {
		mentions = g.Members
	}
	if len(mentions) == 0 || len(mentions) > g.ReplyLimit {
		return nil, errors.New("select 1..reply-limit members")
	}
	selected := make(map[string]bool, len(mentions))
	for _, id := range mentions {
		if selected[id] {
			return nil, errors.New("duplicate selected group member")
		}
		selected[id] = true
	}
	members := make([]string, 0, len(mentions))
	for _, id := range g.Members {
		if selected[id] {
			members = append(members, id)
			delete(selected, id)
		}
	}
	if len(selected) != 0 {
		return nil, ErrNotFound
	}
	return members, nil
}

func (g CompanionGroup) Validate() error {
	if g.ID != "" && !companionText(g.ID, 128) || g.Deleted && g.Enabled {
		return errors.New("invalid group identity/state")
	}
	if !companionText(g.OwnerID, 128) || !companionText(g.Name, 128) || len(g.Members) < 1 || len(g.Members) > 16 || g.ReplyLimit < 1 || g.ReplyLimit > 16 {
		return errors.New("group requires owner, name, 1..16 members and 1..16 replies")
	}
	if g.ReplyMode != "mentions" && g.ReplyMode != "all" {
		return errors.New("group reply mode must be mentions or all")
	}
	if !g.ContextMode.Valid() {
		return errors.New("invalid companion group context mode")
	}
	if g.Workspace != "" && (!filepath.IsAbs(g.Workspace) || filepath.Clean(g.Workspace) != g.Workspace) {
		return errors.New("group workspace must be an explicit absolute path")
	}
	seen := map[string]bool{}
	for _, id := range g.Members {
		if !companionText(id, 128) || seen[id] {
			return errors.New("invalid or duplicate group member")
		}
		seen[id] = true
	}
	return nil
}

type CompanionConversation struct {
	ID            string           `json:"id"`
	OwnerID       string           `json:"owner_id"`
	CompanionID   string           `json:"companion_id"`
	GroupID       string           `json:"group_id,omitempty"`
	GroupRevision uint64           `json:"group_revision,omitempty"`
	SessionID     string           `json:"session_id"`
	Profile       CompanionProfile `json:"profile"`
	CreatedAt     int64            `json:"created_at"`
}

// CompanionAdmission is a durable claim on an already-authorized slot. The
// prompt itself stays in its member session. A missing TurnID means a crash
// may have interrupted admission, so reconcile the branch before any restart.
type CompanionAdmission struct {
	Slot         int    `json:"slot"`
	BranchID     string `json:"branch_id"`
	BeforeTurnID string `json:"before_turn_id,omitempty"`
	PromptSHA256 string `json:"prompt_sha256"`
	TurnID       string `json:"turn_id,omitempty"`
}

// Each round pins the original member order and profile revisions. Messages
// from another revision/private conversation are never implicitly inherited.
type CompanionRound struct {
	ContextMode         CompanionContextMode              `json:"context_mode,omitempty"`
	SelectedMode        CompanionContextMode              `json:"selected_mode,omitempty"`
	SelectionSource     string                            `json:"selection_source,omitempty"`
	OperationID         string                            `json:"operation_id"`
	Revision            uint64                            `json:"revision"`
	NextMember          int                               `json:"next_member"`
	Stage               string                            `json:"stage"`
	ActiveBranchID      string                            `json:"active_branch_id,omitempty"`
	ActiveTurnID        string                            `json:"active_turn_id,omitempty"`
	BeforeTurnID        string                            `json:"before_turn_id,omitempty"`
	PendingPromptSHA256 string                            `json:"pending_prompt_sha256,omitempty"`
	Parallel            []CompanionAdmission              `json:"parallel,omitempty"`
	KnowledgeFrozen     bool                              `json:"knowledge_frozen,omitempty"`
	KnowledgeCitations  []CompanionGroupKnowledgeCitation `json:"knowledge_citations,omitempty"`
	KnowledgeDeliveries []CompanionGroupKnowledgeDelivery `json:"knowledge_deliveries,omitempty"`
	ID                  string                            `json:"id"`
	OwnerID             string                            `json:"owner_id"`
	GroupID             string                            `json:"group_id"`
	GroupRevision       uint64                            `json:"group_revision"`
	Prompt              string                            `json:"prompt"`
	Members             []CompanionConversation           `json:"members"`
	Roster              []CompanionConversation           `json:"roster,omitempty"`
	BaseMembers         int                               `json:"base_members,omitempty"`
	RevisionCycle       int                               `json:"revision_cycle,omitempty"`
	RouteSkipped        bool                              `json:"route_skipped,omitempty"`
	Blackboard          *CompanionBlackboard              `json:"blackboard,omitempty"`
	Status              string                            `json:"status"`
	Error               string                            `json:"error,omitempty"`
	CreatedAt           int64                             `json:"created_at"`
	EndedAt             int64                             `json:"ended_at"`
}

// ParallelEnd returns the exclusive end slot index when slots
// [r.NextMember .. end) are mutually independent and safe to run concurrently.
func (r CompanionRound) ParallelEnd() int {
	if len(r.Parallel) != 0 || r.Stage != "ready" || r.NextMember < 0 || r.NextMember >= len(r.Members) {
		return r.NextMember
	}
	// Never parallelize slot 0 while Auto still needs slot 0 to choose the mode.
	if r.ContextMode == CompanionContextAuto && r.NextMember == 0 {
		return r.NextMember
	}
	mode := r.EffectiveContextMode()
	start := r.NextMember
	end := start
	switch mode {
	case CompanionContextVote:
		if start == 0 && len(r.Members) >= 3 {
			end = len(r.Members) - 1
		}
	case CompanionContextCritic:
		if start == 1 && len(r.Members) >= 3 {
			end = len(r.Members)
		}
	case CompanionContextRefine:
		base := r.BaseMembers
		if base <= 0 {
			base = len(r.Members)
		}
		passStart := r.RevisionCycle * base
		passEnd := min(passStart+base, len(r.Members))
		if start == passStart+1 && passEnd-start >= 2 {
			end = passEnd
		}
	case CompanionContextLead:
		if start == 1 && len(r.Members) >= 4 {
			end = len(r.Members) - 1
		}
	}
	if end-start < 2 {
		return start
	}
	// Parallel fan-out requires distinct sessions across all slots in the batch.
	seen := make(map[string]bool, end-start)
	for i := start; i < end; i++ {
		sid := r.Members[i].SessionID
		if sid == "" || seen[sid] {
			return start
		}
		seen[sid] = true
	}
	return end
}

// ValidParallelAdmissions guards persisted references before looking up a
// branch. Pending slots follow the current slot or start exactly at it.
func (r CompanionRound) ValidParallelAdmissions() bool {
	if len(r.Parallel) == 0 {
		return true
	}
	start := r.Parallel[0].Slot
	if r.NextMember < 0 || start < r.NextMember || start > r.NextMember+1 ||
		start >= len(r.Members) || len(r.Parallel) > len(r.Members)-start ||
		(start == r.NextMember && r.Stage != "ready") {
		return false
	}
	for i, a := range r.Parallel {
		if a.Slot != start+i || a.BranchID == "" || len(a.PromptSHA256) != 64 ||
			a.TurnID != "" && a.TurnID == a.BeforeTurnID {
			return false
		}
	}
	return true
}

// ValidContextSelection distinguishes a pending decision from a deliberate
// choice of history, whose wire value is the empty string for compatibility.
func (r CompanionRound) ValidContextSelection() bool {
	if r.ContextMode != CompanionContextAuto {
		return r.ContextMode.Valid() && r.SelectionSource == "" && r.SelectedMode == ""
	}
	if r.SelectionSource != "" && r.NextMember == 0 && (r.Stage != "publishing" || r.ActiveTurnID == "") {
		return false
	}
	switch r.SelectionSource {
	case "":
		return r.NextMember == 0 && r.SelectedMode == "" && r.Stage != "publishing"
	case "solo":
		return len(r.Members) == 1 && r.SelectedMode == CompanionContextIndependent
	case "fallback":
		return len(r.Members) > 1 && r.SelectedMode == CompanionContextIndependent
	case "model":
		n := len(r.Members)
		if len(r.Roster) > n {
			n = len(r.Roster)
		}
		return r.SelectedMode.CanAutoSelect(n)
	}
	return false
}

type CompanionMessage struct {
	ID            string `json:"id"`
	RoundID       string `json:"round_id"`
	GroupID       string `json:"group_id"`
	GroupRevision uint64 `json:"group_revision"`
	CompanionID   string `json:"companion_id,omitempty"`
	Author        string `json:"author"`
	Text          string `json:"text"`
	SessionID     string `json:"session_id,omitempty"`
	TurnID        string `json:"turn_id,omitempty"`
	Status        string `json:"status"`
	CreatedAt     int64  `json:"created_at"`
}

type CompanionStore interface {
	Companions(context.Context, string) ([]CompanionProfile, error)
	Companion(context.Context, string, string) (CompanionProfile, error)
	SaveCompanion(context.Context, CompanionProfile, uint64) (CompanionProfile, error)
	DeleteCompanion(context.Context, string, string, uint64) error
	CompanionGroups(context.Context, string) ([]CompanionGroup, error)
	CompanionGroup(context.Context, string, string) (CompanionGroup, error)
	SaveCompanionGroup(context.Context, CompanionGroup, uint64) (CompanionGroup, error)
	DeleteCompanionGroup(context.Context, string, string, uint64) error
	CompanionSession(context.Context, string) (CompanionConversation, error)
	CompanionConversation(context.Context, string, string, string, uint64) (CompanionConversation, error)
	OpenCompanionConversation(context.Context, string, string, string, uint64, string) (CompanionConversation, error)
	BeginCompanionRound(context.Context, string, string, uint64, string, []string) (CompanionRound, error)
	CompanionRound(context.Context, string, string) (CompanionRound, error)
	SaveCompanionRoundProgress(context.Context, string, CompanionRound, uint64) (CompanionRound, error)
	PublishCompanionReply(context.Context, string, string, uint64, CompanionMessage) (CompanionRound, error)
	FinishCompanionRound(context.Context, string, string, string, string) error
	AppendCompanionMessage(context.Context, string, CompanionMessage) error
	CompanionMessages(context.Context, string, string, uint64, int) ([]CompanionMessage, error)
	CompanionRounds(context.Context, string, string, uint64, int) ([]CompanionRound, error)
	RecoverCompanions(context.Context) error
}

// CompanionArchive exposes deleted identities for history discovery only.
// These snapshots never restore membership, account approval or execution.
type CompanionArchive struct {
	Profiles []CompanionProfile `json:"profiles"`
	Groups   []CompanionGroup   `json:"groups"`
}

// CompanionHistoryQuery carries an opaque, owner/group/scope-bound keyset.
// An empty Before starts at the newest facts; each page can load older facts.
type CompanionHistoryQuery struct {
	Before string `json:"before,omitempty"`
	Limit  int    `json:"limit"`
}
type CompanionMessagePage struct {
	Messages   []CompanionMessage `json:"messages"`
	NextBefore string             `json:"next_before,omitempty"`
	HasMore    bool               `json:"has_more"`
}
type CompanionRoundPage struct {
	Rounds     []CompanionRound `json:"rounds"`
	NextBefore string           `json:"next_before,omitempty"`
	HasMore    bool             `json:"has_more"`
}

// CompanionHistoryStore is optional browsing capability, separate from both
// CompanionStore mutation and the six-method ExecutionStore.
type CompanionHistoryStore interface {
	CompanionArchive(context.Context, string) (CompanionArchive, error)
	CompanionMessagePage(context.Context, string, string, uint64, CompanionHistoryQuery) (CompanionMessagePage, error)
	CompanionRoundPage(context.Context, string, string, uint64, CompanionHistoryQuery) (CompanionRoundPage, error)
}

// CompanionGroupKnowledgeStatus is the explicit lifecycle state of one group knowledge entry.
type CompanionGroupKnowledgeStatus string

const (
	CompanionKnowledgeCandidate CompanionGroupKnowledgeStatus = "candidate"
	CompanionKnowledgeConfirmed CompanionGroupKnowledgeStatus = "confirmed"
	CompanionKnowledgeStale     CompanionGroupKnowledgeStatus = "stale"
	CompanionKnowledgeArchived  CompanionGroupKnowledgeStatus = "archived"
)

// CompanionGroupKnowledgeSourceKind classifies the origin of a group knowledge entry.
type CompanionGroupKnowledgeSourceKind string

const (
	CompanionKnowledgeSourceNote    CompanionGroupKnowledgeSourceKind = "note"
	CompanionKnowledgeSourceFile    CompanionGroupKnowledgeSourceKind = "file"
	CompanionKnowledgeSourceMessage CompanionGroupKnowledgeSourceKind = "message"
)

const (
	CompanionKnowledgeStaleSourceChanged    = "source_changed"
	CompanionKnowledgeStaleSourceMissing    = "source_missing"
	CompanionKnowledgeStaleSourceDenied     = "source_denied"
	CompanionKnowledgeStaleWorkspaceChanged = "workspace_changed"

	MaxCompanionKnowledgeActive          = 512
	MaxCompanionKnowledgeCandidates      = 64
	MaxCompanionKnowledgeTitleBytes      = 256
	MaxCompanionKnowledgeContentBytes    = 16 << 10
	MaxCompanionKnowledgeSourcePathBytes = 1024
	MaxCompanionKnowledgeSourceBytes     = 512 << 10
	DefaultCompanionKnowledgePageLimit   = 20
	MaxCompanionKnowledgePageLimit       = 50
	MaxCompanionKnowledgeForRound        = 64
)

// CompanionKnowledgeWorkspaceSHA256 returns the lowercase SHA-256 hex digest of
// a canonical group workspace path, or "" when workspace is empty.
func CompanionKnowledgeWorkspaceSHA256(workspace string) string {
	w := strings.TrimSpace(workspace)
	if w == "" {
		return ""
	}
	sum := sha256.Sum256([]byte(filepath.Clean(w)))
	return hex.EncodeToString(sum[:])
}

func ValidCompanionKnowledgeStatus(s CompanionGroupKnowledgeStatus) bool {
	switch s {
	case CompanionKnowledgeCandidate, CompanionKnowledgeConfirmed, CompanionKnowledgeStale, CompanionKnowledgeArchived:
		return true
	default:
		return false
	}
}

func ValidCompanionKnowledgeStaleReason(reason string) bool {
	switch reason {
	case CompanionKnowledgeStaleSourceChanged,
		CompanionKnowledgeStaleSourceMissing,
		CompanionKnowledgeStaleSourceDenied,
		CompanionKnowledgeStaleWorkspaceChanged:
		return true
	default:
		return false
	}
}

func validLowerHexSHA256(s string) bool {
	if len(s) != 64 {
		return false
	}
	for i := 0; i < len(s); i++ {
		c := s[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// CompanionGroupKnowledgeSource records the immutable provenance pin of one knowledge item.
type CompanionGroupKnowledgeSource struct {
	Kind            CompanionGroupKnowledgeSourceKind `json:"kind"`
	Path            string                            `json:"path,omitempty"`
	WorkspaceSHA256 string                            `json:"workspace_sha256,omitempty"`
	MessageID       string                            `json:"message_id,omitempty"`
	ScopeRevision   uint64                            `json:"scope_revision,omitempty"`
	SHA256          string                            `json:"sha256"`
	Bytes           int64                             `json:"bytes"`
}

func (s CompanionGroupKnowledgeSource) Validate() error {
	if !validLowerHexSHA256(s.SHA256) {
		return errors.New("knowledge source requires lowercase 64-hex SHA-256")
	}
	if s.Bytes < 0 || s.Bytes > MaxCompanionKnowledgeSourceBytes {
		return errors.New("knowledge source bytes out of bounds")
	}
	switch s.Kind {
	case CompanionKnowledgeSourceNote:
		if s.Path != "" || s.WorkspaceSHA256 != "" || s.MessageID != "" || s.ScopeRevision != 0 {
			return errors.New("note knowledge source must not set file or message provenance fields")
		}
	case CompanionKnowledgeSourceFile:
		if !ValidPluginRelPath(s.Path) || len(s.Path) > MaxCompanionKnowledgeSourcePathBytes || !validLowerHexSHA256(s.WorkspaceSHA256) || s.MessageID != "" || s.ScopeRevision != 0 {
			return errors.New("file knowledge source requires relative path and workspace SHA-256")
		}
	case CompanionKnowledgeSourceMessage:
		if s.Path != "" || s.WorkspaceSHA256 != "" || !companionText(s.MessageID, 128) || s.ScopeRevision == 0 {
			return errors.New("message knowledge source requires message_id and scope_revision")
		}
	default:
		return errors.New("invalid knowledge source kind")
	}
	return nil
}

// CompanionGroupKnowledgeItem is one group-owned knowledge entry persisted in Hub SQLite.
type CompanionGroupKnowledgeItem struct {
	ID          string                        `json:"id"`
	OwnerID     string                        `json:"owner_id"`
	GroupID     string                        `json:"group_id"`
	Revision    uint64                        `json:"revision"`
	Status      CompanionGroupKnowledgeStatus `json:"status"`
	Title       string                        `json:"title"`
	Content     string                        `json:"content"`
	Source      CompanionGroupKnowledgeSource `json:"source"`
	StaleReason string                        `json:"stale_reason,omitempty"`
	CreatedAt   int64                         `json:"created_at"`
	UpdatedAt   int64                         `json:"updated_at"`
	ConfirmedAt int64                         `json:"confirmed_at,omitempty"`
}

func (item CompanionGroupKnowledgeItem) Validate() error {
	if item.ID != "" && !companionText(item.ID, 128) {
		return errors.New("invalid knowledge item id")
	}
	if !companionText(item.OwnerID, 128) || !companionText(item.GroupID, 128) {
		return errors.New("knowledge item requires owner_id and group_id")
	}
	if !ValidCompanionKnowledgeStatus(item.Status) {
		return errors.New("invalid knowledge item status")
	}
	if !companionText(item.Title, MaxCompanionKnowledgeTitleBytes) {
		return errors.New("knowledge item title must be 1..256 UTF-8 bytes")
	}
	if len(item.Content) > MaxCompanionKnowledgeContentBytes || !utf8.ValidString(item.Content) || strings.ContainsRune(item.Content, 0) {
		return errors.New("knowledge item content exceeds 16 KiB UTF-8 budget")
	}
	if err := item.Source.Validate(); err != nil {
		return err
	}
	if item.Status == CompanionKnowledgeStale {
		if !ValidCompanionKnowledgeStaleReason(item.StaleReason) {
			return errors.New("stale knowledge item requires a valid stale_reason")
		}
	} else if item.StaleReason != "" {
		return errors.New("non-stale knowledge item must not set stale_reason")
	}
	return nil
}

// CompanionGroupKnowledgeCitation is one frozen per-round citation record.
type CompanionGroupKnowledgeCitation struct {
	ID            string                            `json:"id"`
	Revision      uint64                            `json:"revision"`
	Title         string                            `json:"title"`
	SourceKind    CompanionGroupKnowledgeSourceKind `json:"source_kind"`
	SourcePath    string                            `json:"source_path,omitempty"`
	MessageID     string                            `json:"message_id,omitempty"`
	SHA256        string                            `json:"sha256"`
	ExcerptSHA256 string                            `json:"excerpt_sha256"`
	ExcerptBytes  int                               `json:"excerpt_bytes"`
}

func (c CompanionGroupKnowledgeCitation) Validate() error {
	if !companionText(c.ID, 128) || c.Revision == 0 || !companionText(c.Title, MaxCompanionKnowledgeTitleBytes) {
		return errors.New("invalid knowledge citation identity")
	}
	switch c.SourceKind {
	case CompanionKnowledgeSourceNote, CompanionKnowledgeSourceFile, CompanionKnowledgeSourceMessage:
	default:
		return errors.New("invalid knowledge citation source_kind")
	}
	if !validLowerHexSHA256(c.SHA256) || !validLowerHexSHA256(c.ExcerptSHA256) || c.ExcerptBytes < 0 || c.ExcerptBytes > MaxCompanionKnowledgeContentBytes {
		return errors.New("invalid knowledge citation digest or excerpt bounds")
	}
	return nil
}

// CompanionGroupKnowledgeDelivery records proof that a frozen knowledge prompt
// was atomically admitted into a specific member Turn.
type CompanionGroupKnowledgeDelivery struct {
	CompanionID  string `json:"companion_id"`
	SessionID    string `json:"session_id"`
	TurnID       string `json:"turn_id"`
	PromptSHA256 string `json:"prompt_sha256"`
	DeliveredAt  int64  `json:"delivered_at"`
}

func (d CompanionGroupKnowledgeDelivery) Validate() error {
	if !companionText(d.CompanionID, 128) || !companionText(d.SessionID, 128) || !companionText(d.TurnID, 128) || !validLowerHexSHA256(d.PromptSHA256) || d.DeliveredAt <= 0 {
		return errors.New("invalid knowledge delivery receipt")
	}
	return nil
}

// CompanionGroupKnowledgeQuery filters and pages group knowledge items.
type CompanionGroupKnowledgeQuery struct {
	Status CompanionGroupKnowledgeStatus `json:"status,omitempty"`
	Search string                        `json:"search,omitempty"`
	Before string                        `json:"before,omitempty"`
	Limit  int                           `json:"limit,omitempty"`
}

// CompanionGroupKnowledgePage is one keyset-paged slice of group knowledge items.
type CompanionGroupKnowledgePage struct {
	Items      []CompanionGroupKnowledgeItem `json:"items"`
	NextBefore string                        `json:"next_before,omitempty"`
	HasMore    bool                          `json:"has_more"`
}

// CompanionKnowledgeStore is the dedicated storage port for Group Knowledge Base
// persistence, capability-checked like CompanionHistoryStore.
type CompanionKnowledgeStore interface {
	CompanionKnowledgePage(ctx context.Context, owner, groupID string, query CompanionGroupKnowledgeQuery) (CompanionGroupKnowledgePage, error)
	CompanionKnowledgeItem(ctx context.Context, owner, groupID, itemID string) (CompanionGroupKnowledgeItem, error)
	CompanionKnowledgeForRound(ctx context.Context, owner, groupID string, limit int) ([]CompanionGroupKnowledgeItem, error)
	CompanionKnowledgeSourceMessage(ctx context.Context, owner, groupID string, scopeRevision uint64, messageID string) (CompanionMessage, error)
	SaveCompanionKnowledge(ctx context.Context, item CompanionGroupKnowledgeItem, expectedGroupRev, expectedItemRev uint64) (CompanionGroupKnowledgeItem, error)
	DeleteCompanionKnowledge(ctx context.Context, owner, groupID, itemID string, expectedGroupRev, expectedItemRev uint64) error
	MarkCompanionKnowledgeStale(ctx context.Context, owner, groupID, itemID string, expectedItemRev uint64, reason string) (CompanionGroupKnowledgeItem, error)
}
