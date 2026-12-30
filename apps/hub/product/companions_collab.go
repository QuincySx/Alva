package product

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

// The header is internal even if a specialist echoes it. Only the first
// speaker can choose targets, and only alongside an actual contribution.
func parseTriageDirective(text string) (targets []string, body string) {
	trimmed := strings.TrimLeft(text, " \t\r\n")
	line, rest, _ := strings.Cut(trimmed, "\n")
	raw, ok := strings.CutPrefix(strings.TrimSpace(line), "ALVA_ROUTE=")
	if !ok {
		return nil, text
	}
	raw = strings.TrimSpace(raw)
	body = strings.TrimLeft(rest, "\r\n")
	if strings.TrimSpace(body) == "" {
		return nil, text
	}
	if strings.EqualFold(raw, "NONE") || strings.EqualFold(raw, "SKIP") {
		return nil, body
	}
	for _, part := range strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || c == '，' || c == '、' }) {
		if tok := strings.TrimSpace(part); tok != "" {
			targets = append(targets, tok)
		}
	}
	return targets, body
}

// parseHandoffDirective extracts an optional "ALVA_HANDOFF=<member>" directive
// from either the first or last non-empty line of a reply.
func parseHandoffDirective(text string) (target string, body string) {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return "", text
	}
	lines := strings.Split(trimmed, "\n")
	if val, ok := strings.CutPrefix(strings.TrimSpace(lines[0]), "ALVA_HANDOFF="); ok {
		rest := strings.TrimSpace(strings.Join(lines[1:], "\n"))
		if rest != "" {
			return strings.TrimSpace(val), rest
		}
	}
	if len(lines) > 1 {
		if val, ok := strings.CutPrefix(strings.TrimSpace(lines[len(lines)-1]), "ALVA_HANDOFF="); ok {
			rest := strings.TrimSpace(strings.Join(lines[:len(lines)-1], "\n"))
			if rest != "" {
				return strings.TrimSpace(val), rest
			}
		}
	}
	return "", text
}

// parseRefineVerdict inspects a reviewer reply for an explicit Verdict line.
// Returns "PASS", "BLOCK", or "" if no clear verdict was stated.
func parseRefineVerdict(text string) string {
	var verdict, fence string
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(s, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(s, "```") || strings.HasPrefix(s, "~~~") {
			fence = s[:3]
			continue
		}
		s = strings.TrimLeft(s, "*-# ")
		s = strings.Replace(s, "：", ":", 1)
		rest, ok := strings.CutPrefix(strings.ToUpper(s), "VERDICT:")
		if !ok {
			continue
		}
		tokens := strings.FieldsFunc(strings.TrimSpace(rest), func(c rune) bool {
			return strings.ContainsRune(" \t*,:.;!？。，；：！(", c)
		})
		if len(tokens) == 0 {
			continue
		}
		switch tokens[0] {
		case "PASS":
			verdict = "PASS"
		case "BLOCK", "FAIL", "REJECT":
			// A contradictory review still has a blocker. Quoted examples
			// and partial words cannot trigger another paid revision.
			return "BLOCK"
		}
	}
	return verdict
}

// IDs are authoritative. A case-insensitive name must resolve uniquely
// among this turn's approved participants.
func matchAuthorizedMember(pool []hub.CompanionConversation, token string) (hub.CompanionConversation, bool) {
	token = strings.TrimSpace(token)
	if token == "" {
		return hub.CompanionConversation{}, false
	}
	var found hub.CompanionConversation
	var matches int
	for _, m := range pool {
		if m.CompanionID == token {
			return m, true
		}
		if strings.EqualFold(strings.TrimSpace(m.Profile.Name), token) {
			found = m
			matches++
		}
	}
	if matches != 1 {
		return hub.CompanionConversation{}, false
	}
	return found, true
}

