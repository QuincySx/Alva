package product

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
)

var errNoCompanionContribution = errors.New("group member returned no publishable answer")

// Reserved edge lines are private even when echoed. Repeated or conflicting
// directives never authorize another execution. Quoted lines inside the body
// (including inside code blocks) remain ordinary text.
func splitRoutingLines(text, marker string, allowLast bool) (value, body string) {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	count := 0
	for len(lines) > 0 {
		line := strings.TrimSpace(lines[0])
		v, ok := strings.CutPrefix(line, marker)
		if !ok && line != "" {
			break
		}
		if ok {
			value = strings.TrimSpace(v)
			count++
		}
		lines = lines[1:]
	}
	if allowLast {
		for len(lines) > 0 {
			line := strings.TrimSpace(lines[len(lines)-1])
			v, ok := strings.CutPrefix(line, marker)
			if !ok && line != "" {
				break
			}
			if ok {
				value = strings.TrimSpace(v)
				count++
			}
			lines = lines[:len(lines)-1]
		}
	}
	if count == 0 {
		return "", text
	}
	body = strings.Join(lines, "\n")
	if count != 1 || body == "" {
		return "", body
	}
	return value, body
}

func parseTriageDirective(text string) (targets []string, body string) {
	raw, body := splitRoutingLines(text, "ALVA_ROUTE=", false)
	for _, part := range strings.FieldsFunc(raw, func(c rune) bool { return c == ',' || c == '，' || c == '、' }) {
		tok := strings.TrimSpace(part)
		if strings.EqualFold(tok, "NONE") || strings.EqualFold(tok, "SKIP") {
			return nil, body
		}
		if tok != "" {
			targets = append(targets, tok)
		}
	}
	return targets, body
}

func parseHandoffDirective(text string) (target string, body string) {
	return splitRoutingLines(text, "ALVA_HANDOFF=", true)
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
	original := text
	switch mode {
	case hub.CompanionContextTriage:
		targets, text = parseTriageDirective(text)
	case hub.CompanionContextHandoff:
		targetTok, text = parseHandoffDirective(text)
	}
	if original != text && strings.TrimSpace(text) == "" {
		return "", errNoCompanionContribution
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

// executeCompanionParallelBatch only starts and joins mutually independent
// work. Sequential, parallel and recovered replies use one publication path.
func (s *HubService) executeCompanionParallelBatch(ctx context.Context, group hub.CompanionGroup, r hub.CompanionRound, knowledgeBlock string, end int) (hub.CompanionRound, error) {
	type run struct {
		prompt, execution, turn string
		done                    <-chan error
		err                     error
	}
	runs := make([]run, end-r.NextMember)
	pending := make([]hub.CompanionAdmission, len(runs))
	for i := range runs {
		slot := r.NextMember + i
		c := r.Members[slot]
		snapshot := r
		snapshot.NextMember = slot
		shared, err := s.companionMemberContext(ctx, group, snapshot, c, knowledgeBlock)
		if err != nil {
			return r, err
		}
		s.mu.Lock()
		runs[i].prompt, pending[i], err = s.prepareCompanionAdmissionLocked(ctx, c, slot, shared)
		s.mu.Unlock()
		if err != nil {
			return r, err
		}
	}
	// Persist all original branch heads and prompt fingerprints *before*
	// starting any work, even if the first receipt never reaches us.
	r.Parallel = pending
	r.Status = "running"
	r, err := s.saveCompanionProgress(ctx, r)
	if err != nil {
		return r, err
	}
	var wg sync.WaitGroup
	for i, a := range r.Parallel {
		sid := r.Members[a.Slot].SessionID
		task := &runs[i]
		s.mu.Lock()
		task.turn, task.execution, task.done, err = s.Runtime.StartOnBranchOwned(ctx, sid, a.BranchID, task.prompt)
		s.mu.Unlock()
		if err != nil {
			break
		}
		wg.Add(1)
		go func() {
			defer wg.Done()
			task.err = s.waitCompanionExecution(ctx, sid, task.execution, task.done)
		}()
	}
	wg.Wait()
	for _, task := range runs {
		err = errors.Join(err, task.err)
	}
	actual, readErr := s.Companions.round(context.WithoutCancel(ctx), r.OwnerID, r.ID)
	if readErr != nil {
		return r, errors.Join(err, readErr)
	}
	if actual.Revision != r.Revision || actual.NextMember != r.NextMember || len(actual.Parallel) != len(pending) {
		return r, errors.Join(err, companionReceiptError())
	}
	for i, a := range actual.Parallel {
		claim := pending[i]
		claim.TurnID = a.TurnID
		// A store without atomic TurnID receipts can still recover using
		// the branch head and exact prompt, like single-member admission.
		if a != claim || runs[i].turn != "" && a.TurnID != "" && a.TurnID != runs[i].turn {
			return r, errors.Join(err, companionReceiptError())
		}
	}
	if ctx.Err() != nil {
		return s.finishCompanionRound(ctx, actual, "cancelled", errors.Join(ctx.Err(), err))
	}
	if err != nil {
		actual.Status = "unknown"
		actual.Error = boundedProblem(err)
		saved, saveErr := s.saveCompanionProgress(context.WithoutCancel(ctx), actual)
		return saved, errors.Join(err, saveErr)
	}
	return actual, nil
}
