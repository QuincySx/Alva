// Package artideck implements a pure-stdlib store, schema, and stdio MCP
// server for project-local interactive collaboration artifacts in .alva-deck/.
package artideck

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

const (
	DeckDir           = ".alva-deck"
	FeedbackDir       = "feedback"
	FeedbackEventsDir = "events"

	KindArtboard   = "artboard"
	KindDecision   = "decision"
	KindWhiteboard = "whiteboard"
	KindReport     = "report"

	MaxFiles                 = 256
	MaxFileSize              = 2 << 20 // 2 MiB per artifact/feedback file
	DefaultWaitTimeoutMS     = 15000
	MaxWaitTimeoutMS         = 20000
	MaxFeedbackAnnotationLen = 1000
	MaxFeedbackEntries       = 64

	FeedbackEnvelopeSchema = "artideck.feedback.v2"
	DeclarativePanelSchema = "alva.panel.v1"

	FeedbackStatePending    = "pending"
	FeedbackStateDelivered  = "delivered"
	FeedbackStateApplied    = "applied"
	FeedbackStateSuperseded = "superseded"
)

var (
	ErrNotFound         = errors.New("artifact not found")
	ErrInvalidID        = errors.New("invalid artifact id")
	ErrRevisionConflict = errors.New("artifact revision conflict")
	ErrInvalidSeq       = errors.New("invalid feedback sequence")
	ErrSymlink          = errors.New("symlink not allowed in .alva-deck")
)

var idPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

// ValidID reports whether id is safe as a single filename stem inside .alva-deck/.
// The `.agent` suffix is reserved for agent watermark/lease files (`<id>.agent.json`).
func ValidID(id string) bool {
	if id == "" || id == "." || id == ".." || strings.Contains(id, "..") {
		return false
	}
	if strings.HasSuffix(strings.ToLower(id), ".agent") {
		return false
	}
	return idPattern.MatchString(id)
}

// Artifact is one interactive collaboration artifact persisted in .alva-deck/<id>.json.
type Artifact struct {
	ID               string `json:"id"`
	Kind             string `json:"kind"`
	Title            string `json:"title"`
	Summary          string `json:"summary,omitempty"`
	UpdatedAt        string `json:"updated_at,omitempty"`
	Revision         uint64 `json:"revision,omitempty"`
	ContentSHA256    string `json:"content_sha256,omitempty"`
	ExpectedRevision uint64 `json:"expected_revision,omitempty"`

	// KindArtboard fields.
	Groups []OptionGroup `json:"groups,omitempty"`

	// KindDecision fields.
	Sections  []Section  `json:"sections,omitempty"`
	Questions []Question `json:"questions,omitempty"`

	// KindWhiteboard fields.
	Nodes []BoardNode `json:"nodes,omitempty"`
	Edges []BoardEdge `json:"edges,omitempty"`

	// KindReport fields.
	Metrics []ReportMetric `json:"metrics,omitempty"`
	Checks  []ReportCheck  `json:"checks,omitempty"`
}

type OptionGroup struct {
	ID      string           `json:"id"`
	Title   string           `json:"title"`
	Prompt  string           `json:"prompt,omitempty"`
	Options []ArtboardOption `json:"options"`
}

type ArtboardOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Subtitle    string   `json:"subtitle,omitempty"`
	Accent      string   `json:"accent,omitempty"`
	Recommended bool     `json:"recommended,omitempty"`
	Preview     []string `json:"preview,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

type Section struct {
	Title   string   `json:"title"`
	Body    string   `json:"body,omitempty"`
	Bullets []string `json:"bullets,omitempty"`
}

type Question struct {
	ID          string           `json:"id"`
	Prompt      string           `json:"prompt"`
	Options     []QuestionOption `json:"options,omitempty"`
	Recommended string           `json:"recommended,omitempty"`
	AllowText   bool             `json:"allow_text,omitempty"`
}

type QuestionOption struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description,omitempty"`
}

