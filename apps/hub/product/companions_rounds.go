package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/integration/engine"
)

// CompanionSlotReview exposes only the state of an unpublished member.
// A sibling never contributes its journal, answers or resume authority.
type CompanionSlotReview struct {
	Slot       int
	Status     engine.Outcome
	Checkpoint bool
	Mismatch   bool
}

type CompanionRoundReview struct {
	InFlight bool
	Pending  []CompanionSlotReview
	Round    hub.CompanionRound
	Wait     *WaitView
	Problem  string
}

func (s *CompanionService) Round(ctx context.Context, owner, id string) (hub.CompanionRound, error) {
	ctx, done, err := s.operation(ctx)
	if err != nil {
		return hub.CompanionRound{}, err
	}
	defer done()
	return s.round(ctx, owner, id)
}
func (s *CompanionService) round(ctx context.Context, owner, id string) (hub.CompanionRound, error) {
	r, err := s.store.CompanionRound(ctx, owner, id)
	if err != nil {
		return hub.CompanionRound{}, companionError(err)
	}
	if r.ID != id || r.OwnerID != owner || !r.ValidContextSelection() || !r.ValidParallelAdmissions() || r.Revision == 0 || r.NextMember < 0 || r.NextMember > len(r.Members) {
		return hub.CompanionRound{}, companionReceiptError()
	}
	return r, nil
}
func (s *HubService) ReviewCompanionRound(ctx context.Context, owner, id string) (CompanionRoundReview, error) {
	ctx, done, err := s.companionOperation(ctx)
	if err != nil {
		return CompanionRoundReview{}, err
	}
	defer done()
	r, err := s.Companions.round(ctx, owner, id)
	out := CompanionRoundReview{Round: r}
	if err != nil {
		return out, err
	}
	s.Companions.mu.Lock()
	for op := range s.Companions.operations {
		if op.group == owner+"\x00"+r.GroupID && op.identity == r.OperationID {
			out.InFlight = true
			break
		}
	}
	s.Companions.mu.Unlock()
	for _, slot := range companionPendingSlots(r) {
		item := CompanionSlotReview{Slot: slot}
		branch, turn := r.ActiveBranchID, r.ActiveTurnID
		if len(r.Parallel) > 0 && slot >= r.Parallel[0].Slot {
			a := r.Parallel[slot-r.Parallel[0].Slot]
			branch, turn = a.BranchID, a.TurnID
		}
		if turn != "" {
			view, err := s.Waits(ctx, r.Members[slot].SessionID)
			if err != nil {
				return out, err
			}
			if view.BranchID != branch || view.TurnID != turn {
				item.Mismatch = true
				out.Problem = "member branch or turn changed; review the original session before termination"
			} else {
				item.Status = view.Status
				item.Checkpoint = hasCompanionCheckpoint(view)
				if slot == r.NextMember {
					out.Wait = &view
				}
			}
		}
		out.Pending = append(out.Pending, item)
	}
	return out, nil
}

func hasCompanionCheckpoint(view WaitView) bool {
	return view.Snapshot.State.Status != durable.Idle || view.Status == engine.Waiting
}

func (s *HubService) saveCompanionProgress(ctx context.Context, r hub.CompanionRound) (hub.CompanionRound, error) {
	out, err := s.Companions.store.SaveCompanionRoundProgress(ctx, r.OwnerID, r, r.Revision)
	if err != nil {
		return r, companionError(err)
	}
	want := r
	want.Revision++
	want.EndedAt = 0
	if !reflect.DeepEqual(out, want) {
		return r, companionReceiptError()
	}
	actual, err := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID)
	if err != nil {
		return r, err
	}
	if !reflect.DeepEqual(actual, want) {
		return r, companionReceiptError()
	}
	return actual, nil
}

