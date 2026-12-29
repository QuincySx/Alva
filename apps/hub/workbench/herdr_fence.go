package workbench

import (
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"
	"time"
)

var (
	// ErrHerdrTerminalNotLive is returned when a fenced herdr-core write targets
	// a terminal whose daemon state is not "live".
	ErrHerdrTerminalNotLive = errors.New("herdr terminal is not live; fenced write refused")

	// ErrHerdrIdentityMismatch is returned when the expected herdr-core terminal
	// identity is missing or no longer matches the live daemon identity.
	ErrHerdrIdentityMismatch = errors.New("herdr terminal identity mismatch; fenced write refused")

	// ErrHerdrShellFallback is returned when an automated write expected an agent
	// CLI in the foreground, but herdr-core reports an interactive shell instead.
	ErrHerdrShellFallback = errors.New("herdr foreground fell back to interactive shell; fenced write refused")

	// ErrHerdrForegroundMismatch is returned when herdr-core cannot confirm the
	// expected foreground process (for example, empty telemetry or exact-match drift).
	ErrHerdrForegroundMismatch = errors.New("herdr foreground process mismatch; fenced write refused")
)

var defaultInteractiveShells = []string{"zsh", "bash", "sh", "fish", "nu", "pwsh"}

// HerdrTerminalSnapshot carries daemon-reported herdr-core metadata for a
// terminal. Because local `hc attach <name>` hides the remote/daemon process
// tree from tcgetpgrp, automated writes and idle checks fence against this
// snapshot instead of the local attach client's pgid.
type HerdrTerminalSnapshot struct {
	Identity       string
	CoreName       string
	State          string // expected "live" for an active terminal
	ForegroundName string // herdr-core Foreground.Name (e.g. "claude", "codex", "zsh")
	StatusState    string // herdr-core Status.State (e.g. "idle", "working", "blocked")
	StatusTitle    string // herdr-core Status.Title
	StatusApp      string // herdr-core Status.App
	Title          string // terminal screen title
	CommandPainted bool   // true when the TUI composer/prompt is painted on screen
	MinQuiescence  time.Duration
}

// HerdrSnapshotFromTerminal builds a HerdrTerminalSnapshot from a herdr.Terminal
// summary plus optional foreground and status title metadata.
func HerdrSnapshotFromTerminal(t Terminal, state, foregroundName, statusTitle string) HerdrTerminalSnapshot {
	return HerdrTerminalSnapshot{
		Identity:       t.Identity,
		CoreName:       t.CoreName,
		State:          state,
		ForegroundName: foregroundName,
		StatusState:    t.Status,
		StatusTitle:    statusTitle,
		Title:          t.Title,
	}
}

// HerdrFencePolicy configures identity and foreground process checks for
// automated writes sent to a herdr-core managed terminal.
type HerdrFencePolicy struct {
	// InteractiveShells overrides the default shell list (zsh, bash, sh, fish,
	// nu, pwsh) when non-empty.
	InteractiveShells []string

	// RequireExactForeground rejects any foreground name that differs from
	// expectedForeground (after binary-name normalization), not only fallback
	// to an interactive shell.
	RequireExactForeground bool

	// RejectEmptyForeground refuses writes when expectedForeground is a
	// non-shell process and live.ForegroundName is empty.
	RejectEmptyForeground bool
}

// DefaultHerdrFencePolicy returns the fail-closed default fence policy used by
// FencedHerdrWrite.
func DefaultHerdrFencePolicy() HerdrFencePolicy {
	return HerdrFencePolicy{
		InteractiveShells:     slices.Clone(defaultInteractiveShells),
		RejectEmptyForeground: true,
	}
}

// IsInteractiveShell reports whether name resolves to a configured interactive
// shell binary (stripping paths, leading login-shell '-', and '.exe').
func (p HerdrFencePolicy) IsInteractiveShell(name string) bool {
	norm := normalizeProcessName(name)
	if norm == "" {
		return false
	}
	shells := p.InteractiveShells
	if len(shells) == 0 {
		shells = defaultInteractiveShells
	}
	for _, s := range shells {
		if normalizeProcessName(s) == norm {
			return true
		}
	}
	return false
}

