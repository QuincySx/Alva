package product

import (
	"context"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
)

// SplitChatTarget is resolved from the saved destination, never from the
// title, tab URI or a client-provided role. Ordinary chats have no binding.
type SplitChatTarget struct {
	TeamID, WorkerID, WorkerName string
	Profile                      hub.CompanionProfile
	GroupID                      string
}

func (s *HubService) SplitChatTarget(ctx context.Context, lead, session string) (SplitChatTarget, error) {
	var out SplitChatTarget
	if lead == "" || session == "" {
		return out, hub.ErrNotFound
	}
	if s.Teams != nil {
		if channels, ok := s.Teams.Store.(hub.TeamChannelStore); ok {
			channel, err := channels.TeamChannel(ctx, session)
			if err != nil && !errors.Is(err, hub.ErrNotFound) {
				return out, err
			}
			if err == nil && channel.Self != hub.TeamLead {
				if channel.Team.LeadSessionID != lead {
					return out, hub.ErrNotFound
				}
				for _, m := range channel.Members {
					if m.ID == channel.Self {
						return SplitChatTarget{TeamID: channel.Team.ID, WorkerID: m.ID, WorkerName: m.Name}, nil
					}
				}
				return out, hub.ErrNotFound
			}
		}
	}
	if s.Companions != nil {
		c, err := s.Companions.Session(ctx, session)
		if err != nil && !errors.Is(err, hub.ErrNotFound) {
			return out, err
		}
		if err == nil {
			if c.OwnerID != hub.LocalCompanionOwner {
				return out, hub.ErrNotFound
			}
			profile, err := s.Companions.Read(ctx, c.OwnerID, c.CompanionID)
			if err != nil {
				return out, err
			}
			out.Profile, out.GroupID = profile, c.GroupID
		}
	}
	return out, nil
}

type WorkerThread struct {
	Page    hub.TeamThreadPage
	Pump    WorkerPumpStatus
	Pending int
}

// WorkerThread exposes bounded, bidirectional mail to the owning lead. It
// neither consumes the worker's cursor nor loads its conversation history.
func (s *HubService) WorkerThread(ctx context.Context, lead, team, worker string, after, before uint64) (WorkerThread, error) {
	if s.Teams == nil {
		return WorkerThread{}, hub.ErrNotFound
	}
	store, ok := s.Teams.Store.(hub.TeamThreadStore)
	if !ok {
		return WorkerThread{}, errors.New("team thread unavailable")
	}
	page, err := store.TeamThread(ctx, lead, team, worker, after, before)
	if err != nil {
		return WorkerThread{}, err
	}
	if page.Team.ID != team || page.Team.LeadSessionID != lead || page.Member.ID != worker || page.Member.SessionID == "" {
		return WorkerThread{}, hub.ErrNotFound
	}
	out := WorkerThread{Page: page, Pump: s.Teams.Status(worker)}
	if s.MayHavePendingInteractions(page.Member.SessionID) {
		items, e := s.PendingInteractions(ctx, page.Member.SessionID)
		if e != nil {
			return WorkerThread{}, e
		}
		out.Pending = len(items)
	}
	return out, nil
}

// PostWorkerNote sends exactly one explicit note on the lead channel. It does
// not enqueue, resume, approve or inject text into a running task.
func (s *HubService) PostWorkerNote(ctx context.Context, lead, team, worker, body string) (hub.TeamMessage, error) {
	if s.Teams == nil || worker == "" || worker != strings.TrimSpace(worker) || worker == hub.TeamLead || worker == "all" {
		return hub.TeamMessage{}, hub.ErrNotFound
	}
	store, ok := s.Teams.Store.(hub.TeamMailboxStore)
	if !ok {
		return hub.TeamMessage{}, errors.New("team mailbox unavailable")
	}
	return store.PostTeamMessage(ctx, lead, team, hub.TeamLead, worker, "", body)
}