func companionPromptHash(prompt string) string {
	h := sha256.Sum256([]byte(prompt))
	return hex.EncodeToString(h[:])
}
func (s *HubService) commitCompanionTerminal(ctx context.Context, r hub.CompanionRound, status, problem string) (hub.CompanionRound, error) {
	err := s.Companions.store.FinishCompanionRound(context.WithoutCancel(ctx), r.OwnerID, r.ID, status, problem)
	if err != nil {
		return r, companionError(err)
	}
	out, err := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID)
	if err != nil {
		return r, err
	}
	want := r
	want.Status = status
	want.Error = problem
	want.Revision++
	want.EndedAt = out.EndedAt
	if out.EndedAt <= 0 || !reflect.DeepEqual(out, want) {
		return r, companionReceiptError()
	}
	return out, nil
}
func companionPendingSlots(r hub.CompanionRound) []int {
	// An earlier slot can be abandoned while another independently parked
	// sibling is still awaiting a decision. Do not orphan that checkpoint.
	pending := make([]int, 0, len(r.Parallel)+1)
	if r.NextMember < len(r.Members) && r.Stage != "ready" {
		pending = append(pending, r.NextMember)
	}
	for _, a := range r.Parallel {
		pending = append(pending, a.Slot)
	}
	return pending
}

func (s *HubService) checkCompanionCheckpoints(ctx context.Context, r hub.CompanionRound) error {
	for _, slot := range companionPendingSlots(r) {
		c := r.Members[slot]
		view, err := s.Waits(ctx, c.SessionID)
		if err != nil {
			return err
		}
		if hasCompanionCheckpoint(view) {
			return fmt.Errorf("review and abandon the original member checkpoint for %s in Waiting tasks before terminating this group round", c.Profile.Name)
		}
	}
	return nil
}

func (s *HubService) finishCompanionRound(ctx context.Context, r hub.CompanionRound, status string, cause error) (hub.CompanionRound, error) {
	problem := ""
	if cause != nil {
		problem = boundedProblem(cause)
	}
	// Stop joins active executions, but a sibling may already be parked.
	// Keep the round discoverable until its original checkpoints are resolved
	// or explicitly abandoned. A failed read cannot certify a clean stop.
	if status == "cancelled" || status == "failed" {
		cleanup := context.WithoutCancel(ctx)
		if err := s.checkCompanionCheckpoints(cleanup, r); err != nil {
			r.Status, r.Error = "interrupted", boundedProblem(err)
			saved, saveErr := s.saveCompanionProgress(cleanup, r)
			return saved, errors.Join(cause, err, saveErr)
		}
	}
	out, err := s.commitCompanionTerminal(ctx, r, status, problem)
	if err == nil && s.BotTriggers != nil && (status == "completed" || status == "failed") && ctx.Err() == nil {
		summary := problem
		if status == "completed" {
			if msgs, mErr := s.roundMemberMessages(ctx, out); mErr == nil && len(msgs) > 0 {
				summary = msgs[len(msgs)-1].Text
			}
		}
		s.BotTriggers.OnSourceEvent(ctx, out.OwnerID, hub.BotTriggerTargetGroup, out.GroupID, status, summary)
	}
	return out, errors.Join(cause, err)
}

