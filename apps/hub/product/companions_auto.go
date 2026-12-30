package product

import (
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

// The first approved participant chooses while doing its own work. No separate
// provider request, tools, profile data or additional participants are needed.
const companionAutoInstructions = `[Choose how later speakers collaborate this turn. Respect the request and share only needed evidence.
Start your final reply with ALVA_MODE=<mode> on its own line. Replace <mode> with one of:
independent: separate parallel opinions, no peer messages.
relay: each step needs the previous result. Do step one.
board: combine several findings. Each speaker sees earlier summaries.
critic: provide a candidate for one-pass double-blind review.
refine: provide a candidate for double-blind review with automatic revision on BLOCK.
lead: 3+ speakers only. Brief the middle specialists in parallel; the last speaker synthesizes.
vote: 3+ speakers only. Blind parallel candidates; the last speaker judges and picks the best.
triage: line 2 must be ALVA_ROUTE=name1,name2 (only needed names from this round order) or ALVA_ROUTE=NONE, then your brief.
handoff: end with ALVA_HANDOFF=name from this round order only when passing to a specialist.
blackboard: collaborate via structured Facts/Decisions/Blockers/Artifacts slots instead of raw chat.
history: later speakers need earlier group discussion.
Then give your contribution. For long replies end with a short Handoff: line of results, blockers and references.]
`

// The reserved line is private to the chooser, including when a model
// proposes an unsupported mode. A choice without a contribution is invalid.
func splitAutoHeader(text string) (string, string) {
	line, body, _ := strings.Cut(strings.TrimLeft(text, " \t\r\n"), "\n")
	value, ok := strings.CutPrefix(strings.TrimSpace(line), "ALVA_MODE=")
	if !ok {
		return "", text
	}
	if strings.TrimSpace(body) == "" {
		return "", ""
	}
	return strings.TrimSpace(value), body
}

// Reconciliation verifies the choice against the same successful Turn.
func acceptAutoChoice(r *hub.CompanionRound, value string) error {
	if r.ContextMode != hub.CompanionContextAuto || r.NextMember != 0 {
		return nil
	}
	mode, source := hub.CompanionContextIndependent, "fallback"
	speakers := max(len(r.Members), len(r.Roster))
	if speakers == 1 {
		source = "solo"
	} else if value != "" {
		candidate := hub.CompanionContextMode(value)
		if value == "history" {
			candidate = hub.CompanionContextHistory
		}
		if candidate.CanAutoSelect(speakers) {
			mode, source = candidate, "model"
		}
	}
	if r.SelectionSource != "" && (r.SelectedMode != mode || r.SelectionSource != source) {
		return hub.ErrCompanionConflict
	}
	r.SelectedMode, r.SelectionSource = mode, source
	return nil
}