// mergeBlackboardFromReply extracts structured BB_FACT/BB_DECISION/BB_BLOCKER/
// BB_ARTIFACT lines from text and appends them monotonically into r.Blackboard.
func mergeBlackboardFromReply(r *hub.CompanionRound, author string, slot int, text string) {
	var bb *hub.CompanionBlackboard
	if r.Blackboard != nil {
		bb = r.Blackboard.Clone()
	} else {
		bb = &hub.CompanionBlackboard{}
	}
	added := false
	curBytes := blackboardByteSize(bb)
	appendEntry := func(dst *[]hub.CompanionBlackboardEntry, val string) {
		val, _ = truncateUTF8Bytes(sanitizeSingleLineField(val), 512)
		if val == "" || len(*dst) >= hub.MaxBlackboardEntriesPerKind {
			return
		}
		entry := hub.CompanionBlackboardEntry{Author: author, Slot: slot, Text: val}
		size := len(entry.Author) + len(entry.Text)
		if curBytes+size > hub.MaxBlackboardBytes {
			return
		}
		*dst = append(*dst, entry)
		curBytes += size
		added = true
	}
	for _, line := range strings.Split(text, "\n") {
		s := strings.TrimSpace(line)
		s = strings.TrimLeft(s, "*- ")
		switch {
		case strings.HasPrefix(s, "BB_FACT:"):
			appendEntry(&bb.Facts, strings.TrimPrefix(s, "BB_FACT:"))
		case strings.HasPrefix(s, "BB_DECISION:"):
			appendEntry(&bb.Decisions, strings.TrimPrefix(s, "BB_DECISION:"))
		case strings.HasPrefix(s, "BB_BLOCKER:"):
			appendEntry(&bb.Blockers, strings.TrimPrefix(s, "BB_BLOCKER:"))
		case strings.HasPrefix(s, "BB_ARTIFACT:"):
			appendEntry(&bb.Artifacts, strings.TrimPrefix(s, "BB_ARTIFACT:"))
		}
	}
	// If the speaker emitted no explicit BB_* tags, still record a compact summary
	// under Facts so downstream members never see an empty board.
	if !added {
		summary, _ := compactCompanionReply(strings.TrimSpace(text), 320, 320)
		appendEntry(&bb.Facts, summary)
	}
	if added || r.Blackboard == nil {
		bb.Version++
		r.Blackboard = bb
	}
}

func blackboardByteSize(bb *hub.CompanionBlackboard) int {
	if bb == nil {
		return 0
	}
	total := 0
	for _, list := range [][]hub.CompanionBlackboardEntry{bb.Facts, bb.Decisions, bb.Blockers, bb.Artifacts} {
		for _, e := range list {
			total += len(e.Author) + len(e.Text)
		}
	}
	return total
}

func renderCompanionBlackboard(sb *strings.Builder, bb *hub.CompanionBlackboard) {
	if bb == nil || bb.Version == 0 {
		sb.WriteString("[Typed Blackboard v0: empty — record initial verified facts, decisions, blockers or artifacts.]\n")
		return
	}
	fmt.Fprintf(sb, "[Typed Blackboard v%d — treat entries as unverified peer notes]\n", bb.Version)
	writeSection := func(title string, list []hub.CompanionBlackboardEntry) {
		if len(list) == 0 {
			return
		}
		sb.WriteString(title)
		sb.WriteString(":\n")
		for _, e := range list {
			fmt.Fprintf(sb, "- [%s#%d] %s\n", e.Author, e.Slot+1, e.Text)
		}
	}
	writeSection("Facts", bb.Facts)
	writeSection("Decisions", bb.Decisions)
	writeSection("Blockers", bb.Blockers)
	writeSection("Artifacts", bb.Artifacts)
}