type BoardNode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"`
	Tone  string `json:"tone,omitempty"`
	Note  string `json:"note,omitempty"`
}

type BoardEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label,omitempty"`
}

type ReportMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type ReportCheck struct {
	ID       string `json:"id"`
	Name     string `json:"name"`
	Status   string `json:"status"` // pass | warn | fail
	Detail   string `json:"detail,omitempty"`
	Evidence string `json:"evidence,omitempty"`
}

// Feedback holds the compatibility snapshot persisted in .alva-deck/feedback/<id>.json.
type Feedback struct {
	ArtifactID       string            `json:"artifact_id"`
	Seq              uint64            `json:"seq,omitempty"`
	ArtifactRevision uint64            `json:"artifact_revision,omitempty"`
	ArtifactSHA256   string            `json:"artifact_sha256,omitempty"`
	Choices          map[string]string `json:"choices,omitempty"`
	TextAnswers      map[string]string `json:"text_answers,omitempty"`
	Notes            map[string]string `json:"notes,omitempty"`
	SummaryNote      string            `json:"summary_note,omitempty"`
	SubmittedAt      string            `json:"submitted_at,omitempty"`
	State            string            `json:"state,omitempty"`
}

// FeedbackEvent is one immutable submission event stored in
// .alva-deck/feedback/events/<id>/<seq>.json.
type FeedbackEvent struct {
	Seq              uint64            `json:"seq"`
	ArtifactID       string            `json:"artifact_id"`
	ArtifactRevision uint64            `json:"artifact_revision,omitempty"`
	ArtifactSHA256   string            `json:"artifact_sha256,omitempty"`
	Choices          map[string]string `json:"choices,omitempty"`
	TextAnswers      map[string]string `json:"text_answers,omitempty"`
	Notes            map[string]string `json:"notes,omitempty"`
	SummaryNote      string            `json:"summary_note,omitempty"`
	SubmittedAt      string            `json:"submitted_at"`
	State            string            `json:"state"`
}

// WaiterLease records an active agent waiter in .alva-deck/feedback/<id>.agent.json.
type WaiterLease struct {
	WaiterID       string `json:"waiter_id"`
	MinSeq         uint64 `json:"min_seq,omitempty"`
	TargetRevision uint64 `json:"target_revision,omitempty"`
	ExpiresAt      string `json:"expires_at"`
}

// AgentFeedbackState stores agent-owned delivery, acknowledgement, apply
// watermarks, and the active waiter lease in .alva-deck/feedback/<id>.agent.json.
type AgentFeedbackState struct {
	ArtifactID   string       `json:"artifact_id"`
	DeliveredSeq uint64       `json:"delivered_seq,omitempty"`
	AckedSeq     uint64       `json:"acked_seq,omitempty"`
	AckedBy      string       `json:"acked_by,omitempty"`
	AckedAt      string       `json:"acked_at,omitempty"`
	AppliedSeq   uint64       `json:"applied_seq,omitempty"`
	AppliedBy    string       `json:"applied_by,omitempty"`
	AppliedAt    string       `json:"applied_at,omitempty"`
	Waiter       *WaiterLease `json:"waiter,omitempty"`
}

// FeedbackEnvelope is the prompt-injection-safe structured JSON envelope
// (`artideck.feedback.v2`) containing only IDs, hashes, revisions, and bounded
// user-entered annotations (never raw interpolated untrusted artifact titles or labels).
type FeedbackEnvelope struct {
	Schema           string            `json:"schema"`
	ArtifactID       string            `json:"artifact_id"`
	ArtifactRevision uint64            `json:"artifact_revision,omitempty"`
	ArtifactSHA256   string            `json:"artifact_sha256,omitempty"`
	Seq              uint64            `json:"seq"`
	Choices          map[string]string `json:"choices,omitempty"`
	TextAnswers      map[string]string `json:"text_answers,omitempty"`
	Notes            map[string]string `json:"notes,omitempty"`
	SummaryNote      string            `json:"summary_note,omitempty"`
	SubmittedAt      string            `json:"submitted_at"`
	State            string            `json:"state"`
}

