package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path/filepath"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

const (
	// DefaultAutoWakeBudget bounds how many automatic synthesis Turns a Lead may
	// receive per explicit user Turn when auto_wake_lead is enabled.
	DefaultAutoWakeBudget = 4
	// MaxAutoWakeBudget is the hard upper bound on per-user-Turn auto-wakes.
	MaxAutoWakeBudget = 12
	// maxAutoWakePromptBytes keeps every coalesced synthesis Turn prompt small
	// and bounded without ever reading full Worker conversation histories.
	maxAutoWakePromptBytes = 4 << 10
	autoWakeCoalesceWindow = 25 * time.Millisecond
)

type autoWakeContextKey struct{}

func withAutoWakeContext(ctx context.Context) context.Context {
	return context.WithValue(ctx, autoWakeContextKey{}, true)
}

func isAutoWakeContext(ctx context.Context) bool {
	v, _ := ctx.Value(autoWakeContextKey{}).(bool)
	return v
}

// WorkerPendingInteraction aggregates one child Worker's live pending
// approvals/questions and any durable Waiting checkpoint so a Lead never has
// silently hung Workers.
type WorkerPendingInteraction struct {
	TeamID       string         `json:"team_id"`
	WorkerID     string         `json:"worker_id"`
	WorkerName   string         `json:"worker_name"`
	SessionID    string         `json:"session_id"`
	TaskID       string         `json:"task_id,omitempty"`
	TurnID       string         `json:"turn_id,omitempty"`
	Status       engine.Outcome `json:"status,omitempty"`
	Interactions []Interaction  `json:"interactions,omitempty"`
	Wait         *WaitView      `json:"wait,omitempty"`
}

// TeamPendingInteractions aggregates pending approvals, pending questions,
// external engine interactions, and durable engine.Waiting checkpoints across
// every child Worker owned by leadSessionID.
func (s *HubService) TeamPendingInteractions(ctx context.Context, leadSessionID string) ([]WorkerPendingInteraction, error) {
	if s == nil || s.Teams == nil || s.Teams.Store == nil || leadSessionID == "" {
		return nil, nil
	}
	team, err := s.Teams.Store.TeamForLead(ctx, leadSessionID)
	if errors.Is(err, hub.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []WorkerPendingInteraction
	for _, w := range team.Workers {
		if w.SessionID == "" {
			continue
		}
		items, err := s.PendingInteractions(ctx, w.SessionID)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return nil, err
		}
		var status engine.Outcome
		var waitPtr *WaitView
		if detail, dErr := s.Store.Detail(ctx, w.SessionID); dErr == nil {
			status = detail.Session.Status
			if detail.Session.Status == engine.Waiting {
				if wv, wErr := s.Waits(ctx, w.SessionID); wErr == nil {
					copied := wv
					waitPtr = &copied
				}
			}
		} else if !errors.Is(dErr, hub.ErrNotFound) {
			return nil, dErr
		}
		if len(items) == 0 && waitPtr == nil && status != engine.Waiting {
			continue
		}
		entry := WorkerPendingInteraction{
			TeamID:       team.Team.ID,
			WorkerID:     w.ID,
			WorkerName:   w.Name,
			SessionID:    w.SessionID,
			Status:       status,
			Interactions: items,
			Wait:         waitPtr,
		}
		if latest, ok := s.Teams.latestTaskSummary(ctx, leadSessionID, team.Team.ID, w.ID); ok {
			entry.TaskID = latest.ID
			entry.TurnID = latest.TurnID
		}
		out = append(out, entry)
	}
	return out, nil
}

// AutoWakePolicy configures opt-in automatic Lead wakeups when child Workers
// settle or enter Waiting.
type AutoWakePolicy struct {
	Enabled  bool `json:"enabled"`
	MaxWakes int  `json:"max_wakes"`
}

// AutoWakeState reports the current runtime auto-wake state for one Lead.
type AutoWakeState struct {
	Enabled    bool   `json:"enabled"`
	MaxWakes   int    `json:"max_wakes"`
	WakesUsed  int    `json:"wakes_used"`
	Pending    bool   `json:"pending"`
	Suppressed bool   `json:"suppressed"`
	LastReason string `json:"last_reason,omitempty"`
}

