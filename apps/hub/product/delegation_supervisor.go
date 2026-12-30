package product

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"path/filepath"
	"strings"
	"sync"
	"time"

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
type splitReviewContextKey struct{}

func isSplitReview(ctx context.Context) bool {
	ok, _ := ctx.Value(splitReviewContextKey{}).(bool)
	return ok
}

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
	team, err := s.leadChannel(ctx, leadSessionID)
	if errors.Is(err, hub.ErrNotFound) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	return s.channelPendingInteractions(ctx, team)
}
func (s *HubService) channelPendingInteractions(ctx context.Context, team hub.TeamChannel) ([]WorkerPendingInteraction, error) {
	var out []WorkerPendingInteraction
	for _, w := range team.Members {
		if w.SessionID == "" {
			continue
		}
		items, err := s.PendingInteractions(ctx, w.SessionID)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return nil, err
		}
		status := w.Status
		var waitPtr *WaitView
		if status == engine.Waiting {
			if wv, wErr := s.Waits(ctx, w.SessionID); wErr == nil {
				waitPtr = &wv
			}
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
		entry.TaskID, entry.TurnID = w.TaskID, w.TurnID
		out = append(out, entry)
	}
	return out, nil
}

// AutoWakePolicy configures opt-in lead wakeups. ChecksOnly keeps routine
// outcomes and approval waits visible without starting a model turn.
type AutoWakePolicy struct {
	Enabled    bool `json:"enabled"`
	ChecksOnly bool `json:"checks_only,omitempty"`
	MaxWakes   int  `json:"max_wakes"`
}

// AutoWakeState reports the current runtime auto-wake state for one Lead.
type AutoWakeState struct {
	Enabled    bool   `json:"enabled"`
	ChecksOnly bool   `json:"checks_only,omitempty"`
	MaxWakes   int    `json:"max_wakes"`
	WakesUsed  int    `json:"wakes_used"`
	Pending    bool   `json:"pending"`
	Suppressed bool   `json:"suppressed"`
	LastReason string `json:"last_reason,omitempty"`
}

// A completed turn is final. A durable wait is only final for the
// execution that entered it: a resumed attempt may reuse the same turn.
type workerExit struct{ turn, attempt string }

func (seen workerExit) covers(update workerExit) bool {
	return seen.turn != "" && seen.turn == update.turn && (seen.attempt == "" || seen.attempt == update.attempt)
}

type leadWakeEntry struct {
	policy    AutoWakePolicy
	wakesUsed int
	checks    uint64
	results   uint64
	// One current turn per member (at most 16). Only a full digest
	// consumes exits. Split Chat guidance never reports other results.
	exits      map[string]workerExit
	reported   map[string]workerExit
	revision   uint64
	suppressed bool
	stopGen    uint64
	scheduled  bool
	lastReason string
}

// A live question must not consume an unrelated outcome. Keep one
// generation per kind, not an unbounded queue of worker notifications.
func (e *leadWakeEntry) pending() bool {
	return e.checks != 0 || e.results != 0 || len(e.exits) != 0
}