func (s *HubService) waitCompanionExecution(ctx context.Context, sid, execution string, done <-chan error) error {
	select {
	case err := <-done:
		if ctx.Err() != nil {
			return errors.Join(ctx.Err(), err)
		}
		return err
	case <-ctx.Done():
		var cancelErr error
		if execution != "" {
			cancelErr = s.Runtime.CancelExecution(context.WithoutCancel(ctx), sid, execution)
			if errors.Is(cancelErr, hub.ErrSessionNotRunning) {
				cancelErr = nil
			}
		}
		return errors.Join(ctx.Err(), cancelErr, <-done)
	}
}
func (s *HubService) groupRosterHeader(ctx context.Context, g hub.CompanionGroup, r hub.CompanionRound, current hub.CompanionConversation) string {
	memberNames := make([]string, 0, len(g.Members))
	for _, mid := range g.Members {
		name := mid
		for _, mc := range r.Members {
			if mc.CompanionID == mid && mc.Profile.Name != "" {
				name = mc.Profile.Name
				break
			}
		}
		if name == mid {
			if prof, err := s.Companions.readProfile(ctx, g.OwnerID, mid); err == nil && prof.Name != "" {
				name = prof.Name
			}
		}
		memberNames = append(memberNames, name)
	}
	orderNames := make([]string, 0, len(r.Members))
	for _, mc := range r.Members {
		if mc.Profile.Name != "" {
			orderNames = append(orderNames, mc.Profile.Name)
		} else {
			orderNames = append(orderNames, mc.CompanionID)
		}
	}
	return fmt.Sprintf("[Group: %s | Members: %s | This round order: %s | You are: %s]\n",
		g.Name,
		strings.Join(memberNames, ", "),
		strings.Join(orderNames, " -> "),
		current.Profile.Name,
	)
}

func (s *HubService) groupContext(ctx context.Context, g hub.CompanionGroup, r hub.CompanionRound, current hub.CompanionConversation, knowledgeBlock string) (string, error) {
	if !r.ValidContextSelection() || g.ContextMode != r.ContextMode {
		return "", hub.ErrCompanionConflict
	}
	var sb strings.Builder
	if knowledgeBlock != "" {
		sb.WriteString(strings.TrimRight(knowledgeBlock, "\n"))
		sb.WriteString("\n\n")
	}
	if g.Name != "" && len(r.Members) > 0 {
		sb.WriteString(s.groupRosterHeader(ctx, g, r, current))
	}
	// Resolve only the local prompt copy. The durable round keeps both
	// the original group setting and its fixed choice across restarts.
	if r.ContextMode == hub.CompanionContextAuto && r.NextMember > 0 {
		r.ContextMode = r.SelectedMode
	}
	switch r.ContextMode {
	case hub.CompanionContextAuto:
		if len(r.Members) > 1 {
			sb.WriteString(companionAutoInstructions)
		}
	case hub.CompanionContextHistory:
		messages, err := s.Companions.messages(ctx, r.OwnerID, r.GroupID, r.GroupRevision, 32)
		if err != nil {
			return "", err
		}
		writeGroupHistory(&sb, messages)
	default:
		if err := s.writeRoundHandoffs(ctx, &sb, r); err != nil {
			return "", err
		}
	}
	sb.WriteString("\nUser request: ")
	sb.WriteString(r.Prompt)
	return sb.String(), nil
}

func writeGroupHistory(sb *strings.Builder, messages []hub.CompanionMessage) {
	sb.WriteString("[Bounded group messages only. No private conversation or private memory is shared.]\n")
	remaining := 24 << 10
	parts := []string{}
	omitted := 0
	for i := len(messages) - 1; i >= 0; i-- {
		part := messages[i].Author + ": " + messages[i].Text + "\n"
		if len(part) > remaining {
			omitted++
			continue
		}
		parts = append(parts, part)
		remaining -= len(part)
	}
	if omitted > 0 {
		sb.WriteString(fmt.Sprintf("[%d saved messages omitted from this bounded selection; their originals remain in group history.]\n", omitted))
	}
	for i := len(parts) - 1; i >= 0; i-- {
		sb.WriteString(parts[i])
	}
}

