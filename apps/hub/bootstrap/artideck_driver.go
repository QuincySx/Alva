package bootstrap

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/artideck"
	"github.com/QuincySx/Alva/apps/hub/product"
)

type artideckFeedbackDriver struct{}

// NewArtideckFeedbackDriver returns the outer bootstrap adapter connecting
// product.ArtifactFeedbackDriver to apps/artideck so apps/hub/product stays
// decoupled from concrete artifact packages.
func NewArtideckFeedbackDriver() product.ArtifactFeedbackDriver {
	return artideckFeedbackDriver{}
}

func (artideckFeedbackDriver) ValidateArtifactID(artifactID string) error {
	if !artideck.ValidID(artifactID) {
		return fmt.Errorf("%w: %q", artideck.ErrInvalidID, artifactID)
	}
	return nil
}

func (artideckFeedbackDriver) SaveFeedbackEnvelope(workspace string, req product.ArtifactFeedbackSubmitRequest) (uint64, string, error) {
	saved, err := artideck.SaveFeedback(workspace, artideck.Feedback{
		ArtifactID:       req.ArtifactID,
		ArtifactRevision: req.ArtifactRevision,
		ArtifactSHA256:   req.ArtifactSHA256,
		Choices:          req.Choices,
		TextAnswers:      req.TextAnswers,
		Notes:            req.Notes,
		SummaryNote:      req.SummaryNote,
	})
	if err != nil {
		return 0, "", err
	}
	ev := artideck.FeedbackEvent{
		Seq:              saved.Seq,
		ArtifactID:       saved.ArtifactID,
		ArtifactRevision: saved.ArtifactRevision,
		ArtifactSHA256:   saved.ArtifactSHA256,
		Choices:          saved.Choices,
		TextAnswers:      saved.TextAnswers,
		Notes:            saved.Notes,
		SummaryNote:      saved.SummaryNote,
		SubmittedAt:      saved.SubmittedAt,
		State:            saved.State,
	}
	envelope, _ := artideck.FormatFeedbackEnvelope(ev)
	return ev.Seq, envelope, nil
}

func (artideckFeedbackDriver) LoadFeedbackEnvelope(workspace, artifactID string, seq uint64) (string, error) {
	events, err := artideck.ListFeedbackEvents(workspace, artifactID)
	if err != nil {
		return "", err
	}
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].Seq == seq {
			envelope, _ := artideck.FormatFeedbackEnvelope(events[i])
			return envelope, nil
		}
	}
	return "", fmt.Errorf("feedback event seq %d not found for artifact %q", seq, artifactID)
}

func (artideckFeedbackDriver) ReadWaiterState(workspace, artifactID string) (product.ArtifactWaiterState, error) {
	state, err := artideck.ReadAgentState(workspace, artifactID)
	if err != nil {
		return product.ArtifactWaiterState{}, err
	}
	out := product.ArtifactWaiterState{
		DeliveredSeq: state.DeliveredSeq,
		AckedSeq:     state.AckedSeq,
	}
	if lease := state.Waiter; lease != nil && strings.TrimSpace(lease.WaiterID) != "" && strings.TrimSpace(lease.ExpiresAt) != "" {
		exp, err := time.Parse(time.RFC3339Nano, lease.ExpiresAt)
		if err != nil {
			exp, err = time.Parse(time.RFC3339, lease.ExpiresAt)
		}
		if err == nil {
			out.HasWaiter = true
			out.WaiterMinSeq = lease.MinSeq
			out.WaiterExpiry = exp
		}
	}
	return out, nil
}

var _ product.ArtifactFeedbackDriver = artideckFeedbackDriver{}