func (e *leadWakeEntry) eligible() bool {
	return e != nil && e.policy.Enabled && !e.suppressed && e.wakesUsed < e.policy.MaxWakes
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
	if policy.ChecksOnly {
		entry.results, entry.exits = 0, nil
	}
	entry.policy = policy
	if !policy.Enabled {
		entry.stopGen++
		entry.checks, entry.results, entry.exits = 0, 0, nil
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
		ChecksOnly: entry.policy.ChecksOnly,
		MaxWakes:   entry.policy.MaxWakes,
		WakesUsed:  entry.wakesUsed,
		Pending:    entry.pending(),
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
	// Discard old result summaries. A still open question remains bound to
	// its worker and is rechecked after this user turn.
	entry.results, entry.exits = 0, nil
	entry.stopGen++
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
	entry.checks, entry.results, entry.exits = 0, 0, nil
}

// NotifyWorkerUpdate coalesces worker questions separately from status changes.
func (d *DelegationSupervisor) NotifyWorkerUpdate(leadSessionID, workerID, reason string) {
	d.notifyWorker(leadSessionID, workerID, reason, workerExit{})
}

func (d *DelegationSupervisor) notifyWorker(leadSessionID, workerID, reason string, event workerExit) {
	if d == nil || leadSessionID == "" {
		return
	}
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	entry := d.leads[leadSessionID]
	check := strings.HasPrefix(reason, "check_in:")
	if !entry.eligible() || (!check && entry.policy.ChecksOnly) || entry.reported[workerID].covers(event) {
		d.mu.Unlock()
		return
	}
	entry.revision++
	if check {
		entry.checks = entry.revision
	} else if event.turn != "" {
		if entry.exits == nil {
			entry.exits = make(map[string]workerExit)
		}
		entry.exits[workerID] = event
	} else {
		entry.results = entry.revision
	}
	if reason != "" {
		entry.lastReason = reason
	} else if workerID != "" {
		entry.lastReason = "worker:" + workerID
	}
	d.scheduleLocked(leadSessionID, entry)
	d.mu.Unlock()
}

func (d *DelegationSupervisor) scheduleLocked(id string, entry *leadWakeEntry) {
	if d.closed || !entry.eligible() || entry.scheduled || !entry.pending() {
		return
	}
	entry.scheduled = true
	d.wg.Add(1)
	go d.runCoalescedWake(id)
}

// HandleSessionExit observes Runtime Turn exits for both Leads (draining a
// latched pending wake once after a succeeded Turn, or suppressing after a
// cancelled Turn) and child Workers (triggering a Lead wake when a Worker
// settles or enters Waiting). The runtime observes every physical execution,
// including ResumeWait. A second notification from the queue pump could
// arrive after the coalescing window and charge the lead twice.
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
	isLead := leadEntry != nil && leadEntry.policy.Enabled
	enabledLeads := make([]string, 0, len(d.leads))
	for lid, e := range d.leads {
		if e.eligible() && !e.policy.ChecksOnly {
			enabledLeads = append(enabledLeads, lid)
		}
	}
	d.mu.Unlock()

	ctx, cancel := context.WithTimeout(d.baseCtx, 5*time.Second)
	defer cancel()

	// Case 1: The exiting session is itself an auto-wake Lead.
	if isLead {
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
				if e != nil {
					// If an earlier attempt still owns the timer, let it observe
					// the release even when it just found the lead busy.
					e.revision++
					d.scheduleLocked(exit.SessionID, e)
				}
				d.mu.Unlock()
			}
		}
		return
	}

	// Case 2: Check whether the exiting session is a child Worker of an enabled Lead.
	if d.service.Teams == nil || d.service.Teams.Store == nil || len(enabledLeads) == 0 {
		return
	}
	if channels, ok := d.service.Teams.Store.(hub.TeamChannelStore); ok {
		team, err := channels.TeamChannel(ctx, exit.SessionID)
		if err == nil && team.Team.Status == "active" && team.Self != "" && team.Self != hub.TeamLead {
			d.notifyWorker(team.Team.LeadSessionID, team.Self, "worker_exit:"+team.Self, workerExit{exit.TurnID, exit.ExecutionID})
		}
		return
	}
	for _, lid := range enabledLeads {
		team, err := d.service.Teams.Store.TeamForLead(ctx, lid)
		if err != nil {
			continue
		}
		for _, w := range team.Workers {
			if w.SessionID == exit.SessionID {
				d.notifyWorker(lid, w.ID, "worker_exit:"+w.ID, workerExit{exit.TurnID, exit.ExecutionID})
				return
			}
		}
	}
}

func (d *DelegationSupervisor) runCoalescedWake(leadSessionID string) {
	defer d.wg.Done()
	timer := time.NewTimer(autoWakeCoalesceWindow)
	defer timer.Stop()
	for {
		select {
		case <-d.baseCtx.Done():
			return
		case <-timer.C:
		}
		d.mu.Lock()
		entry := d.leads[leadSessionID]
		rev := entry.revision
		work := !d.closed && entry.eligible() && entry.pending()
		checks, results, gen := entry.checks, entry.results, entry.stopGen
		exits := make(map[string]workerExit, len(entry.exits))
		maps.Copy(exits, entry.exits)
		d.mu.Unlock()
		if work {
			d.tryWakeLead(leadSessionID, checks, results, gen, exits)
		}
		d.mu.Lock()
		// Relinquish the scheduled flag in the same critical section as
		// checking for a missed notification. A busy lead alone never polls.
		if d.closed || !entry.eligible() || !entry.pending() || entry.revision == rev {
			entry.scheduled = false
			d.mu.Unlock()
			return
		}
		d.mu.Unlock()
		timer.Reset(autoWakeCoalesceWindow)
	}
}