// Check verifies that live matches expectedIdentity, is in the "live" state,
// and has not drifted from expectedForeground back to an interactive shell.
func (p HerdrFencePolicy) Check(expectedIdentity, expectedForeground string, live HerdrTerminalSnapshot) error {
	if strings.ToLower(strings.TrimSpace(live.State)) != "live" {
		return fmt.Errorf("%w: state=%q", ErrHerdrTerminalNotLive, strings.TrimSpace(live.State))
	}
	wantID := strings.TrimSpace(expectedIdentity)
	liveID := strings.TrimSpace(live.Identity)
	if wantID == "" || liveID == "" || liveID != wantID {
		return fmt.Errorf("%w: expected=%q live=%q", ErrHerdrIdentityMismatch, wantID, liveID)
	}

	wantFG := normalizeProcessName(expectedForeground)
	if wantFG == "" {
		return nil
	}
	liveFG := normalizeProcessName(live.ForegroundName)
	wantIsShell := p.IsInteractiveShell(wantFG)

	if liveFG == "" {
		if p.RejectEmptyForeground && !wantIsShell {
			return fmt.Errorf("%w: expected=%q live=\"\"", ErrHerdrForegroundMismatch, wantFG)
		}
		if p.RequireExactForeground {
			return fmt.Errorf("%w: expected=%q live=\"\"", ErrHerdrForegroundMismatch, wantFG)
		}
		return nil
	}

	if !wantIsShell && p.IsInteractiveShell(liveFG) {
		return fmt.Errorf("%w: expected=%q live=%q", ErrHerdrShellFallback, wantFG, liveFG)
	}

	if p.RequireExactForeground && liveFG != wantFG {
		return fmt.Errorf("%w: expected=%q live=%q", ErrHerdrForegroundMismatch, wantFG, liveFG)
	}

	return nil
}

// FencedWrite checks live against this policy before invoking writeFn.
func (p HerdrFencePolicy) FencedWrite(expectedIdentity, expectedForeground string, live HerdrTerminalSnapshot, payload []byte, writeFn func([]byte) error) error {
	if err := p.Check(expectedIdentity, expectedForeground, live); err != nil {
		return err
	}
	if writeFn == nil {
		return errors.New("write callback is nil")
	}
	return writeFn(payload)
}

// FencedHerdrWrite enforces DefaultHerdrFencePolicy before delivering automated
// input to a herdr-core terminal.
func FencedHerdrWrite(expectedIdentity, expectedForeground string, live HerdrTerminalSnapshot, payload []byte, writeFn func([]byte) error) error {
	return DefaultHerdrFencePolicy().FencedWrite(expectedIdentity, expectedForeground, live, payload, writeFn)
}

// EvaluateHerdrIdle bridges herdr-core's native StatusState/StatusTitle metadata
// and any OSC 7501 sequences in vtChunk into EvaluateTUIIdle.
func EvaluateHerdrIdle(live HerdrTerminalSnapshot, vtChunk string, quietFor time.Duration, overlayBlocking, holdsDraft bool) TUIIdleVerdict {
	if state := strings.ToLower(strings.TrimSpace(live.State)); state != "" && state != "live" {
		return TUIIdleBlocked
	}

	oscStatus, hasOSC := ParseOSC7501(vtChunk)
	herdrState := normalizeHerdrStatusState(live.StatusState)

	title := strings.TrimSpace(live.StatusTitle)
	if title == "" {
		title = strings.TrimSpace(live.Title)
	}
	titleState := inferHerdrTitleState(title)
	explicitIdleTitle := isExplicitHerdrIdleTitle(title) && titleState == ProgramStateUnknown

	// Safety-first state merge: any authoritative blocking state beats working,
	// and working beats stale idle across herdr-core StatusState and OSC 7501.
	mergedHook := mergeProgramStates(herdrState, oscStatus.State)
	if mergedHook == ProgramStateUnknown && !hasOSC && titleState != ProgramStateUnknown {
		mergedHook = titleState
	}

	ev := TUIIdleEvidence{
		HookState:          mergedHook,
		OSCStatus:          oscStatus,
		QuietFor:           quietFor,
		MinQuiescence:      live.MinQuiescence,
		CommandPainted:     live.CommandPainted,
		ExplicitIdleTitle:  explicitIdleTitle,
		OverlayBlocking:    overlayBlocking,
		ComposerHoldsDraft: holdsDraft,
	}
	return EvaluateTUIIdle(ev)
}

