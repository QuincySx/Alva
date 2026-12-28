package hub

// AttentionSeverity separates "owner's turn to decide" (highlighted badge)
// from faults/problems (amber) so any A/B client shell can keep red/accent
// reserved strictly for decisions awaiting the user.
type AttentionSeverity string

const (
	// AttentionOwnerTurn marks items waiting on the user's explicit decision:
	// tool/file approvals, interactive questions, durable waits, PR merge
	// decisions, and multi-select proposals/offers.
	AttentionOwnerTurn AttentionSeverity = "owner_turn"
	// AttentionProblem marks failures or stalled states that need inspection
	// without presenting an explicit decision prompt.
	AttentionProblem AttentionSeverity = "problem"
)

// AttentionKind classifies one projected inbox item.
type AttentionKind string

const (
	AttentionKindApproval   AttentionKind = "approval"
	AttentionKindQuestion   AttentionKind = "question"
	AttentionKindWait       AttentionKind = "wait"
	AttentionKindFailed     AttentionKind = "failed"
	AttentionKindPullReview AttentionKind = "pull_review"
	AttentionKindOffer      AttentionKind = "offer"
)

const (
	// MaxAttentionSessions bounds how many recent sessions core inbox projection
	// inspects in one read (never a full-session scan).
	MaxAttentionSessions = 64
	// MaxAttentionItems bounds the total items returned in one snapshot.
	MaxAttentionItems = 128
)

// AttentionItem is one read-only projected entry shared by desktop Today/Inbox,
// desktop PR/sidebar counters, and future mobile approval clients.
// Actions always target the real owner/broker using SessionID/RequestID/TargetID
// and Version; AttentionItem is never a second source of truth.
type AttentionItem struct {
	ID        string            `json:"id"`
	Source    string            `json:"source"`
	Kind      AttentionKind     `json:"kind"`
	Severity  AttentionSeverity `json:"severity"`
	GroupID   string            `json:"group_id,omitempty"`
	SessionID string            `json:"session_id,omitempty"`
	RequestID string            `json:"request_id,omitempty"`
	TargetID  string            `json:"target_id,omitempty"`
	Version   string            `json:"version,omitempty"`
	Title     string            `json:"title"`
	Summary   string            `json:"summary,omitempty"`
	Workspace string            `json:"workspace,omitempty"`
	UpdatedAt int64             `json:"updated_at,omitempty"`
}

// AttentionQuery scopes a read-only AttentionSnapshot to the global workspace,
// one companion group, one workspace root, or specific item kinds. Zero value
// returns the global cross-session projection.
type AttentionQuery struct {
	GroupID   string          `json:"group_id,omitempty"`
	Workspace string          `json:"workspace,omitempty"`
	Kinds     []AttentionKind `json:"kinds,omitempty"`
}

// AttentionSnapshot is a bounded, read-only aggregation across core sessions
// and any mounted optional module contributors.
type AttentionSnapshot struct {
	Items          []AttentionItem `json:"items,omitempty"`
	OwnerTurnCount int             `json:"owner_turn_count"`
	ProblemCount   int             `json:"problem_count"`
	Truncated      bool            `json:"truncated,omitempty"`
	SourceErrors   []string        `json:"source_errors,omitempty"`
}