func (d *DelegationSupervisor) tryWakeLead(leadSessionID string, checks, results, generation uint64, exits map[string]workerExit) {
	ctx, cancel := context.WithTimeout(d.baseCtx, 15*time.Second)
	defer cancel()

	// Never wake a Lead that is actively running, waiting, blocked on approvals/
	// questions, or whose latest Turn was explicitly cancelled.
	if d.service.Runtime.SessionActive(leadSessionID) {
		return // HandleSessionExit drains pending notifications on release.
	}
	detail, err := d.service.Store.Detail(ctx, leadSessionID)
	if err != nil {
		return
	}
	if detail.Session.Status == engine.Waiting {
		return
	}
	if detail.Session.Status == hub.Running {
		return
	}
	if latest, lErr := d.service.Store.LatestTurn(ctx, leadSessionID); lErr == nil && latest.Status == engine.Cancelled {
		d.NoteLeadStopped(leadSessionID)
		return
	}
	if pending, pErr := d.service.PendingInteractions(ctx, leadSessionID); pErr != nil || len(pending) > 0 {
		return
	}

	reported := make(map[string]workerExit)
	prompt, review, err := d.wakePrompt(ctx, leadSessionID, results == 0 && len(exits) == 0, reported)
	if err != nil {
		return
	}
	if prompt == "" {
		// A lead may have answered a check itself before its scheduled wake.
		// Drop only the event we observed, never a newer worker update.
		d.mu.Lock()
		if e := d.leads[leadSessionID]; e != nil && e.checks == checks {
			e.checks = 0
		}
		d.mu.Unlock()
		return
	}

	// Atomically claim one wake slot from the per-user-Turn budget.
	d.mu.Lock()
	if d.closed {
		d.mu.Unlock()
		return
	}
	entry := d.leads[leadSessionID]
	if !entry.eligible() || entry.stopGen != generation || !entry.pending() || (!review && entry.policy.ChecksOnly) {
		d.mu.Unlock()
		return
	}
	entry.wakesUsed++
	if entry.checks == checks {
		entry.checks = 0
	}
	if !review {
		if entry.results == results {
			entry.results = 0
		}
		for id, turn := range entry.exits {
			if exits[id] == turn || reported[id].covers(turn) {
				delete(entry.exits, id)
				exits[id] = turn
			}
		}
	}
	claimedStopGen := entry.stopGen
	d.mu.Unlock()

	wakeCtx := withAutoWakeContext(ctx)
	if review {
		wakeCtx = context.WithValue(wakeCtx, splitReviewContextKey{}, true)
	}
	admitErr := d.admitLeadWakeTurn(wakeCtx, leadSessionID, claimedStopGen, prompt)
	d.mu.Lock()
	defer d.mu.Unlock()
	entry = d.leads[leadSessionID]
	if entry == nil || entry.stopGen != claimedStopGen {
		return
	}
	if admitErr == nil {
		if !review {
			// Also consume matching exit notifications that arrived during
			// admission. A waiting turn can resume and must remain eligible.
			entry.reported = reported
			for id, turn := range reported {
				if turn.covers(entry.exits[id]) {
					delete(entry.exits, id)
				}
			}
		}
		return
	}
	if entry.wakesUsed > 0 && (errors.Is(admitErr, hub.ErrSessionBusy) || errors.Is(admitErr, hub.ErrSessionNotRunning) || errors.Is(admitErr, context.Canceled)) {
		entry.wakesUsed--
	}
	if errors.Is(admitErr, hub.ErrSessionBusy) && !entry.suppressed {
		entry.checks = max(entry.checks, checks)
		if !entry.policy.ChecksOnly {
			entry.results = max(entry.results, results)
			if !review {
				maps.Copy(exits, entry.exits)
				entry.exits = exits
			}
		}
	} else if errors.Is(admitErr, hub.ErrCompanionDisabled) {
		entry.suppressed = true
		entry.checks, entry.results, entry.exits = 0, 0, nil
	}
}

// Recheck after an asynchronous binding lookup. The user can stop the lead
// or restrict wakeups to questions while a result digest is in flight.
func (d *DelegationSupervisor) mayAdmit(ctx context.Context, id string, gen uint64) bool {
	d.mu.Lock()
	defer d.mu.Unlock()
	e := d.leads[id]
	return !d.closed && e != nil && e.policy.Enabled && !e.suppressed && e.stopGen == gen && (!e.policy.ChecksOnly || isSplitReview(ctx))
}

