package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"strings"
	"sync"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

const (
	artifactWaiterAckTimeout = 400 * time.Millisecond
	artifactWaiterAckPoll    = 25 * time.Millisecond
)

// ArtifactWaiterState is the minimal host-neutral waiter observation needed to
// avoid double-delivering artifact feedback when an active MCP waiter owns it.
type ArtifactWaiterState struct {
	DeliveredSeq uint64
	AckedSeq     uint64
	HasWaiter    bool
	WaiterMinSeq uint64
	WaiterExpiry time.Time
}

// ArtifactFeedbackDriver abstracts workspace artifact feedback storage and
// structured envelope formatting so apps/hub/product never imports a concrete
// artifact implementation (such as apps/artideck).
type ArtifactFeedbackDriver interface {
	ValidateArtifactID(artifactID string) error
	SaveFeedbackEnvelope(workspace string, req ArtifactFeedbackSubmitRequest) (seq uint64, envelopeJSON string, err error)
	LoadFeedbackEnvelope(workspace, artifactID string, seq uint64) (envelopeJSON string, err error)
	ReadWaiterState(workspace, artifactID string) (ArtifactWaiterState, error)
}

// ArtifactFeedbackSubmitRequest atomically persists (or references an already
// persisted) artifact feedback event and routes a host-owned structured
// envelope to an active waiter or the Alva session.
type ArtifactFeedbackSubmitRequest struct {
	SessionID        string            `json:"session_id"`
	ArtifactID       string            `json:"artifact_id"`
	Seq              uint64            `json:"seq,omitempty"`
	ArtifactRevision uint64            `json:"artifact_revision,omitempty"`
	ArtifactSHA256   string            `json:"artifact_sha256,omitempty"`
	Choices          map[string]string `json:"choices,omitempty"`
	TextAnswers      map[string]string `json:"text_answers,omitempty"`
	Notes            map[string]string `json:"notes,omitempty"`
	SummaryNote      string            `json:"summary_note,omitempty"`
	Envelope         string            `json:"envelope,omitempty"`
}

// ArtifactFeedbackSubmitResult reports how the submitted feedback was routed.
type ArtifactFeedbackSubmitResult struct {
	ArtifactID  string `json:"artifact_id"`
	Seq         uint64 `json:"seq"`
	Routed      string `json:"routed"` // "waiter" | "turn" | "interject" | "queued" | "published_but_unsent"
	Acked       bool   `json:"acked,omitempty"`
	TurnID      string `json:"turn_id,omitempty"`
	ExecutionID string `json:"execution_id,omitempty"`
	InputID     string `json:"input_id,omitempty"`
	Notice      string `json:"notice,omitempty"`
}

// Fixed-size striped mutex table prevents unbounded per-session lock map growth.
var artifactSubmitStripes [64]sync.Mutex

func artifactSessionLock(sessionID string) *sync.Mutex {
	h := fnv.New32a()
	_, _ = h.Write([]byte(sessionID))
	return &artifactSubmitStripes[h.Sum32()%uint32(len(artifactSubmitStripes))]
}

// ExternalMCPConfigJSON returns a pretty-printed upgrade-proof MCP JSON config
// snippet suitable for copying into Claude Code, Codex, Pi, or DeepSeek Harness.
func (s *PluginsService) ExternalMCPConfigJSON(ctx context.Context, id, workspace string) (string, error) {
	installed, err := s.Get(ctx, id)
	if err != nil {
		return "", err
	}
	if installed.Manifest.MCP == nil {
		return "", fmt.Errorf("%w: plugin %q does not declare an MCP server", hub.ErrInvalidPluginManifest, id)
	}
	wsArg := strings.TrimSpace(workspace)
	if wsArg == "" {
		wsArg = "."
	}
	args := []string{"plugin-exec", "--data-dir", s.dataDir, "--plugin", installed.ID, "--workspace", wsArg, "--", "mcp"}
	payload := map[string]any{
		"mcpServers": map[string]any{
			installed.Manifest.MCP.Name: map[string]any{
				"command": s.hubExecutable,
				"args":    args,
			},
		},
	}
	b, err := json.MarshalIndent(payload, "", "  ")
	if err != nil {
		return "", err
	}
	return string(b) + "\n", nil
}