// WaitRequest configures WaitFeedback.
type WaitRequest struct {
	Root           string
	ArtifactID     string
	MinSeq         uint64
	TargetRevision uint64
	TimeoutMS      int
	AutoAck        bool
	WaiterID       string
	By             string
}

// WaitResult is returned by WaitFeedback and MCP deck_wait_feedback.
type WaitResult struct {
	Status     string            `json:"status"` // submitted | timeout
	ArtifactID string            `json:"artifact_id"`
	LatestSeq  uint64            `json:"latest_seq"`
	AckedSeq   uint64            `json:"acked_seq,omitempty"`
	AppliedSeq uint64            `json:"applied_seq,omitempty"`
	Event      *FeedbackEvent    `json:"event,omitempty"`
	Summary    string            `json:"summary,omitempty"`
	Envelope   *FeedbackEnvelope `json:"envelope,omitempty"`
}

// ArtifactSummary is the compact listing item returned by List.
type ArtifactSummary struct {
	ID            string `json:"id"`
	Kind          string `json:"kind"`
	Title         string `json:"title"`
	Summary       string `json:"summary,omitempty"`
	UpdatedAt     string `json:"updated_at,omitempty"`
	Revision      uint64 `json:"revision,omitempty"`
	ContentSHA256 string `json:"content_sha256,omitempty"`
	Submitted     bool   `json:"submitted"`
	SubmittedAt   string `json:"submitted_at,omitempty"`
	LatestSeq     uint64 `json:"latest_seq,omitempty"`
	AckedSeq      uint64 `json:"acked_seq,omitempty"`
	AppliedSeq    uint64 `json:"applied_seq,omitempty"`
}

// ComputeArtifactSHA256 returns a deterministic SHA-256 hex digest over the
// artifact's semantic content, ignoring mutable metadata (revision, hash, updated_at).
func ComputeArtifactSHA256(a Artifact) string {
	norm := a
	norm.UpdatedAt = ""
	norm.Revision = 0
	norm.ContentSHA256 = ""
	norm.ExpectedRevision = 0
	raw, _ := json.Marshal(norm)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// Validate checks artifact structure and kind-specific invariants.
func (a Artifact) Validate() error {
	if !ValidID(a.ID) {
		return fmt.Errorf("%w: %q", ErrInvalidID, a.ID)
	}
	if strings.TrimSpace(a.Title) == "" {
		return errors.New("artifact title required")
	}
	switch a.Kind {
	case KindArtboard:
		if len(a.Groups) == 0 {
			return errors.New("artboard requires at least one option group")
		}
		seenGroups := map[string]bool{}
		for _, g := range a.Groups {
			if strings.TrimSpace(g.ID) == "" || seenGroups[g.ID] {
				return fmt.Errorf("invalid or duplicate group id %q", g.ID)
			}
			seenGroups[g.ID] = true
			if len(g.Options) == 0 {
				return fmt.Errorf("group %q requires at least one option", g.ID)
			}
			seenOpts := map[string]bool{}
			for _, o := range g.Options {
				if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.Label) == "" || seenOpts[o.ID] {
					return fmt.Errorf("invalid or duplicate option id %q in group %q", o.ID, g.ID)
				}
				seenOpts[o.ID] = true
			}
		}
	case KindDecision:
		if len(a.Sections) == 0 && len(a.Questions) == 0 {
			return errors.New("decision requires at least one section or question")
		}
		seenQ := map[string]bool{}
		for _, q := range a.Questions {
			if strings.TrimSpace(q.ID) == "" || strings.TrimSpace(q.Prompt) == "" || seenQ[q.ID] {
				return fmt.Errorf("invalid or duplicate question id %q", q.ID)
			}
			seenQ[q.ID] = true
			seenOpts := map[string]bool{}
			for _, o := range q.Options {
				if strings.TrimSpace(o.ID) == "" || strings.TrimSpace(o.Label) == "" || seenOpts[o.ID] {
					return fmt.Errorf("invalid or duplicate option %q in question %q", o.ID, q.ID)
				}
				seenOpts[o.ID] = true
			}
		}
	case KindWhiteboard:
		if len(a.Nodes) == 0 {
			return errors.New("whiteboard requires at least one node")
		}
		seenNodes := map[string]bool{}
		for _, n := range a.Nodes {
			if strings.TrimSpace(n.ID) == "" || strings.TrimSpace(n.Label) == "" || seenNodes[n.ID] {
				return fmt.Errorf("invalid or duplicate node id %q", n.ID)
			}
			seenNodes[n.ID] = true
		}
		for _, e := range a.Edges {
			if strings.TrimSpace(e.From) == "" || strings.TrimSpace(e.To) == "" {
				return errors.New("whiteboard edge requires from and to")
			}
		}
	case KindReport:
		if len(a.Metrics) == 0 && len(a.Checks) == 0 {
			return errors.New("report requires at least one metric or check")
		}
		seenChecks := map[string]bool{}
		for _, ch := range a.Checks {
			if strings.TrimSpace(ch.ID) == "" || strings.TrimSpace(ch.Name) == "" || seenChecks[ch.ID] {
				return fmt.Errorf("invalid or duplicate check id %q", ch.ID)
			}
			seenChecks[ch.ID] = true
			switch ch.Status {
			case "pass", "warn", "fail":
			default:
				return fmt.Errorf("invalid check status %q for %q", ch.Status, ch.ID)
			}
		}
	default:
		return fmt.Errorf("unsupported artifact kind %q", a.Kind)
	}
	return nil
}