func (d *DelegationSupervisor) admitLeadWakeTurn(ctx context.Context, leadSessionID string, claimedStopGen uint64, prompt string) error {
	if !d.mayAdmit(ctx, leadSessionID, claimedStopGen) {
		return context.Canceled
	}
	if d.service.Companions != nil {
		binding, err := d.service.Companions.Session(ctx, leadSessionID)
		if err == nil {
			if binding.GroupID != "" {
				return hub.ErrCompanionDisabled
			}
			if !d.mayAdmit(ctx, leadSessionID, claimedStopGen) {
				return context.Canceled
			}
			_, err = d.service.SubmitCompanion(ctx, binding.OwnerID, binding.CompanionID, prompt, true)
			return err
		}
		if !errors.Is(err, hub.ErrNotFound) {
			return err
		}
	}
	if !d.mayAdmit(ctx, leadSessionID, claimedStopGen) {
		return context.Canceled
	}
	if isSplitReview(ctx) {
		_, err := d.service.admitTurn(ctx, context.Background(), leadSessionID, prompt, nil, nil, nil, "", hub.TurnOriginBotReview)
		return err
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
	MessageSeq uint64                  `json:"message_seq,omitempty"`
	TeamID     string                  `json:"team_id"`
	Status     string                  `json:"status"`
	Workers    []autoWakeWorkerSummary `json:"workers"`
}

func (d *DelegationSupervisor) buildAutoWakePrompt(ctx context.Context, leadSessionID string) (string, error) {
	prompt, _, err := d.wakePrompt(ctx, leadSessionID, false, nil)
	return prompt, err
}

func (d *DelegationSupervisor) wakePrompt(ctx context.Context, leadSessionID string, checkOnly bool, reported map[string]workerExit) (string, bool, error) {
	if d.service == nil || d.service.Teams == nil || d.service.Teams.Store == nil {
		return "", false, nil
	}
	team, err := d.service.leadChannel(ctx, leadSessionID)
	if err != nil {
		return "", false, err
	}
	if team.Team.Status == "active" {
		page, err := d.service.Teams.split.review(ctx, reviewTeam{lead: leadSessionID, team: team.Team.ID}, 0)
		if err != nil {
			return "", false, err
		}
		if len(page.Checks) > 0 {
			prompt, e := reviewWakePrompt(page)
			return prompt, true, e
		}
	}
	if checkOnly {
		return "", false, nil
	}
	pendingList, err := d.service.channelPendingInteractions(ctx, team)
	if err != nil {
		return "", false, err
	}
	pendingByWorker := make(map[string]WorkerPendingInteraction, len(pendingList))
	for _, p := range pendingList {
		pendingByWorker[p.WorkerID] = p
	}

	digest := autoWakeDigest{
		MessageSeq: team.MessageSeq,
		TeamID:     team.Team.ID,
		Status:     team.Team.Status,
		Workers:    make([]autoWakeWorkerSummary, 0, len(team.Members)),
	}
	for _, w := range team.Members {
		if len(digest.Workers) >= 16 {
			break
		}
		item := autoWakeWorkerSummary{
			ID:        w.ID,
			Name:      shortText(w.Name, 40),
			Lifecycle: string(w.Lifecycle),
		}
		if w.Workspace != "" {
			item.WorkspaceBase = filepath.Base(w.Workspace)
		}
		item.TaskID, item.TaskStatus = w.TaskID, w.TaskStatus
		if reported != nil && w.TurnID != "" {
			switch w.TaskStatus {
			case engine.Succeeded, engine.Failed, engine.Cancelled, engine.Interrupted:
				reported[w.ID] = workerExit{turn: w.TurnID}
			case engine.Waiting:
				if w.WaitAttemptID != "" {
					reported[w.ID] = workerExit{w.TurnID, w.WaitAttemptID}
				}
			}
		}
		item.Waiting = w.TaskStatus == engine.Waiting
		item.SummarySnippet = shortText(w.Summary, 120)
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

	const header = "[DelegationSupervisor auto-wake digest. Report status or pending approvals. Read new mail only if needed.]\n"
	// Truncate optional fields, never the serialized document. The lead must
	// retain every worker ID, waiting state and inbox cursor at maximum size.
	for stage := 0; ; stage++ {
		encoded, err := json.Marshal(digest)
		if err != nil {
			return "", false, err
		}
		if len(header)+len(encoded) <= maxAutoWakePromptBytes {
			return header + string(encoded), false, nil
		}
		for i := range digest.Workers {
			w := &digest.Workers[i]
			switch stage {
			case 0:
				w.SummarySnippet = shortText(w.SummarySnippet, 36)
				w.Error = shortText(w.Error, 48)
			case 1:
				w.SummarySnippet, w.Error, w.WorkspaceBase = "", "", ""
			case 2:
				w.Name = ""
			case 3:
				w.TaskID = ""
			default:
				return "", false, errors.New("team wake exceeds the metadata budget")
			}
		}
	}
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