func companionKnowledgePromptBudget(r hub.CompanionRound) int {
	// Keep total prompt safely within SQLite's 64 KiB Turn cap across all participating members,
	// reserving room for mounted shared specs + group-allowed personal experiences.
	const maxTurnPromptBytes = 64 << 10
	const experienceAndSpecReserve = maxGroupSharedSpecBytes + maxGroupExperienceBytes
	const historyAndOverhead = (24 << 10) + 4096 + experienceAndSpecReserve
	maxRole := 0
	for _, m := range r.Members {
		if len(m.Profile.Role) > maxRole {
			maxRole = len(m.Profile.Role)
		}
	}
	avail := maxTurnPromptBytes - historyAndOverhead - maxRole - len(r.Prompt)
	if avail <= len(knowledgePromptHeader)+256 {
		return 0
	}
	if avail > maxKnowledgeBlockBytes {
		return maxKnowledgeBlockBytes
	}
	return avail
}

func (s *HubService) companionMemberContext(ctx context.Context, group hub.CompanionGroup, r hub.CompanionRound, c hub.CompanionConversation, knowledgeBlock string) (string, error) {
	memberKnowledgeBlock := knowledgeBlock
	if sharedAndExp := s.buildGroupSharedAndMemberExpBlock(ctx, r.OwnerID, r.GroupID, c.Profile.ID); sharedAndExp != "" {
		if memberKnowledgeBlock != "" {
			memberKnowledgeBlock += "\n\n"
		}
		memberKnowledgeBlock += sharedAndExp
	}
	return s.groupContext(ctx, group, r, c, memberKnowledgeBlock)
}

func (s *HubService) prepareCompanionAdmissionLocked(ctx context.Context, c hub.CompanionConversation, slot int, shared string) (string, hub.CompanionAdmission, error) {
	a := hub.CompanionAdmission{Slot: slot}
	prompt, err := s.companionPromptLocked(ctx, c, shared)
	if err != nil {
		return "", a, err
	}
	detail, err := s.Store.Detail(ctx, c.SessionID)
	if err != nil {
		return "", a, err
	}
	a.BranchID = detail.Session.ActiveBranchID
	before, err := s.Store.BranchTurn(ctx, c.SessionID, a.BranchID)
	if err != nil && !errors.Is(err, hub.ErrNotFound) {
		return "", a, err
	}
	a.BeforeTurnID = before.ID
	a.PromptSHA256 = companionPromptHash(prompt)
	return prompt, a, nil
}

func activateCompanionAdmission(r *hub.CompanionRound, a hub.CompanionAdmission) {
	r.Status, r.Stage, r.Error = "running", "admitting", ""
	r.ActiveBranchID, r.BeforeTurnID, r.PendingPromptSHA256 = a.BranchID, a.BeforeTurnID, a.PromptSHA256
	r.ActiveTurnID = a.TurnID
	if r.ActiveTurnID != "" {
		r.Stage = "executing"
	}
}