// KindLabel returns the concise Chinese display name for an artifact kind.
func KindLabel(kind string) string {
	switch kind {
	case KindArtboard:
		return "画板"
	case KindDecision:
		return "决策"
	case KindWhiteboard:
		return "白板"
	case KindReport:
		return "报告"
	default:
		return kind
	}
}

func truncateRunes(s string, maxLen int) string {
	r := []rune(strings.TrimSpace(s))
	if len(r) <= maxLen {
		return string(r)
	}
	return string(r[:maxLen])
}

func sanitizeMap(m map[string]string, maxEntries, maxValLen int) map[string]string {
	if len(m) == 0 {
		return nil
	}
	keys := sortedKeys(m)
	out := make(map[string]string, min(len(keys), maxEntries))
	for _, k := range keys {
		if len(out) >= maxEntries {
			break
		}
		ck := truncateRunes(k, 128)
		cv := truncateRunes(m[k], maxValLen)
		if ck == "" || cv == "" {
			continue
		}
		out[ck] = cv
	}
	if len(out) == 0 {
		return nil
	}
	return out
}

// FormatFeedbackEnvelope builds the prompt-injection-safe `artideck.feedback.v2`
// JSON envelope containing IDs, revisions, hashes, and bounded user annotations.
// Untrusted artifact titles and option labels are intentionally excluded.
func FormatFeedbackEnvelope(ev FeedbackEvent) (string, FeedbackEnvelope) {
	state := ev.State
	if state == "" {
		state = FeedbackStatePending
	}
	env := FeedbackEnvelope{
		Schema:           FeedbackEnvelopeSchema,
		ArtifactID:       ev.ArtifactID,
		ArtifactRevision: ev.ArtifactRevision,
		ArtifactSHA256:   ev.ArtifactSHA256,
		Seq:              ev.Seq,
		Choices:          sanitizeMap(ev.Choices, MaxFeedbackEntries, 256),
		TextAnswers:      sanitizeMap(ev.TextAnswers, MaxFeedbackEntries, MaxFeedbackAnnotationLen),
		Notes:            sanitizeMap(ev.Notes, MaxFeedbackEntries, MaxFeedbackAnnotationLen),
		SummaryNote:      truncateRunes(ev.SummaryNote, MaxFeedbackAnnotationLen),
		SubmittedAt:      ev.SubmittedAt,
		State:            state,
	}
	raw, _ := json.MarshalIndent(env, "", "  ")
	return string(raw), env
}

