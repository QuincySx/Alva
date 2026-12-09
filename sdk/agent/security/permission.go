package security

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"reflect"
	"sort"
	"sync"
	"unicode/utf8"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

type PermissionMode string

const (
	Ask         PermissionMode = "ask"
	AcceptEdits PermissionMode = "accept_edits"
	Plan        PermissionMode = "plan"
)

type DecisionScope string

const (
	Once    DecisionScope = "once"
	Session DecisionScope = "session"
)

var ErrPermissionDenied = errors.New("permission denied")

// DeniedError is a pure, attributable denial (a decision, not a fault). Reason is
// model-facing text. It matches ErrPermissionDenied, but only an unwrapped
// *DeniedError may be delivered to the model as a tool result; a denial joined
// with cancellation or invalidation stays an abort.
type DeniedError struct{ Reason string }

func (err *DeniedError) Error() string    { return err.Reason }
func (*DeniedError) Is(target error) bool { return target == ErrPermissionDenied }

const (
	ReasonUserDeclined = "The user declined this tool call. Do not retry it unless the user asks; consider another approach or ask the user."
	ReasonPlanMode     = "Plan mode is on: writes are disabled. Describe the change instead of making it."
	ReasonRuleDenied   = "A permission rule denies this tool call. Consider another approach."
	ReasonPathDenied   = "The path is outside the workspace or protected. Use a path inside the workspace."
	// ReasonPathMissing and ReasonPathAccess are the model-facing failures of
	// an ordinary path problem (Recoverable); interfaces may present them in
	// their own language.
	ReasonPathMissing = "Path does not exist."
	ReasonPathAccess  = "The operating system denied access to this path."
)

// ErrTarget marks a file operation refused because of what the target is
// (symlink, directory, non-regular or oversized file): model-correctable.
var ErrTarget = errors.New("file target is unsupported")

// Recoverable turns a pure denial into the kernel's model-recoverable veto, and
// an ordinary path problem (missing, unreadable, unsupported target) into a
// model-recoverable tool failure. Everything else, including any error joined
// with cancellation or a session failure, is returned unchanged and aborts.
func Recoverable(err error) error {
	if err == nil {
		return nil
	}
	if d, ok := err.(*DeniedError); ok {
		return &abi.ToolBlockedError{Reason: d.Reason, Cause: err}
	}
	if !flatChain(err) {
		return err // a joined tree may hide a real fault next to the path problem
	}
	var session *abi.SessionError
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) || errors.As(err, &session) {
		return err
	}
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return &abi.ToolFailedError{Reason: ReasonPathMissing, Cause: err}
	case errors.Is(err, fs.ErrPermission):
		return &abi.ToolFailedError{Reason: ReasonPathAccess, Cause: err}
	case errors.Is(err, ErrTarget):
		return &abi.ToolFailedError{Reason: err.Error(), Cause: err}
	}
	return err
}

// flatChain is true when err and everything it wraps form a single chain with
// no Join node.
func flatChain(err error) bool {
	for err != nil {
		if _, multi := err.(interface{ Unwrap() []error }); multi {
			return false
		}
		next, ok := err.(interface{ Unwrap() error })
		if !ok {
			return true
		}
		err = next.Unwrap()
	}
	return true
}

func denied(reason string) error { return &DeniedError{Reason: reason} }

var ErrApprovalRequired = errors.New("approval required but no handler is available")

type ApprovalRequest struct {
	ID, SessionID, RunID, CallID, ToolName string
	Effect                                 abi.Effect
	InputSummary                           string
	ArgumentsSHA256                        string
}
type ApprovalDecision struct {
	Allowed bool
	Scope   DecisionScope
}
type ApprovalHandler interface {
	Approve(context.Context, ApprovalRequest) (ApprovalDecision, error)
}
type ApprovalFunc func(context.Context, ApprovalRequest) (ApprovalDecision, error)