func (s *HubService) executeCompanionRound(ctx context.Context, r hub.CompanionRound, resume *WaitTarget) (hub.CompanionRound, error) {
	group, groupErr := s.Companions.readGroup(ctx, r.OwnerID, r.GroupID)
	if groupErr != nil {
		return r, groupErr
	}
	if group.ScopeRevision != r.GroupRevision || group.ContextMode != r.ContextMode {
		return r, hub.ErrCompanionConflict
	}
	var knowledgeBlock string
	if !r.KnowledgeFrozen && r.NextMember == 0 && r.Stage == "ready" {
		if _, hasKnowledge := s.Companions.store.(hub.CompanionKnowledgeStore); hasKnowledge {
			budget := companionKnowledgePromptBudget(r)
			if budget > 0 {
				block, citations, kErr := selectCompanionGroupKnowledge(ctx, s.Companions.store, group, r, budget)
				if kErr != nil {
					return r, kErr
				}
				knowledgeBlock = block
				r.KnowledgeCitations = citations
			}
			r.KnowledgeFrozen = true
			var err error
			r, err = s.saveCompanionProgress(ctx, r)
			if err != nil {
				return r, err
			}
		}
	}

	for r.NextMember < len(r.Members) {
		c := r.Members[r.NextMember]
		if err := ctx.Err(); err != nil {
			return s.finishCompanionRound(ctx, r, "cancelled", err)
		}
		if r.Stage == "ready" && len(r.Parallel) > 0 && r.Parallel[0].Slot == r.NextMember {
			activateCompanionAdmission(&r, r.Parallel[0])
			r.Parallel = r.Parallel[1:]
			if len(r.Parallel) == 0 {
				r.Parallel = nil
			}
			var err error
			r, err = s.saveCompanionProgress(ctx, r)
			if err != nil {
				return r, err
			}
		}
		if r.Stage == "admitting" || r.Stage == "executing" || r.Stage == "waiting" || r.Stage == "publishing" || r.Stage == "unknown" {
			detail, err := s.Store.Detail(ctx, c.SessionID)
			if err != nil {
				return r, err
			}
			if s.Runtime.SessionActive(c.SessionID) {
				return r, errors.New("the original member execution is still active")
			}
			if detail.Session.ActiveBranchID != r.ActiveBranchID {
				return r, errors.New("original member branch changed; review and terminate this round")
			}
			turn, err := s.Store.BranchTurn(ctx, c.SessionID, r.ActiveBranchID)
			if r.Stage == "admitting" && r.ActiveTurnID == "" {
				if errors.Is(err, hub.ErrNotFound) && r.BeforeTurnID == "" || err == nil && turn.ID == r.BeforeTurnID {
					r.Stage = "ready"
					r.ActiveBranchID = ""
					r.BeforeTurnID = ""
					r.PendingPromptSHA256 = ""
					r.Status = "running"
					r, err = s.saveCompanionProgress(ctx, r)
					if err != nil {
						return r, err
					}
					continue
				}
				if err != nil {
					return r, err
				}
				if companionPromptHash(turn.Prompt) != r.PendingPromptSHA256 {
					return r, errors.New("admission outcome is unknown; inspect the original session and explicitly terminate without replay")
				}
				r.ActiveTurnID = turn.ID
				r.Stage = "executing"
				r, err = s.saveCompanionProgress(ctx, r)
				if err != nil {
					return r, err
				}
			}
			if err != nil {
				return r, err
			}
			if turn.ID != r.ActiveTurnID {
				return r, errors.New("member Turn changed; no automatic replay or continuation is permitted")
			}
			switch turn.Status {
			case engine.Waiting:
				if resume == nil && r.Stage != "waiting" {
					r.Status, r.Stage = "waiting", "waiting"
					return s.saveCompanionProgress(ctx, r)
				}
				if resume == nil {
					return r, errors.New("resolve and review the original member checkpoint, then explicitly continue this group round")
				}
				if resume.BranchID != r.ActiveBranchID || resume.TurnID != r.ActiveTurnID {
					return r, hub.ErrCompanionConflict
				}
				// Re-verify frozen knowledge pins before resuming a Waiting Turn;
				// never re-inject or mutate PendingPromptSHA256.
				if r.KnowledgeFrozen && len(r.KnowledgeCitations) > 0 {
					if err := verifyFrozenCompanionCitations(ctx, s.Companions.store, group, r.KnowledgeCitations); err != nil {
						return r, err
					}
				}
				r.Status = "running"
				r.Stage = "executing"
				r, err = s.saveCompanionProgress(ctx, r)
				if err != nil {
					return r, err
				}
				_, execution, done, err := s.resumeWaitOwned(ctx, c.SessionID, *resume, ctx)
				resume = nil
				if err != nil {
					r.Status = "waiting"
					r.Stage = "waiting"
					saved, saveErr := s.saveCompanionProgress(context.WithoutCancel(ctx), r)
					return saved, errors.Join(err, saveErr)
				}
				err = s.waitCompanionExecution(ctx, c.SessionID, execution, done)
				if err != nil {
					if ctx.Err() != nil {
						return s.finishCompanionRound(ctx, r, "cancelled", err)
					}
					r.Status = "unknown"
					r.Stage = "unknown"
					saved, saveErr := s.saveCompanionProgress(context.WithoutCancel(ctx), r)
					return saved, errors.Join(err, saveErr)
				}
				continue
			case engine.Succeeded:
				// A rejected contribution cannot commit a provisional selection.
				candidate := r
				text, err := s.companionTurnText(ctx, c.SessionID, &candidate, turn.ActiveAttemptID)
				if errors.Is(err, errNoCompanionContribution) {
					return s.finishCompanionRound(ctx, r, "failed", err)
				}
				if err != nil {
					return r, err
				}
				r = candidate
				r.Status = "running"
				r.Stage = "publishing"
				r, err = s.saveCompanionProgress(ctx, r)
				if err != nil {
					return r, err
				}
				m := hub.CompanionMessage{ID: hub.CompanionRoundMessageID(r.ID, r.Members, r.NextMember), RoundID: r.ID, GroupID: r.GroupID, GroupRevision: r.GroupRevision, CompanionID: c.CompanionID, Author: c.Profile.Name, Text: text, SessionID: c.SessionID, TurnID: r.ActiveTurnID, Status: "completed", CreatedAt: r.CreatedAt}
				out, err := s.Companions.store.PublishCompanionReply(ctx, r.OwnerID, r.ID, r.Revision, m)
				if err != nil {
					return r, companionError(err)
				}
				want := r
				want.NextMember++
				want.Revision++
				want.Stage = "ready"
				want.ActiveTurnID = ""
				want.ActiveBranchID = ""
				want.BeforeTurnID = ""
				want.PendingPromptSHA256 = ""
				if !reflect.DeepEqual(out, want) {
					return r, companionReceiptError()
				}
				actual, e := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID)
				if e != nil {
					return r, e
				}
				if !reflect.DeepEqual(actual, want) {
					return r, companionReceiptError()
				}
				r = actual
				continue
			default:
				return r, fmt.Errorf("original member ended %s; review effects and explicitly terminate this round; it will not be replayed", turn.Status)
			}
		}
		if r.Stage != "ready" {
			return r, errors.New("unknown group progress requires review")
		}
		if r.KnowledgeFrozen && len(r.KnowledgeCitations) > 0 && knowledgeBlock == "" {
			block, kErr := buildFrozenKnowledgeBlock(ctx, s.Companions.store, group, r.KnowledgeCitations)
			if kErr != nil {
				return r, kErr
			}
			knowledgeBlock = block
		}
		if batchEnd := r.ParallelEnd(); batchEnd > r.NextMember+1 {
			nextRound, batchErr := s.executeCompanionParallelBatch(ctx, group, r, knowledgeBlock, batchEnd)
			if batchErr != nil {
				return nextRound, batchErr
			}
			r = nextRound
			continue
		}
		shared, err := s.companionMemberContext(ctx, group, r, c, knowledgeBlock)
		if err != nil {
			return r, err
		}
		s.mu.Lock()
		prepared, a, err := s.prepareCompanionAdmissionLocked(ctx, c, r.NextMember, shared)
		if err != nil {
			s.mu.Unlock()
			return r, err
		}
		activateCompanionAdmission(&r, a)
		r, err = s.saveCompanionProgress(ctx, r)
		if err != nil {
			s.mu.Unlock()
			return r, err
		}
		turn, execution, done, err := s.Runtime.StartOnBranchOwned(ctx, c.SessionID, r.ActiveBranchID, prepared)
		s.mu.Unlock()
		if err != nil {
			return r, err
		}
		if r.KnowledgeFrozen && len(r.KnowledgeCitations) > 0 {
			if reloaded, reloadErr := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID); reloadErr == nil {
				r.KnowledgeDeliveries = reloaded.KnowledgeDeliveries
			}
		}
		r.ActiveTurnID = turn
		r.Stage = "executing"
		saved, saveErr := s.saveCompanionProgress(context.WithoutCancel(ctx), r)
		if saveErr == nil {
			r = saved
		}
		runErr := s.waitCompanionExecution(ctx, c.SessionID, execution, done)
		if saveErr != nil {
			return r, errors.Join(saveErr, runErr)
		}
		if runErr != nil {
			if ctx.Err() != nil {
				return s.finishCompanionRound(ctx, r, "cancelled", runErr)
			}
			r.Status = "unknown"
			r.Error = boundedProblem(runErr)
			r.Stage = "unknown"
			saved, saveErr = s.saveCompanionProgress(context.WithoutCancel(ctx), r)
			return saved, errors.Join(runErr, saveErr)
		}
		latest, err := s.Store.BranchTurn(context.WithoutCancel(ctx), c.SessionID, r.ActiveBranchID)
		if err != nil {
			return r, err
		}
		if latest.Status == engine.Waiting {
			r.Status = "waiting"
			r.Stage = "waiting"
			return s.saveCompanionProgress(context.WithoutCancel(ctx), r)
		}
	}
	return s.finishCompanionRound(ctx, r, "completed", nil)
}
func (s *HubService) ContinueCompanionGroup(ctx context.Context, owner, id string, expected uint64, target *WaitTarget, approved bool) (hub.CompanionRound, error) {
	ctx, done, err := s.companionOperation(ctx)
	if err != nil {
		return hub.CompanionRound{}, err
	}
	defer done()
	r, err := s.Companions.round(ctx, owner, id)
	if err != nil {
		return r, err
	}
	ctx, groupDone, err := s.companionOperation(ctx, owner+"\x00"+r.GroupID)
	if err != nil {
		return r, err
	}
	defer groupDone()
	if r.Revision != expected {
		return r, hub.ErrCompanionConflict
	}
	if r.Status == "completed" || r.Status == "cancelled" || r.Status == "failed" {
		return r, errors.New("group round is already terminal")
	}
	g, err := s.Companions.readGroup(ctx, owner, r.GroupID)
	if err != nil {
		return r, err
	}
	if g.ScopeRevision != r.GroupRevision || g.ContextMode != r.ContextMode {
		return r, hub.ErrCompanionConflict
	}
	for _, c := range r.Members {
		if err = s.validateCompanionRoute(c.Profile.Target, approved); err != nil {
			return r, err
		}
	}
	for _, c := range r.Roster {
		if err = s.validateCompanionRoute(c.Profile.Target, approved); err != nil {
			return r, err
		}
	}
	r.OperationID = s.Companions.operationIdentity(ctx)
	r, err = s.saveCompanionProgress(ctx, r)
	if err != nil {
		return r, err
	}
	return s.executeCompanionRound(ctx, r, target)
}
func (s *HubService) TerminateCompanionGroup(ctx context.Context, owner, id string, expected uint64, confirmed bool) (hub.CompanionRound, error) {
	ctx, done, err := s.companionOperation(ctx)
	if err != nil {
		return hub.CompanionRound{}, err
	}
	defer done()
	r, err := s.Companions.round(ctx, owner, id)
	if err != nil {
		return r, err
	}
	ctx, groupDone, err := s.companionOperation(ctx, owner+"\x00"+r.GroupID)
	if err != nil {
		return r, err
	}
	defer groupDone()
	if !confirmed || r.Revision != expected {
		return r, hub.ErrCompanionConflict
	}
	for _, c := range r.Members {
		if s.Runtime.SessionActive(c.SessionID) {
			return r, errors.New("stop and join the actual member execution before terminating the round")
		}
	}
	if err := s.checkCompanionCheckpoints(ctx, r); err != nil {
		return r, err
	}
	status := "cancelled"
	if r.NextMember == len(r.Members) {
		status = "completed"
	}
	return s.commitCompanionTerminal(ctx, r, status, "explicit termination; prior effects were not undone and unknown outcomes were not replayed")
}