type leadWakeEntry struct {
	policy     AutoWakePolicy
	wakesUsed  int
	pending    bool
	suppressed bool
	stopGen    uint64
	scheduled  bool
	lastReason string
}

// DelegationSupervisor coordinates opt-in, budget-bounded Lead auto-wakes when
// delegated Team Workers settle or enter Waiting. Wakes are coalesced into one
// bounded (<4 KiB) structured synthesis Turn, never fire while the Lead is
// waiting on approvals/questions or explicitly stopped, and join cleanly on Close.
type DelegationSupervisor struct {
	service *HubService
	baseCtx context.Context
	cancel  context.CancelFunc

	mu     sync.Mutex
	closed bool
	leads  map[string]*leadWakeEntry
	wg     sync.WaitGroup
}

func NewDelegationSupervisor(service *HubService) *DelegationSupervisor {
	baseCtx, cancel := context.WithCancel(context.Background())
	return &DelegationSupervisor{
		service: service,
		baseCtx: baseCtx,
		cancel:  cancel,
		leads:   make(map[string]*leadWakeEntry),
	}
}

func normalizeAutoWakePolicy(p AutoWakePolicy) AutoWakePolicy {
	if p.MaxWakes <= 0 {
		p.MaxWakes = DefaultAutoWakeBudget
	}
	if p.MaxWakes > MaxAutoWakeBudget {
		p.MaxWakes = MaxAutoWakeBudget
	}
	return p
}

// ConfigureAutoWake sets the opt-in auto_wake_lead policy for leadSessionID.
func (d *DelegationSupervisor) ConfigureAutoWake(leadSessionID string, policy AutoWakePolicy) {
	if d == nil || leadSessionID == "" {
		return
	}
	policy = normalizeAutoWakePolicy(policy)
	d.mu.Lock()
	defer d.mu.Unlock()
	if d.closed {
		return
	}
	entry := d.leads[leadSessionID]
	if entry == nil {
		entry = &leadWakeEntry{}
		d.leads[leadSessionID] = entry
	}
	entry.policy = policy
	if !policy.Enabled {
		entry.pending = false
	}
}