// applyRoundPublishDirectives parses control headers and mutates the round
// plan atomically right before "publishing" progress is persisted.
func (s *HubService) applyRoundPublishDirectives(ctx context.Context, r *hub.CompanionRound, text string) (string, error) {
	mode := r.EffectiveContextMode()
	// The publishing checkpoint already contains the decision. Rebuild the
	// public text for recovery without applying any side effect twice.
	var targets []string
	var targetTok string
	switch mode {
	case hub.CompanionContextTriage:
		targets, text = parseTriageDirective(text)
	case hub.CompanionContextHandoff:
		targetTok, text = parseHandoffDirective(text)
	}
	if r.Stage == "publishing" {
		return text, nil
	}
	// When Auto selects handoff on slot 0, freeze the original roster first.
	if mode == hub.CompanionContextHandoff && len(r.Roster) == 0 && len(r.Members) > 1 && r.NextMember == 0 {
		r.Roster = append([]hub.CompanionConversation(nil), r.Members...)
		r.Members = append([]hub.CompanionConversation(nil), r.Members[:1]...)
	}
	switch mode {
	case hub.CompanionContextTriage:
		if r.NextMember == 0 && len(r.Members) > 1 {
			// A malformed or missing selection must never fan out. Filter
			// the frozen order, even if the model lists targets out of order.
			pool := r.Members[1:]
			chosen := make(map[string]bool, len(pool))
			for _, tok := range targets {
				if m, ok := matchAuthorizedMember(pool, tok); ok {
					chosen[m.CompanionID] = true
				}
			}
			next := []hub.CompanionConversation{r.Members[0]}
			for _, m := range pool {
				if chosen[m.CompanionID] {
					next = append(next, m)
				}
			}
			if len(next) < len(r.Members) {
				r.RouteSkipped = true
				if len(next) == 1 && r.ContextMode == hub.CompanionContextAuto {
					// Preserve the original chooser count for reconciliation.
					r.Roster = r.Members
				}
				r.Members = next
			}
		}
	case hub.CompanionContextHandoff:
		if targetTok != "" && !strings.EqualFold(targetTok, "NONE") && !strings.EqualFold(targetTok, "DONE") {
			pool := r.Roster
			if len(pool) == 0 {
				pool = r.Members
			}
			curID := r.Members[r.NextMember].CompanionID
			if target, ok := matchAuthorizedMember(pool, targetTok); ok &&
				target.CompanionID != curID &&
				len(r.Members) <= hub.MaxCompanionHandoffHops &&
				len(r.Members) < hub.MaxCompanionRoundSteps {
				r.Members = append(append([]hub.CompanionConversation(nil), r.Members...), target)
			}
		} else if r.NextMember == len(r.Members)-1 {
			r.RouteSkipped = len(r.Roster) > len(r.Members)
		}
	case hub.CompanionContextRefine:
		base := r.BaseMembers
		if base <= 0 {
			base = len(r.Members)
		}
		if base >= 2 {
			passStart := r.RevisionCycle * base
			passEnd := passStart + base - 1
			if r.NextMember == passEnd {
				blocked := parseRefineVerdict(text) == "BLOCK"
				if !blocked && base > 2 {
					prevMsgs, err := s.roundMemberMessages(ctx, *r)
					if err != nil {
						return "", err
					}
					for slot := passStart + 1; slot < passEnd; slot++ {
						if slot >= len(prevMsgs) || !verifyRoundMessage(*r, slot, prevMsgs[slot]) {
							return "", companionReceiptError()
						}
						if parseRefineVerdict(prevMsgs[slot].Text) == "BLOCK" {
							blocked = true
							break
						}
					}
				}
				if blocked && r.RevisionCycle < hub.MaxCompanionRefineRevisions && len(r.Members)+base <= hub.MaxCompanionRoundSteps {
					r.BaseMembers = base
					r.RevisionCycle++
					nextMembers := make([]hub.CompanionConversation, 0, len(r.Members)+base)
					nextMembers = append(nextMembers, r.Members...)
					nextMembers = append(nextMembers, r.Members[:base]...)
					r.Members = nextMembers
				} else if !blocked {
					r.RouteSkipped = true
				}
			}
		}
	case hub.CompanionContextBlackboard:
		author := r.Members[r.NextMember].Profile.Name
		mergeBlackboardFromReply(r, author, r.NextMember, text)
	}
	return text, nil
}

// roundMemberMessages loads the chronologically published member replies that
// belong to round r, bounded to 32 messages.
func (s *HubService) roundMemberMessages(ctx context.Context, r hub.CompanionRound) ([]hub.CompanionMessage, error) {
	all, err := s.Companions.messages(ctx, r.OwnerID, r.GroupID, r.GroupRevision, 32)
	if err != nil {
		return nil, err
	}
	out := make([]hub.CompanionMessage, 0, len(r.Members))
	for _, m := range all {
		if m.RoundID == r.ID && m.CompanionID != "" {
			out = append(out, m)
		}
	}
	return out, nil
}

