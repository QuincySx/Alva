//go:build desktop

package artifacts

import (
	"testing"

	"github.com/QuincySx/Alva/apps/artideck"
)

func TestFeedbackIsDetachedAndClearedOnWorkspaceChange(t *testing.T) {
	var s panelState
	saved := artideck.Feedback{Choices: map[string]string{"q": "a"}, TextAnswers: map[string]string{"q": "initial"}, SummaryNote: "summary"}
	s.applyFeedback(saved, true)
	*s.textPtr("q") = "  revised  "
	*s.notePtr("empty") = " "
	s.choices["q"] = "b"
	payload := s.buildFeedbackPayload("first")
	if payload.TextAnswers["q"] != "revised" || payload.Notes != nil || saved.TextAnswers["q"] != "initial" || saved.Choices["q"] != "a" {
		t.Fatal(payload, saved)
	}
	s.resetWorkspace("next")
	next := s.buildFeedbackPayload("second")
	if next.Choices != nil || next.TextAnswers != nil || next.SummaryNote != "" || s.currentSubmitted || payload.Choices["q"] != "b" {
		t.Fatal(next, payload)
	}
}