// FormatFeedbackSummary produces a concise, human-readable summary string
// suitable for staging into an Agent Composer prompt.
func FormatFeedbackSummary(a Artifact, fb Feedback) string {
	title := strings.TrimSpace(a.Title)
	if title == "" {
		title = fb.ArtifactID
	}
	var parts []string
	usedChoices := map[string]bool{}
	usedTexts := map[string]bool{}
	usedNotes := map[string]bool{}

	switch a.Kind {
	case KindArtboard:
		for _, g := range a.Groups {
			if chosen := strings.TrimSpace(fb.Choices[g.ID]); chosen != "" {
				usedChoices[g.ID] = true
				label := chosen
				for _, o := range g.Options {
					if o.ID == chosen {
						label = fmt.Sprintf("%s (%s)", o.Label, o.ID)
						break
					}
				}
				name := g.Title
				if name == "" {
					name = g.ID
				}
				parts = append(parts, fmt.Sprintf("%s → %s", name, label))
			}
		}
	case KindDecision:
		for _, q := range a.Questions {
			var qParts []string
			if chosen := strings.TrimSpace(fb.Choices[q.ID]); chosen != "" {
				usedChoices[q.ID] = true
				label := chosen
				for _, o := range q.Options {
					if o.ID == chosen {
						label = fmt.Sprintf("%s (%s)", o.Label, o.ID)
						break
					}
				}
				qParts = append(qParts, label)
			}
			if txt := strings.TrimSpace(fb.TextAnswers[q.ID]); txt != "" {
				usedTexts[q.ID] = true
				qParts = append(qParts, txt)
			}
			if len(qParts) > 0 {
				parts = append(parts, fmt.Sprintf("%s → %s", q.ID, strings.Join(qParts, "；")))
			}
		}
	case KindWhiteboard:
		for _, n := range a.Nodes {
			if note := strings.TrimSpace(fb.Notes[n.ID]); note != "" {
				usedNotes[n.ID] = true
				parts = append(parts, fmt.Sprintf("%s：%s", n.Label, note))
			}
		}
	case KindReport:
		for _, ch := range a.Checks {
			if note := strings.TrimSpace(fb.Notes[ch.ID]); note != "" {
				usedNotes[ch.ID] = true
				parts = append(parts, fmt.Sprintf("%s：%s", ch.Name, note))
			}
		}
	}

	for _, k := range sortedKeys(fb.Choices) {
		if !usedChoices[k] {
			if v := strings.TrimSpace(fb.Choices[k]); v != "" {
				parts = append(parts, fmt.Sprintf("%s → %s", k, v))
			}
		}
	}
	for _, k := range sortedKeys(fb.TextAnswers) {
		if !usedTexts[k] {
			if v := strings.TrimSpace(fb.TextAnswers[k]); v != "" {
				parts = append(parts, fmt.Sprintf("%s：%s", k, v))
			}
		}
	}
	for _, k := range sortedKeys(fb.Notes) {
		if !usedNotes[k] {
			if v := strings.TrimSpace(fb.Notes[k]); v != "" {
				parts = append(parts, fmt.Sprintf("%s：%s", k, v))
			}
		}
	}

	body := strings.Join(parts, "；")
	note := strings.TrimSpace(fb.SummaryNote)
	switch {
	case body != "" && note != "":
		return fmt.Sprintf("协作工件反馈（%s）：%s（批注：%s）", title, body, note)
	case body != "":
		return fmt.Sprintf("协作工件反馈（%s）：%s", title, body)
	case note != "":
		return fmt.Sprintf("协作工件反馈（%s）：%s", title, note)
	default:
		return fmt.Sprintf("协作工件反馈（%s）：已确认", title)
	}
}

func sortedKeys(m map[string]string) []string {
	if len(m) == 0 {
		return nil
	}
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}
