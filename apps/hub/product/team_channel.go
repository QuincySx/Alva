package product

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

// teamChannel resolves the viewer before exposing any progress. Stores without
// participant support retain their original lead-only scope.
func (s *HubService) teamChannel(ctx context.Context, store hub.TeamStore, sessionID string) (hub.TeamChannel, error) {
	if channels, ok := store.(hub.TeamChannelStore); ok {
		return channels.TeamChannel(ctx, sessionID)
	}
	team, err := store.TeamForLead(ctx, sessionID)
	if err != nil {
		return hub.TeamChannel{}, err
	}
	out := hub.TeamChannel{Team: team.Team, Self: hub.TeamLead}
	for _, w := range team.Workers {
		m := hub.TeamMember{ID: w.ID, Name: w.Name, Lifecycle: w.Lifecycle, SessionID: w.SessionID}
		detail, err := s.Store.Detail(ctx, w.SessionID)
		if err != nil {
			return hub.TeamChannel{}, err
		}
		m.Workspace, m.Status = detail.Session.Workspace, detail.Session.Status
		if b, err := ActiveBranch(detail); err == nil {
			m.EngineID, m.ModelID = b.Target.EngineID, b.Target.ModelID
		}
		latest, ok, err := s.Teams.latestTaskSummary(ctx, sessionID, team.Team.ID, w.ID)
		if err != nil {
			return hub.TeamChannel{}, err
		}
		if ok {
			m.TaskID, m.TaskSeq, m.TurnID, m.TaskStatus, m.Scope = latest.ID, latest.Sequence, latest.TurnID, latest.Status, latest.Scope
			if latest.Outcome != nil {
				m.Summary = latest.Outcome.Summary
			}
		}
		out.Members = append(out.Members, m)
	}
	return out, nil
}

func (s *HubService) leadChannel(ctx context.Context, leadID string) (hub.TeamChannel, error) {
	ch, err := s.teamChannel(ctx, s.Teams.Store, leadID)
	if err != nil {
		return hub.TeamChannel{}, err
	}
	if ch.Self != hub.TeamLead || ch.Team.LeadSessionID != leadID {
		return hub.TeamChannel{}, hub.ErrNotFound
	}
	return ch, nil
}

func (t *TeamTool) channelDigest(ctx context.Context, store hub.TeamStore) (hub.TeamChannel, error) {
	ch, err := t.Service.teamChannel(ctx, store, t.ProductID)
	if errors.Is(err, hub.ErrNotFound) {
		return hub.TeamChannel{}, nil
	}
	return ch, err
}