func (fn ApprovalFunc) Approve(ctx context.Context, request ApprovalRequest) (ApprovalDecision, error) {
	if fn == nil {
		return ApprovalDecision{}, ErrApprovalRequired
	}
	return fn(ctx, request)
}

type PermissionManager struct {
	mu           sync.RWMutex
	mode         PermissionMode
	handler      ApprovalHandler
	cache        map[string]bool
	flights      map[string]*approvalFlight
	serial       uint64
	revision     uint64
	generation   map[string]uint64
	sessionModes map[string]PermissionMode
	rules        *PermissionRules
	rulesErr     error
}
type approvalFlight struct {
	done        chan struct{}
	err         error
	sessionID   string
	serial      uint64
	complete    bool
	invalidated bool
}

func NewPermissionManager(mode PermissionMode, handler ApprovalHandler, rules ...PermissionRules) *PermissionManager {
	manager := &PermissionManager{mode: mode, handler: handler, cache: make(map[string]bool), flights: make(map[string]*approvalFlight), generation: make(map[string]uint64), sessionModes: make(map[string]PermissionMode)}
	if len(rules) > 1 {
		manager.rulesErr = errors.New("at most one permission rules snapshot permitted")
	} else if len(rules) == 1 {
		owned := cloneRules(rules[0])
		manager.rulesErr = owned.Validate()
		manager.rules = &owned
	}
	return manager
}
func (manager *PermissionManager) Mode() PermissionMode {
	manager.mu.RLock()
	defer manager.mu.RUnlock()
	return manager.mode
}

// ModeForSession returns the trusted host's explicit per-session override or
// the base mode. This map does NOT establish ancestry or a parent grant ceiling.
func (manager *PermissionManager) ModeForSession(sessionID string) PermissionMode {
	manager.mu.RLock()
	defer manager.mu.RUnlock()
	return manager.modeForSession(sessionID)
}
func (manager *PermissionManager) modeForSession(sessionID string) PermissionMode {
	if mode, ok := manager.sessionModes[sessionID]; ok {
		return mode
	}
	return manager.mode
}

// SetSessionMode is host control, not a model tool or implicit approval.
// Products must independently approve policy changes and enforce the directly
// authorized parent's ceiling before calling it. Only this session's decisions
// and in-flight approvals are invalidated; siblings retain their authority.
func (manager *PermissionManager) SetSessionMode(sessionID string, mode PermissionMode) error {
	if sessionID == "" || len(sessionID) > 512 || !utf8.ValidString(sessionID) {
		return errors.New("invalid permission session identity")
	}
	if mode != Ask && mode != AcceptEdits && mode != Plan {
		return errors.New("unknown permission mode")
	}
	manager.mu.Lock()
	defer manager.mu.Unlock()
	if _, ok := manager.sessionModes[sessionID]; !ok && len(manager.sessionModes) >= 4096 {
		return errors.New("permission session mode budget exceeded")
	}
	manager.clearSession(sessionID)
	manager.sessionModes[sessionID] = mode
	return nil
}

// SetMode explicitly resets the complete manager policy, including all
// per-session overrides and prior cached decisions. It is not a session setter.
func (manager *PermissionManager) SetMode(mode PermissionMode) error {
	if mode != Ask && mode != AcceptEdits && mode != Plan {
		return errors.New("unknown permission mode")
	}
	manager.mu.Lock()
	manager.mode = mode
	manager.revision++
	for _, flight := range manager.flights {
		flight.invalidated = true
	}
	manager.flights = make(map[string]*approvalFlight)
	manager.cache = make(map[string]bool)
	manager.sessionModes = make(map[string]PermissionMode)
	manager.mu.Unlock()
	return nil
}
func (manager *PermissionManager) ClearSession(sessionID string) {
	manager.mu.Lock()
	defer manager.mu.Unlock()
	manager.clearSession(sessionID)
}
func (manager *PermissionManager) clearSession(sessionID string) {
	delete(manager.sessionModes, sessionID)
	manager.generation[sessionID]++
	prefix := fmt.Sprintf("%d:%s:", len(sessionID), sessionID)
	for key := range manager.cache {
		if len(key) >= len(prefix) && key[:len(prefix)] == prefix {
			delete(manager.cache, key)
		}
	}
	for key, flight := range manager.flights {
		if flight.sessionID == sessionID {
			flight.invalidated = true
			delete(manager.flights, key)
		}
	}
}
func (manager *PermissionManager) Authorize(ctx context.Context, request ApprovalRequest) error {
	return manager.authorize(ctx, request, nil)
}

