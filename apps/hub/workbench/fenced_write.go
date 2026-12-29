package workbench

import (
	"errors"
	"fmt"
	"strings"
	"time"
)

// ErrForegroundPGIDMismatch is returned by FencedWrite when the terminal's
// live foreground process group no longer matches the expected Agent pgid
// (for example, the CLI agent exited back to an interactive shell).
var ErrForegroundPGIDMismatch = errors.New("terminal foreground pgid changed; fenced write refused")

// FencedWrite checks liveFGPGID against expectedFGPGID before invoking writeFn.
// Passing expectedFGPGID <= 0 disables the fence (explicit raw shell writes).
func FencedWrite(expectedFGPGID, liveFGPGID int, payload []byte, writeFn func([]byte) error) error {
	if expectedFGPGID > 0 && liveFGPGID != expectedFGPGID {
		return fmt.Errorf("%w: expected=%d live=%d", ErrForegroundPGIDMismatch, expectedFGPGID, liveFGPGID)
	}
	if writeFn == nil {
		return errors.New("write callback is nil")
	}
	return writeFn(payload)
}

// ProgramStatusState represents the normalized OSC 7501 program state emitted
// by modern coding CLIs (Claude Code, Codex, Pi, OpenCode, Antigravity, etc.).
type ProgramStatusState string

const (
	ProgramStateUnknown    ProgramStatusState = ""
	ProgramStateWorking    ProgramStatusState = "working"
	ProgramStateIdle       ProgramStatusState = "idle"
	ProgramStatePermission ProgramStatusState = "permission"
	ProgramStateQuestion   ProgramStatusState = "question"
	ProgramStateAuth       ProgramStatusState = "auth"
)

// ProgramStatus holds parsed OSC 7501 metadata from terminal output.
type ProgramStatus struct {
	State    ProgramStatusState `json:"state"`
	Summary  string             `json:"summary,omitempty"`
	Progress int                `json:"progress,omitempty"` // 0..100 when reported
	Raw      string             `json:"raw,omitempty"`
}

// ParseOSC7501 scans a terminal output chunk for the latest OSC 7501 sequence:
//
//	ESC ] 7501 ; <key=val;...> (BEL | ESC \)
//
// Returns the last parsed status and true if any OSC 7501 frame was present.
func ParseOSC7501(chunk string) (ProgramStatus, bool) {
	const prefix = "\x1b]7501;"
	idx := strings.LastIndex(chunk, prefix)
	if idx < 0 {
		return ProgramStatus{}, false
	}
	rest := chunk[idx+len(prefix):]
	end := -1
	if bel := strings.IndexByte(rest, '\a'); bel >= 0 {
		end = bel
	}
	if st := strings.Index(rest, "\x1b\\"); st >= 0 && (end < 0 || st < end) {
		end = st
	}
	if end < 0 {
		return ProgramStatus{}, false
	}
	body := strings.TrimSpace(rest[:end])
	if body == "?" || body == "" {
		return ProgramStatus{}, false
	}
	status := ProgramStatus{Raw: body}
	for _, part := range strings.Split(body, ";") {
		part = strings.TrimSpace(part)
		if part == "" {
			continue
		}
		k, v, hasEq := strings.Cut(part, "=")
		if !hasEq {
			if status.State == ProgramStateUnknown {
				status.State = normalizeProgramState(part)
			}
			continue
		}
		k = strings.ToLower(strings.TrimSpace(k))
		v = strings.TrimSpace(v)
		switch k {
		case "state", "status":
			status.State = normalizeProgramState(v)
		case "summary", "text", "message":
			status.Summary = v
		case "progress":
			var pct int
			if _, err := fmt.Sscanf(v, "%d", &pct); err == nil && pct >= 0 && pct <= 100 {
				status.Progress = pct
			}
		}
	}
	if status.State == ProgramStateUnknown {
		return ProgramStatus{}, false
	}
	return status, true
}

func normalizeProgramState(raw string) ProgramStatusState {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "working", "running", "busy", "thinking":
		return ProgramStateWorking
	case "idle", "ready", "rest", "done":
		return ProgramStateIdle
	case "permission", "approval":
		return ProgramStatePermission
	case "question", "input", "prompt":
		return ProgramStateQuestion
	case "auth", "login", "signing_in":
		return ProgramStateAuth
	default:
		return ProgramStateUnknown
	}
}

// TUIIdleEvidence aggregates multi-tier evidence for EvaluateTUIIdle instead of
// guessing readiness from raw output silence alone.
type TUIIdleEvidence struct {
	HookState          ProgramStatusState
	OSCStatus          ProgramStatus
	QuietFor           time.Duration
	MinQuiescence      time.Duration
	CommandPainted     bool
	ExplicitIdleTitle  bool
	OverlayBlocking    bool // modal/popup rejecting composer input
	ComposerHoldsDraft bool // user already typed unsent text
}

// TUIIdleVerdict describes the tiered readiness verdict.
type TUIIdleVerdict string

const (
	TUIIdleReadyStrong TUIIdleVerdict = "ready-strong"
	TUIIdleReadyWeak   TUIIdleVerdict = "ready-weak"
	TUIIdleWorking     TUIIdleVerdict = "working"
	TUIIdleBlocked     TUIIdleVerdict = "blocked"
	TUIIdlePending     TUIIdleVerdict = "pending"
)

// EvaluateTUIIdle runs Tier 0 -> Tier 3 evidence evaluation plus final input
// vetoes (overlay popup, auth login, unsent user draft).
func EvaluateTUIIdle(ev TUIIdleEvidence) TUIIdleVerdict {
	// Tier 0: authoritative Hook or OSC blocking/working state.
	state := ev.HookState
	if state == ProgramStateUnknown {
		state = ev.OSCStatus.State
	}
	switch state {
	case ProgramStatePermission, ProgramStateQuestion, ProgramStateAuth:
		return TUIIdleBlocked
	case ProgramStateWorking:
		return TUIIdleWorking
	}

	// Final input vetoes always prevent false ready verdicts.
	if ev.OverlayBlocking || ev.ComposerHoldsDraft {
		return TUIIdlePending
	}

	// Tier 1: authoritative idle via Hook, OSC 7501, or explicit idle title.
	if state == ProgramStateIdle || ev.ExplicitIdleTitle {
		return TUIIdleReadyStrong
	}

	// Tier 3: weak fallback requires BOTH output quiescence AND painted command UI.
	minQuiet := ev.MinQuiescence
	if minQuiet <= 0 {
		minQuiet = 1500 * time.Millisecond
	}
	if ev.CommandPainted && ev.QuietFor >= minQuiet {
		return TUIIdleReadyWeak
	}
	return TUIIdlePending
}
