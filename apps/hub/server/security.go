package server

import (
	"errors"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/workbench/relay"
	"net/http"
	"time"

	"github.com/QuincySx/Alva/platform/system/loopback"
)

type Config struct {
	Workspace    *relay.Config          `json:"-"`
	Commands     hub.RemoteCommandStore `json:"-"`
	Authority    string
	Token        string `json:"-"`
	PollInterval time.Duration
}

func (c Config) Validate() error {
	if _, err := loopback.New(c.Authority, c.Token); err != nil {
		return err
	}
	if c.PollInterval < 0 || c.PollInterval > time.Second {
		return errors.New("poll interval must be at most one second")
	}
	return nil
}
func (s *Server) authenticate(w http.ResponseWriter, r *http.Request) bool {
	loopback.SecureHeaders(w)
	if status := s.access.Check(r); status != 0 {
		if status == http.StatusUnauthorized {
			w.Header().Set("WWW-Authenticate", "Bearer")
		}
		fail(w, status)
		return false
	}
	return true
}