func (manager *PermissionManager) authorize(ctx context.Context, request ApprovalRequest, operations map[string][]string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if request.SessionID == "" || request.ToolName == "" {
		return errors.New("approval session/tool identity missing")
	}
	for _, value := range []string{request.ID, request.SessionID, request.RunID, request.CallID, request.ToolName, request.Effect.Description} {
		if !utf8.ValidString(value) {
			return errors.New("approval identity/effect must be valid UTF-8")
		}
	}
	for _, claim := range request.Effect.Resources {
		if !utf8.ValidString(claim.Resource) {
			return errors.New("approval resource must be valid UTF-8")
		}
	}
	if len(request.InputSummary) > 256<<10 || !utf8.ValidString(request.InputSummary) {
		return errors.New("approval input summary must be valid UTF-8 within 256 KiB")
	}
	if request.ArgumentsSHA256 != "" {
		decoded, err := hex.DecodeString(request.ArgumentsSHA256)
		if err != nil || len(decoded) != sha256.Size {
			return errors.New("invalid approval arguments hash")
		}
	}
	if manager.rulesErr != nil {
		return errors.Join(ErrPermissionDenied, manager.rulesErr)
	}
	manager.mu.RLock()
	mode, handler, revision := manager.modeForSession(request.SessionID), manager.handler, manager.revision
	generation := manager.generation[request.SessionID]
	key := fmt.Sprintf("%d:%s:%s:%s", len(request.SessionID), request.SessionID, request.Effect.Kind, request.ToolName)
	cached, exists := manager.cache[key]
	manager.mu.RUnlock()
	if mode != Ask && mode != AcceptEdits && mode != Plan {
		return ErrPermissionDenied
	}
	if mode == Plan && request.Effect.Kind != abi.EffectRead {
		return denied(ReasonPlanMode)
	}
	explicitAsk := request.Effect.Billable
	if manager.rules != nil {
		for name, inputs := range operations {
			for _, input := range inputs {
				if decision, matched := manager.rules.Match(name, truncateUTF8(input, 4<<10)); matched {
					switch decision {
					case RulesDeny:
						return denied(ReasonRuleDenied)
					case RulesAsk:
						explicitAsk = true
					}
				}
			}
		}
		decision, matched := manager.rules.Match(request.ToolName, request.InputSummary)
		if matched {
			switch decision {
			case RulesDeny:
				return denied(ReasonRuleDenied)
			case RulesAllow:
				if !explicitAsk {
					return nil
				}
			case RulesAsk:
				explicitAsk = true
			}
		}
	}
	if !explicitAsk && (request.Effect.Kind == abi.EffectRead || (mode == AcceptEdits && request.Effect.Kind == abi.EffectWrite)) {
		return nil
	}
	if exists && !explicitAsk {
		if cached {
			return nil
		}
		return denied(ReasonUserDeclined)
	}
	if nilImplementation(handler) {
		return ErrApprovalRequired
	}
	request.Effect.Resources = append([]abi.ResourceClaim(nil), request.Effect.Resources...)
	flightKey := ""
	var flight *approvalFlight
	// Requests without actual execution identity remain usable for standalone
	// session policy, but never gain invocation-scoped reuse authority.
	if request.RunID != "" && request.CallID != "" {
		flightKey = approvalFingerprint(request)
		manager.mu.Lock()
		if manager.revision != revision || manager.generation[request.SessionID] != generation {
			manager.mu.Unlock()
			return ErrPermissionDenied
		}
		if existing := manager.flights[flightKey]; existing != nil {
			manager.mu.Unlock()
			select {
			case <-ctx.Done():
				return ctx.Err()
			case <-existing.done:
				if err := ctx.Err(); err != nil {
					return err
				}
				manager.mu.RLock()
				valid := !existing.invalidated && manager.revision == revision && manager.generation[request.SessionID] == generation
				manager.mu.RUnlock()
				if !valid {
					return ErrPermissionDenied
				}
				return existing.err
			}
		}
		if len(manager.flights) >= 4096 {
			oldestKey := ""
			oldest := uint64(^uint64(0))
			for candidate, value := range manager.flights {
				if value.complete && value.serial < oldest {
					oldestKey, oldest = candidate, value.serial
				}
			}
			if oldestKey == "" {
				manager.mu.Unlock()
				return errors.New("approval invocation budget exceeded")
			}
			delete(manager.flights, oldestKey)
		}
		manager.serial++
		flight = &approvalFlight{done: make(chan struct{}), sessionID: request.SessionID, serial: manager.serial}
		manager.flights[flightKey] = flight
		manager.mu.Unlock()
	}
	flightSettled := false
	if flight != nil {
		defer func() {
			if flightSettled {
				return
			}
			manager.mu.Lock()
			flight.err = errors.New("approval handler panicked")
			flight.complete = true
			if manager.flights[flightKey] == flight {
				delete(manager.flights, flightKey)
			}
			close(flight.done)
			manager.mu.Unlock()
		}()
	}
	decision, approvalErr := handler.Approve(ctx, request)
	approvalErr = errors.Join(approvalErr, ctx.Err())
	if approvalErr == nil && decision.Scope != Once && decision.Scope != Session {
		approvalErr = errors.New("invalid approval decision scope")
	}
	manager.mu.Lock()
	invalidated := manager.revision != revision || manager.generation[request.SessionID] != generation || (flight != nil && (flight.invalidated || manager.flights[flightKey] != flight))
	if invalidated {
		approvalErr = errors.Join(approvalErr, ErrPermissionDenied)
	}
	if approvalErr == nil && decision.Scope == Session && !request.Effect.Billable {
		manager.cache[key] = decision.Allowed
	}
	if approvalErr == nil && !decision.Allowed {
		approvalErr = denied(ReasonUserDeclined)
	}
	if flight != nil {
		flight.err = approvalErr
		flight.complete = true
		if approvalErr != nil && !errors.Is(approvalErr, ErrPermissionDenied) {
			if manager.flights[flightKey] == flight {
				delete(manager.flights, flightKey)
			}
		}
		close(flight.done)
		flightSettled = true
	}
	manager.mu.Unlock()
	return approvalErr
}

func approvalFingerprint(request ApprovalRequest) string {
	effect := request.Effect
	effect.Resources = append([]abi.ResourceClaim(nil), effect.Resources...)
	sort.Slice(effect.Resources, func(i, j int) bool {
		if effect.Resources[i].Resource == effect.Resources[j].Resource {
			return effect.Resources[i].Access < effect.Resources[j].Access
		}
		return effect.Resources[i].Resource < effect.Resources[j].Resource
	})
	encoded, _ := json.Marshal(struct {
		SessionID, RunID, CallID, ToolName string
		InputSummary, ArgumentsSHA256      string
		Effect                             abi.Effect
	}{request.SessionID, request.RunID, request.CallID, request.ToolName, request.InputSummary, request.ArgumentsSHA256, effect})
	hash := sha256.Sum256(encoded)
	return hex.EncodeToString(hash[:])
}

func nilImplementation(value any) bool {
	if value == nil {
		return true
	}
	reflected := reflect.ValueOf(value)
	switch reflected.Kind() {
	case reflect.Chan, reflect.Func, reflect.Interface, reflect.Map, reflect.Pointer, reflect.Slice:
		return reflected.IsNil()
	default:
		return false
	}
}