// SubmitArtifactFeedback atomically saves (or validates an already saved)
// feedback event via the configured ArtifactFeedbackDriver and routes a
// host-owned JSON envelope under a per-session lock:
//  1. Active non-expired MCP waiter lease -> wait <=400ms for ack, never double-send.
//  2. Session blocked on unrelated wait/approval/question -> published_but_unsent.
//  3. Session running -> Turns.Interject (or durable Turns.Queue fallback).
//  4. Session idle -> admit next Turn via HubService.admitTurn.
func (s *HubService) SubmitArtifactFeedback(ctx context.Context, req ArtifactFeedbackSubmitRequest) (ArtifactFeedbackSubmitResult, error) {
	if s.ArtifactFeedback == nil {
		return ArtifactFeedbackSubmitResult{}, engine.ErrUnsupported
	}
	sessionID := strings.TrimSpace(req.SessionID)
	if sessionID == "" {
		return ArtifactFeedbackSubmitResult{}, errors.New("session_id is required")
	}
	if err := s.ArtifactFeedback.ValidateArtifactID(req.ArtifactID); err != nil {
		return ArtifactFeedbackSubmitResult{}, err
	}

	lock := artifactSessionLock(sessionID)
	lock.Lock()
	defer lock.Unlock()

	detail, err := s.Store.Detail(ctx, sessionID)
	if err != nil {
		return ArtifactFeedbackSubmitResult{}, err
	}
	workspace := strings.TrimSpace(detail.Session.Workspace)
	if workspace == "" {
		return ArtifactFeedbackSubmitResult{}, errors.New("session has no workspace directory")
	}

	// Step 1: Persist durably (or locate existing saved event when req.Seq > 0)
	// and construct a strictly host-owned structured envelope.
	var seq uint64
	var envelopeJSON string
	if req.Seq > 0 {
		seq = req.Seq
		envelopeJSON, err = s.ArtifactFeedback.LoadFeedbackEnvelope(workspace, req.ArtifactID, req.Seq)
		if err != nil {
			return ArtifactFeedbackSubmitResult{}, err
		}
	} else {
		seq, envelopeJSON, err = s.ArtifactFeedback.SaveFeedbackEnvelope(workspace, req)
		if err != nil {
			return ArtifactFeedbackSubmitResult{}, err
		}
	}

	prompt := "```json\n" + envelopeJSON + "\n```"

	// Step 2: Check whether a fast local waiter ALREADY delivered/acked this seq
	// (including auto_ack=false where the waiter cleared its lease after waking),
	// or an active non-expired MCP waiter lease matches this seq (prevents double-delivery).
	if state, stErr := s.ArtifactFeedback.ReadWaiterState(workspace, req.ArtifactID); stErr == nil {
		if state.AckedSeq >= seq {
			return ArtifactFeedbackSubmitResult{
				ArtifactID: req.ArtifactID,
				Seq:        seq,
				Routed:     "waiter",
				Acked:      true,
			}, nil
		}
		if state.DeliveredSeq >= seq || waiterStateMatches(state, seq, time.Now().UTC()) {
			acked := waitForArtifactAck(ctx, s.ArtifactFeedback, workspace, req.ArtifactID, seq, artifactWaiterAckTimeout)
			return ArtifactFeedbackSubmitResult{
				ArtifactID: req.ArtifactID,
				Seq:        seq,
				Routed:     "waiter",
				Acked:      acked,
			}, nil
		}
	}

	// Step 3: Never bypass an active approval, question, engine interaction, or durable wait.
	execID, running := s.Runtime.ActiveExecution(sessionID)
	if blocked, notice := s.sessionBlockedOnInteraction(ctx, sessionID, detail, running); blocked {
		return ArtifactFeedbackSubmitResult{
			ArtifactID: req.ArtifactID,
			Seq:        seq,
			Routed:     "published_but_unsent",
			Notice:     notice,
		}, nil
	}

	// Step 4: Running Turn -> Interject (with automatic durable Queue fallback inside Turns.Interject).
	if running {
		res, err := s.Turns.Interject(ctx, sessionID, execID, prompt)
		if err == nil {
			routed := "interject"
			if res.Mode == InterjectQueued {
				routed = "queued"
			}
			return ArtifactFeedbackSubmitResult{
				ArtifactID:  req.ArtifactID,
				Seq:         seq,
				Routed:      routed,
				ExecutionID: execID,
				InputID:     res.Input.ID,
				Notice:      res.Notice,
			}, nil
		}
		if !errors.Is(err, hub.ErrSessionNotRunning) {
			return ArtifactFeedbackSubmitResult{
				ArtifactID: req.ArtifactID,
				Seq:        seq,
				Routed:     "published_but_unsent",
				Notice:     err.Error(),
			}, err
		}
	}

	// Step 5: Idle session -> admit next Turn via HubService product admission.
	start, err := s.admitTurn(ctx, context.Background(), sessionID, prompt, nil, nil, nil, prompt, "")
	if err != nil {
		if errors.Is(err, hub.ErrSessionBusy) {
			item, qErr := s.Turns.Queue(ctx, sessionID, prompt)
			if qErr == nil {
				return ArtifactFeedbackSubmitResult{
					ArtifactID: req.ArtifactID,
					Seq:        seq,
					Routed:     "queued",
					InputID:    item.ID,
				}, nil
			}
		}
		return ArtifactFeedbackSubmitResult{
			ArtifactID: req.ArtifactID,
			Seq:        seq,
			Routed:     "published_but_unsent",
			Notice:     err.Error(),
		}, err
	}
	return ArtifactFeedbackSubmitResult{
		ArtifactID:  req.ArtifactID,
		Seq:         seq,
		Routed:      "turn",
		TurnID:      start.TurnID,
		ExecutionID: start.ExecutionID,
	}, nil
}