// State returns a snapshot of the auto-wake state for leadSessionID.
func (d *DelegationSupervisor) State(leadSessionID string) AutoWakeState {
	if d == nil || leadSessionID == "" {
		return AutoWakeState{}
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.leads[leadSessionID]
	if entry == nil {
		return AutoWakeState{}
	}
	return AutoWakeState{
		Enabled:    entry.policy.Enabled,
		MaxWakes:   entry.policy.MaxWakes,
		WakesUsed:  entry.wakesUsed,
		Pending:    entry.pending,
		Suppressed: entry.suppressed,
		LastReason: entry.lastReason,
	}
}

// ResetUserTurnBudget resets the per-user-Turn wake counter and clears explicit
// Stop suppression when the user submits a fresh Turn on leadSessionID.
func (d *DelegationSupervisor) ResetUserTurnBudget(leadSessionID string) {
	if d == nil || leadSessionID == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.leads[leadSessionID]
	if entry == nil {
		return
	}
	entry.wakesUsed = 0
	entry.suppressed = false
	entry.pending = false
}

// NoteLeadStopped suppresses automatic wakes on leadSessionID after an explicit
// Stop until the next user Turn resets the budget.
func (d *DelegationSupervisor) NoteLeadStopped(leadSessionID string) {
	if d == nil || leadSessionID == "" {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	entry := d.leads[leadSessionID]
	if entry == nil {
		entry = &leadWakeEntry{}
		d.leads[leadSessionID] = entry
	}
	entry.stopGen++
	entry.suppressed = true
	entry.pending = false
}

// NotifyWorkerUpdate records that a child Worker of leadSessionID settled or
// entered Waiting and schedules at most one coalesced wake for leadSessionID.
func (d *DelegationSupervisor) NotifyWorkerUpdate(leadSessionID, workerID, reason string) {
	if d == nil || leadSessionID == "" {
		return
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	entry := d.leads[leadSessionID]
	if entry == nil || !entry.policy.Enabled || entry.suppressed || entry.wakesUsed >= entry.policy.MaxWakes {
		d.mu.Unlock()
		return
	}
	entry.pending = true
	if reason != "" {
		entry.lastReason = reason
	} else if workerID != "" {
		entry.lastReason = "worker:" + workerID
	}
	if entry.scheduled {
		d.mu.Unlock()
		return
	}
	entry.scheduled = true
	d.wg.Add(1)
	d.mu.Unlock()

	go d.runCoalescedWake(leadSessionID)
}

// HandleSessionExit observes Runtime Turn exits for both Leads (draining a
// latched pending wake once after a succeeded Turn, or suppressing after a
// cancelled Turn) and child Workers (triggering a Lead wake when a Worker
// settles or enters Waiting outside the pump loop, e.g. after ResumeWait).
func (d *DelegationSupervisor) HandleSessionExit(exit hub.ExecutionExit) {
	if d == nil || d.service == nil || exit.SessionID == "" {
		return
	}
	d.mu.Lock()
	if d.closed || len(d.leads) == 0 {
		d.mu.Unlock()
		return
	}
	leadEntry := d.leads[exit.SessionID]
	enabledLeads := make([]string, 0, len(d.leads))
	for lid, e := range d.leads {
		if e.policy.Enabled && !e.suppressed && e.wakesUsed < e.policy.MaxWakes {
			enabledLeads = append(enabledLeads, lid)
		}
	}
	d.mu.Unlock()

	ctx, cancel := context.WithTimeout(d.baseCtx, 5*time.Second)
	defer cancel()

	// Case 1: The exiting session is itself an auto-wake Lead.
	if leadEntry != nil {
		latest, err := d.service.Store.LatestTurn(ctx, exit.SessionID)
		if err == nil && latest.ID == exit.TurnID {
			if latest.Status == engine.Cancelled {
				d.NoteLeadStopped(exit.SessionID)
				return
			}
			if latest.Status == engine.Waiting {
				return
			}
			if latest.Status == engine.Succeeded {
				d.mu.Lock()
				e := d.leads[exit.SessionID]
				shouldSchedule := !d.closed && e != nil && e.policy.Enabled && !e.suppressed && e.pending && !e.scheduled && e.wakesUsed < e.policy.MaxWakes
				if shouldSchedule {
					e.scheduled = true
					d.wg.Add(1)
				}
				d.mu.Unlock()
				if shouldSchedule {
					go d.runCoalescedWake(exit.SessionID)
				}
			}
		}
		return
	}

	// Case 2: Check whether the exiting session is a child Worker of an enabled Lead.
	if d.service.Teams == nil || d.service.Teams.Store == nil {
		return
	}
	for _, lid := range enabledLeads {
		team, err := d.service.Teams.Store.TeamForLead(ctx, lid)
		if err != nil {
			continue
		}
		for _, w := range team.Workers {
			if w.SessionID == exit.SessionID {
				d.NotifyWorkerUpdate(lid, w.ID, "worker_exit:"+w.ID)
				return
			}
		}
	}
}

func (d *DelegationSupervisor) runCoalescedWake(leadSessionID string) {
	defer d.wg.Done()
	defer func() {
		d.mu.Lock()
		if entry := d.leads[leadSessionID]; entry != nil {
			entry.scheduled = false
		}
		d.mu.Unlock()
	}()

	timer := time.NewTimer(autoWakeCoalesceWindow)
	select {
	case <-d.baseCtx.Done():
		timer.Stop()
		return
	case <-timer.C:
	}

	d.tryWakeLead(leadSessionID)
}

func (d *DelegationSupervisor) tryWakeLead(leadSessionID string) {
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	entry := d.leads[leadSessionID]
	if entry == nil || !entry.policy.Enabled || entry.suppressed || !entry.pending || entry.wakesUsed >= entry.policy.MaxWakes {
		d.mu.Unlock()
		return
	}
	d.mu.Unlock()

	ctx, cancel := context.WithTimeout(d.baseCtx, 15*time.Second)
	defer cancel()

	// Never wake a Lead that is actively running, waiting, blocked on approvals/
	// questions, or whose latest Turn was explicitly cancelled.
	if d.service.Runtime.SessionActive(leadSessionID) {
		return // leave entry.pending=true so HandleSessionExit drains once after Lead finishes
	}
	detail, err := d.service.Store.Detail(ctx, leadSessionID)
	if err != nil {
		return
	}
	if detail.Session.Status == engine.Waiting {
		return
	}
	if detail.Session.Status == hub.Running {
		return // leave entry.pending=true
	}
	if latest, lErr := d.service.Store.LatestTurn(ctx, leadSessionID); lErr == nil && latest.Status == engine.Cancelled {
		d.NoteLeadStopped(leadSessionID)
		return
	}
	if pending, pErr := d.service.PendingInteractions(ctx, leadSessionID); pErr != nil || len(pending) > 0 {
		return
	}

	prompt, err := d.buildAutoWakePrompt(ctx, leadSessionID)
	if err != nil || prompt == "" {
		return
	}

	// Atomically claim one wake slot from the per-user-Turn budget.
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	entry = d.leads[leadSessionID]
	if entry == nil || !entry.policy.Enabled || entry.suppressed || !entry.pending || entry.wakesUsed >= entry.policy.MaxWakes {
		d.mu.Unlock()
		return
	}
	entry.wakesUsed++
	entry.pending = false
	claimedStopGen := entry.stopGen
	d.mu.Unlock()

	wakeCtx := withAutoWakeContext(ctx)
	admitErr := d.admitLeadWakeTurn(wakeCtx, leadSessionID, claimedStopGen, prompt)
	if admitErr == nil {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()
	if entry := d.leads[leadSessionID]; entry != nil {
		if errors.Is(admitErr, hub.ErrSessionBusy) && entry.stopGen == claimedStopGen && !entry.suppressed {
			if entry.wakesUsed > 0 {
				entry.wakesUsed--
			}
			entry.pending = true
		} else if errors.Is(admitErr, hub.ErrSessionNotRunning) || errors.Is(admitErr, context.Canceled) {
			if entry.wakesUsed > 0 && entry.stopGen != claimedStopGen {
				entry.wakesUsed--
			}
		} else if errors.Is(admitErr, hub.ErrCompanionDisabled) {
			entry.suppressed = true
			entry.pending = false
		}
	}
}

func (d *DelegationSupervisor) admitLeadWakeTurn(ctx context.Context, leadSessionID string, claimedStopGen uint64, prompt string) error {
	// Guard the claim-to-admission window so an explicit StopWithChildren that
	// raced after slot claim prevents admitting a fresh Lead turn.
	d.mu.Lock()
	entry := d.leads[leadSessionID]
	stopped := d.closed || entry == nil || !entry.policy.Enabled || entry.suppressed || entry.stopGen != claimedStopGen
	d.mu.Unlock()
	if stopped {
		return context.Canceled
	}
	if d.service.Companions != nil {
		binding, err := d.service.Companions.Session(ctx, leadSessionID)
		if err == nil {
			if binding.GroupID != "" {
				return hub.ErrCompanionDisabled
			}
			d.mu.Lock()
			entry = d.leads[leadSessionID]
			stopped = d.closed || entry == nil || !entry.policy.Enabled || entry.suppressed || entry.stopGen != claimedStopGen
			d.mu.Unlock()
			if stopped {
				return context.Canceled
			}
			_, err = d.service.SubmitCompanion(ctx, binding.OwnerID, binding.CompanionID, prompt, true)
			return err
		}
		if !errors.Is(err, hub.ErrNotFound) {
			return err
		}
	}
	d.mu.Lock()
	entry = d.leads[leadSessionID]
	stopped = d.closed || entry == nil || !entry.policy.Enabled || entry.suppressed || entry.stopGen != claimedStopGen
	d.mu.Unlock()
	if stopped {
		return context.Canceled
	}
	_, err := d.service.Turns.Send(ctx, leadSessionID, prompt, nil)
	return err
}

type autoWakeWorkerSummary struct {
	ID             string         `json:"id"`
	Name           string         `json:"name"`
	Lifecycle      string         `json:"lifecycle"`
	WorkspaceBase  string         `json:"workspace_base,omitempty"`
	TaskID         string         `json:"task_id,omitempty"`
	TaskStatus     engine.Outcome `json:"task_status,omitempty"`
	PendingCount   int            `json:"pending_interactions,omitempty"`
	Waiting        bool           `json:"waiting,omitempty"`
	SummarySnippet string         `json:"summary,omitempty"`
	Error          string         `json:"error,omitempty"`
}

type autoWakeDigest struct {
	TeamID  string                  `json:"team_id"`
	Status  string                  `json:"status"`
	Workers []autoWakeWorkerSummary `json:"workers"`
}

func (d *DelegationSupervisor) buildAutoWakePrompt(ctx context.Context, leadSessionID string) (string, error) {
	if d.service == nil || d.service.Teams == nil || d.service.Teams.Store == nil {
		return "", nil
	}
	team, err := d.service.Teams.Store.TeamForLead(ctx, leadSessionID)
	if err != nil {
		return "", err
	}
	pendingList, _ := d.service.TeamPendingInteractions(ctx, leadSessionID)
	pendingByWorker := make(map[string]WorkerPendingInteraction, len(pendingList))
	for _, p := range pendingList {
		pendingByWorker[p.WorkerID] = p
	}

	digest := autoWakeDigest{
		TeamID:  team.Team.ID,
		Status:  team.Team.Status,
		Workers: make([]autoWakeWorkerSummary, 0, len(team.Workers)),
	}
	for _, w := range team.Workers {
		if len(digest.Workers) >= 16 {
			break
		}
		item := autoWakeWorkerSummary{
			ID:        w.ID,
			Name:      shortText(w.Name, 40),
			Lifecycle: string(w.Lifecycle),
		}
		if wd, dErr := d.service.Store.Detail(ctx, w.SessionID); dErr == nil && wd.Session.Workspace != "" {
			item.WorkspaceBase = filepath.Base(wd.Session.Workspace)
		}
		if latest, ok := d.service.Teams.latestTaskSummary(ctx, leadSessionID, team.Team.ID, w.ID); ok {
			item.TaskID = latest.ID
			item.TaskStatus = latest.Status
			if latest.Status == engine.Waiting {
				item.Waiting = true
			}
			if latest.Outcome != nil && latest.Outcome.Summary != "" {
				item.SummarySnippet = shortText(latest.Outcome.Summary, 120)
			}
		}
		if p, ok := pendingByWorker[w.ID]; ok {
			item.PendingCount = len(p.Interactions)
			if p.Wait != nil || p.Status == engine.Waiting {
				item.Waiting = true
			}
		}
		if pump := d.service.Teams.Status(w.ID); pump.Error != "" {
			item.Error = shortText(pump.Error, 120)
		}
		digest.Workers = append(digest.Workers, item)
	}

	const header = "[DelegationSupervisor auto-wake digest. Workers updated; synthesize status or surface pending approvals. No full history loaded.]\n"
	encoded, err := json.Marshal(digest)
	if err != nil {
		return "", err
	}
	if len(header)+len(encoded) > maxAutoWakePromptBytes {
		for i := range digest.Workers {
			digest.Workers[i].SummarySnippet = shortText(digest.Workers[i].SummarySnippet, 36)
			digest.Workers[i].Error = shortText(digest.Workers[i].Error, 48)
		}
		encoded, err = json.Marshal(digest)
		if err != nil {
			return "", err
		}
	}
	if len(header)+len(encoded) > maxAutoWakePromptBytes {
		for i := range digest.Workers {
			digest.Workers[i].SummarySnippet = ""
			digest.Workers[i].Error = ""
		}
		encoded, err = json.Marshal(digest)
		if err != nil {
			return "", err
		}
	}
	prompt := header + string(encoded)
	if len(prompt) > maxAutoWakePromptBytes {
		prompt = prompt[:maxAutoWakePromptBytes]
		for !utf8.ValidString(prompt) {
			prompt = prompt[:len(prompt)-1]
		}
	}
	return prompt, nil
}

// Close cancels pending wake timers and waits for all supervisor goroutines to
// exit cleanly.
func (d *DelegationSupervisor) Close(ctx context.Context) error {
	if d == nil {
		return nil
	}
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		d.cancel()
	}
	d.mu.Unlock()

	done := make(chan struct{})
	go func() {
		d.wg.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("delegation supervisor close: %w", ctx.Err())
	}
}