func normalizeProcessName(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	s = strings.ReplaceAll(s, "\\", "/")
	s = path.Base(s)
	s = strings.TrimLeft(s, "-")
	s = strings.ToLower(strings.TrimSpace(s))
	s = strings.TrimSuffix(s, ".exe")
	if s == "." || s == "/" {
		return ""
	}
	return s
}

func normalizeHerdrStatusState(raw string) ProgramStatusState {
	if st := normalizeProgramState(raw); st != ProgramStateUnknown {
		return st
	}
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "blocked", "error", "failed", "waiting", "attention", "needs_approval", "confirm":
		return ProgramStatePermission
	case "needs_input", "asking":
		return ProgramStateQuestion
	case "live", "unknown", "":
		return ProgramStateUnknown
	default:
		return ProgramStateUnknown
	}
}

func isBlockingProgramState(st ProgramStatusState) bool {
	switch st {
	case ProgramStatePermission, ProgramStateQuestion, ProgramStateAuth:
		return true
	default:
		return false
	}
}

func mergeProgramStates(herdrState, oscState ProgramStatusState) ProgramStatusState {
	if isBlockingProgramState(oscState) {
		return oscState
	}
	if isBlockingProgramState(herdrState) {
		return herdrState
	}
	if oscState == ProgramStateWorking || herdrState == ProgramStateWorking {
		return ProgramStateWorking
	}
	if herdrState != ProgramStateUnknown {
		return herdrState
	}
	return oscState
}

func inferHerdrTitleState(title string) ProgramStatusState {
	lower := strings.ToLower(strings.TrimSpace(title))
	if lower == "" {
		return ProgramStateUnknown
	}
	switch {
	case strings.Contains(lower, "approve"),
		strings.Contains(lower, "approval"),
		strings.Contains(lower, "permission"),
		strings.Contains(lower, "confirm"):
		return ProgramStatePermission
	case strings.Contains(lower, "sign in"),
		strings.Contains(lower, "login"),
		strings.Contains(lower, "authenticate"),
		strings.Contains(lower, "oauth"):
		return ProgramStateAuth
	case strings.Contains(lower, "working"),
		strings.Contains(lower, "thinking"),
		strings.Contains(lower, "running"),
		strings.Contains(lower, "generating"),
		strings.ContainsAny(title, "⠋⠙⠹⠸⠼⠴⠦⠧⠇⠏"):
		return ProgramStateWorking
	default:
		return ProgramStateUnknown
	}
}

func isExplicitHerdrIdleTitle(title string) bool {
	lower := strings.ToLower(strings.TrimSpace(title))
	if lower == "" {
		return false
	}
	switch lower {
	case "idle", "ready", "done", "ready for input", "waiting for input":
		return true
	}
	for _, token := range []string{"idle", "ready", "ready for input", "waiting for input"} {
		if strings.HasSuffix(lower, " "+token) ||
			strings.HasSuffix(lower, "- "+token) ||
			strings.HasSuffix(lower, "· "+token) ||
			strings.HasSuffix(lower, "— "+token) ||
			strings.HasSuffix(lower, ": "+token) ||
			strings.Contains(lower, "("+token+")") ||
			strings.Contains(lower, "["+token+"]") {
			return true
		}
	}
	return false
}