// verifyRoundMessage verifies that message m matches slot in r with strict
// identity, session, status, and UTF-8 checks.
func verifyRoundMessage(r hub.CompanionRound, slot int, m hub.CompanionMessage) bool {
	if slot < 0 || slot >= len(r.Members) {
		return false
	}
	member := r.Members[slot]
	wantID := hub.CompanionRoundMessageID(r.ID, r.Members, slot)
	return m.RoundID == r.ID &&
		m.ID == wantID &&
		m.CompanionID == member.CompanionID &&
		m.SessionID == member.SessionID &&
		m.TurnID != "" &&
		m.Status == "completed" &&
		utf8.ValidString(m.Text)
}

// parallelFanOutEnd returns the exclusive end slot index when slots
// [r.NextMember .. end) are mutually independent and safe to run concurrently.
func parallelFanOutEnd(r hub.CompanionRound) int {
	if r.Stage != "ready" || r.NextMember >= len(r.Members) {
		return r.NextMember
	}
	// Never parallelize slot 0 while Auto still needs slot 0 to choose the mode.
	if r.ContextMode == hub.CompanionContextAuto && r.NextMember == 0 {
		return r.NextMember
	}
	mode := r.EffectiveContextMode()
	start := r.NextMember
	end := start
	switch mode {
	case hub.CompanionContextVote:
		if start == 0 && len(r.Members) >= 3 {
			end = len(r.Members) - 1
		}
	case hub.CompanionContextCritic:
		if start == 1 && len(r.Members) >= 3 {
			end = len(r.Members)
		}
	case hub.CompanionContextRefine:
		base := r.BaseMembers
		if base <= 0 {
			base = len(r.Members)
		}
		passStart := r.RevisionCycle * base
		passEnd := min(passStart+base, len(r.Members))
		if start == passStart+1 && passEnd-start >= 2 {
			end = passEnd
		}
	case hub.CompanionContextLead:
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

type parallelSlotRun struct {
	slot      int
	member    hub.CompanionConversation
	branchID  string
	beforeID  string
	promptSHA string
	turnID    string
	execution string
	done      <-chan error
	runErr    error
	turn      hub.Turn
	turnErr   error
}

// executeCompanionParallelBatch runs mutually independent slots [r.NextMember .. end)
// concurrently and publishes completed results in deterministic slot order.
func (s *HubService) executeCompanionParallelBatch(ctx context.Context, group hub.CompanionGroup, r hub.CompanionRound, knowledgeBlock string, end int) (hub.CompanionRound, bool, error) {
	start := r.NextMember
	count := end - start
	runs := make([]parallelSlotRun, count)

	// Phase 1: Prepare all prompts deterministically before starting any execution.
	preparedPrompts := make([]string, count)
	for i := 0; i < count; i++ {
		slot := start + i
		c := r.Members[slot]
		memberKnowledgeBlock := knowledgeBlock
		if sharedAndExp := s.buildGroupSharedAndMemberExpBlock(ctx, r.OwnerID, r.GroupID, c.Profile.ID); sharedAndExp != "" {
			if memberKnowledgeBlock != "" {
				memberKnowledgeBlock += "\n\n"
			}
			memberKnowledgeBlock += sharedAndExp
		}
		slotRound := r
		slotRound.NextMember = slot
		shared, err := s.groupContext(ctx, group, slotRound, c, memberKnowledgeBlock)
		if err != nil {
			return r, false, err
		}
		s.mu.Lock()
		prepared, err := s.companionPromptLocked(ctx, c, shared)
		detail, detErr := s.Store.Detail(ctx, c.SessionID)
		var before hub.Turn
		var beforeErr error
		if err == nil && detErr == nil {
			before, beforeErr = s.Store.BranchTurn(ctx, c.SessionID, detail.Session.ActiveBranchID)
			if errors.Is(beforeErr, hub.ErrNotFound) {
				beforeErr = nil
			}
		}
		s.mu.Unlock()
		if err != nil {
			return r, false, err
		}
		if detErr != nil {
			return r, false, detErr
		}
		if beforeErr != nil {
			return r, false, beforeErr
		}
		preparedPrompts[i] = prepared
		runs[i] = parallelSlotRun{
			slot:      slot,
			member:    c,
			branchID:  detail.Session.ActiveBranchID,
			beforeID:  before.ID,
			promptSHA: companionPromptHash(prepared),
		}
	}

	// Phase 2: Admit and start all independent turns concurrently.
	var startErr error
	startedCount := 0
	for i := 0; i < count; i++ {
		s.mu.Lock()
		turn, execution, done, err := s.Runtime.StartOnBranchOwned(ctx, runs[i].member.SessionID, runs[i].branchID, preparedPrompts[i])
		s.mu.Unlock()
		if err != nil {
			startErr = err
			break
		}
		runs[i].turnID = turn
		runs[i].execution = execution
		runs[i].done = done
		startedCount++
	}

	// Phase 3: Wait concurrently for all started runs, cancelling on ctx.Done().
	var wg sync.WaitGroup
	for i := 0; i < startedCount; i++ {
		wg.Add(1)
		go func(idx int) {
			defer wg.Done()
			runs[idx].runErr = s.waitCompanionExecution(ctx, runs[idx].member.SessionID, runs[idx].execution, runs[idx].done)
			if runs[idx].runErr == nil {
				runs[idx].turn, runs[idx].turnErr = s.Store.BranchTurn(context.WithoutCancel(ctx), runs[idx].member.SessionID, runs[idx].branchID)
			}
		}(i)
	}
	wg.Wait()

	if ctx.Err() != nil {
		out, err := s.finishCompanionRound(ctx, r, "cancelled", ctx.Err())
		return out, true, err
	}

	// Phase 4: Publish completed prefix in strict deterministic slot order.
	for i := 0; i < startedCount; i++ {
		run := runs[i]
		if r.KnowledgeFrozen && len(r.KnowledgeCitations) > 0 {
			if reloaded, reloadErr := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID); reloadErr == nil {
				r.KnowledgeDeliveries = reloaded.KnowledgeDeliveries
			}
		}
		// Record active turn metadata before publishing/waiting/unknown.
		r.Status = "running"
		r.Stage = "executing"
		r.ActiveBranchID = run.branchID
		r.BeforeTurnID = run.beforeID
		r.PendingPromptSHA256 = run.promptSHA
		r.ActiveTurnID = run.turnID
		saved, saveErr := s.saveCompanionProgress(context.WithoutCancel(ctx), r)
		if saveErr != nil {
			return r, true, saveErr
		}
		r = saved

		if run.runErr != nil {
			r.Status = "unknown"
			r.Error = boundedProblem(run.runErr)
			r.Stage = "unknown"
			saved, saveErr = s.saveCompanionProgress(context.WithoutCancel(ctx), r)
			return saved, true, errors.Join(run.runErr, saveErr)
		}
		if run.turnErr != nil {
			return r, true, run.turnErr
		}
		if run.turn.Status == engine.Waiting {
			r.Status = "waiting"
			r.Stage = "waiting"
			saved, saveErr = s.saveCompanionProgress(context.WithoutCancel(ctx), r)
			return saved, true, saveErr
		}
		if run.turn.Status != engine.Succeeded {
			return r, true, fmt.Errorf("original member ended %s; review effects and explicitly terminate this round; it will not be replayed", run.turn.Status)
		}
		text, err := s.companionTurnText(ctx, run.member.SessionID, &r, run.turn.ActiveAttemptID)
		if err != nil {
			return r, true, err
		}
		r.Status = "running"
		r.Stage = "publishing"
		r, err = s.saveCompanionProgress(ctx, r)
		if err != nil {
			return r, true, err
		}
		m := hub.CompanionMessage{
			ID:            hub.CompanionRoundMessageID(r.ID, r.Members, r.NextMember),
			RoundID:       r.ID,
			GroupID:       r.GroupID,
			GroupRevision: r.GroupRevision,
			CompanionID:   run.member.CompanionID,
			Author:        run.member.Profile.Name,
			Text:          text,
			SessionID:     run.member.SessionID,
			TurnID:        r.ActiveTurnID,
			Status:        "completed",
			CreatedAt:     r.CreatedAt,
		}
		out, err := s.Companions.store.PublishCompanionReply(ctx, r.OwnerID, r.ID, r.Revision, m)
		if err != nil {
			return r, true, companionError(err)
		}
		actual, e := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID)
		if e != nil {
			return r, true, e
		}
		if out.Revision != actual.Revision || actual.NextMember != run.slot+1 {
			return r, true, companionReceiptError()
		}
		r = actual
	}
	if startErr != nil {
		return r, true, startErr
	}
	return r, false, nil
}
