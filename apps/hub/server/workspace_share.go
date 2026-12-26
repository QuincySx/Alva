package server

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench/guishare"
	"github.com/QuincySx/Alva/apps/hub/workbench/guishare/hubadapter"
)

// Admission is owner-only on the authenticated loopback API. A guest
// receives only an expiring, single-session invitation, never the API token.
type invitation struct {
	slot guishare.Slot
}

func (i *invitation) close() { i.slot.Close() }

func (s *Server) workspaceShare(w http.ResponseWriter, r *http.Request, id string) {
	if s.config.Workspace == nil {
		fail(w, 404)
		return
	}
	if _, err := query(r); err != nil {
		fail(w, 400)
		return
	}
	var ask struct {
		Write bool `json:"write"`
	}
	switch r.Method {
	case http.MethodPost:
		if !decode(w, r, &ask, 1024) {
			return
		}
	case http.MethodDelete:
	default:
		fail(w, 405)
		return
	}
	select {
	case <-s.done:
		fail(w, 503)
		return
	default:
	}
	if r.Method == http.MethodDelete {
		if !s.invitation.slot.RevokeSession(id) {
			fail(w, 404)
			return
		}
		w.WriteHeader(http.StatusNoContent)
		return
	}
	config := *s.config.Workspace
	config.Lifetime = 30 * time.Minute
	config.AllowInput = ask.Write
	inv, err := s.invitation.slot.Open(r.Context(), context.Background(), s.done, id, ask.Write, 12*time.Second, func(ctx context.Context, announce func(string) error) error {
		return guishare.ShareWithStore(ctx, hubadapter.Wrap(s.service), s.config.Commands, id, config, announce)
	})
	switch {
	case err == nil:
		if r.Context().Err() != nil {
			_ = s.invitation.slot.Revoke(inv.ID)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		respond(w, http.StatusCreated, map[string]any{"link": inv.Link, "write": ask.Write, "lifetime_seconds": 1800})
	case errors.Is(err, guishare.ErrInvitationActive):
		fail(w, 409)
	case errors.Is(err, guishare.ErrInvitationAborted):
		fail(w, 503)
	case errors.Is(err, guishare.ErrInvitationFailed):
		fail(w, 502)
	case errors.Is(err, guishare.ErrInvitationTimeout):
		fail(w, 504)
	case errors.Is(err, context.Canceled), errors.Is(err, context.DeadlineExceeded):
	default:
		fail(w, 502)
	}
}
