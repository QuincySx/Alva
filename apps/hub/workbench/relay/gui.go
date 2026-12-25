package relay

import (
	"context"
	"errors"
	"github.com/QuincySx/Alva/apps/hub/workbench/syncwire"
	"time"
)

// The host binds a single conversation before registration. No session,
// workspace, route, credential or executable is addressable by the guest.
type GUIAction = syncwire.Action
type Answer = syncwire.Answer
type GUIHandler func(context.Context, <-chan GUIAction, func(syncwire.GUI) bool)

func ShareGUI(ctx context.Context, cfg Config, handler GUIHandler, announce func(string) error) error {
	if cfg.VTStream || handler == nil || announce == nil || cfg.Lifetime <= 0 || cfg.Lifetime > time.Hour || cfg.FilesRoot != "" || cfg.TerminalID != "" || cfg.Backend != "" {
		return errors.New("invalid session invitation")
	}
	remote, err := cfg.remote(ctx)
	if err != nil {
		return err
	}
	tls, err := cfg.viewerTLS()
	if err != nil {
		return err
	}
	h := host{gui: handler}
	if remote != nil {
		return remote.share(ctx, h, cfg.Lifetime, announce)
	}
	return serve(ctx, h, cfg, tls, announce)
}