func waiterStateMatches(state ArtifactWaiterState, seq uint64, now time.Time) bool {
	if !state.HasWaiter || state.WaiterExpiry.IsZero() || !now.Before(state.WaiterExpiry) {
		return false
	}
	if state.WaiterMinSeq > 0 && seq < state.WaiterMinSeq {
		return false
	}
	return true
}

func waitForArtifactAck(ctx context.Context, driver ArtifactFeedbackDriver, workspace, artifactID string, seq uint64, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if state, err := driver.ReadWaiterState(workspace, artifactID); err == nil && state.AckedSeq >= seq {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		select {
		case <-ctx.Done():
			return false
		case <-time.After(artifactWaiterAckPoll):
		}
	}
}

func (s *HubService) sessionBlockedOnInteraction(ctx context.Context, sessionID string, detail hub.Detail, running bool) (bool, string) {
	if detail.Session.Status == engine.Waiting {
		return true, "会话正在等待挂起操作，反馈已保存"
	}
	if approvals, err := s.PendingApprovals(ctx, sessionID); err != nil {
		return true, "无法确认会话审批状态，反馈已保存"
	} else if len(approvals) > 0 {
		return true, "会话存在待审批请求，反馈已保存"
	}
	if questions, err := s.PendingQuestions(ctx, sessionID); err != nil {
		return true, "无法确认会话提问状态，反馈已保存"
	} else if len(questions) > 0 {
		return true, "会话存在待回答问题，反馈已保存"
	}
	if eng, err := s.PendingEngineInteractions(ctx, sessionID); err != nil {
		return true, "无法确认会话交互状态，反馈已保存"
	} else if len(eng) > 0 {
		return true, "会话存在待确认交互，反馈已保存"
	}
	if !running && hub.BlocksInput(detail.Session.Status) {
		return true, "会话当前无法接收新输入，反馈已保存"
	}
	return false, ""
}
