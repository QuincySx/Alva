//go:build desktop

package declarative

import (
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels"
	"testing"
)

func TestResetClearsDraftAndStopsPreview(t *testing.T) {
	stops := 0
	p := New(Config{Preview: &panels.Preview{Stop: func() { stops++ }}}, Host{})
	p.root = "first"
	p.selectedID = "item"
	p.choices["q"] = "option"
	*p.textPtr("q") = " value "
	p.summaryNote = "summary"
	ev := p.collectActionEvent(hub.DeclarativePanelAction{Kind: "submit_feedback"})
	p.Reset()
	if ev.TextAnswers["q"] != "value" || ev.Choices["q"] != "option" || ev.SelectedID != "item" || ev.SummaryNote != "summary" {
		t.Fatal(ev)
	}
	next := p.collectActionEvent(hub.DeclarativePanelAction{})
	if stops != 1 || next.SelectedID != "" || next.SummaryNote != "" || len(next.Choices)+len(next.TextAnswers) != 0 {
		t.Fatal(next, stops)
	}
}

func TestUnknownActionDoesNotReachHost(t *testing.T) {
	p := New(Config{}, Host{})
	p.invokeAction(hub.DeclarativePanelAction{Kind: "unknown"})
	if p.problem == "" || p.acting {
		t.Fatal("unknown action was accepted")
	}
}
