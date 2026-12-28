package bootstrap

import (
	"context"

	"github.com/QuincySx/Alva/platform/storage"
)

func (a *Application) mountRemoteModule(ctx context.Context, config Config, dir string) error {
	if !a.features.Remote {
		return nil
	}
	openRemote := config.OpenRemoteCommands
	if openRemote == nil {
		openRemote = LocalRemoteCommandStore
	}
	remoteStore, err := openRemote(ctx, dir)
	if !storage.Missing(remoteStore) {
		a.remoteCommands = remoteStore
	}
	if err != nil {
		return err
	}
	a.deps.RemoteCommands = a.remoteCommands
	return nil
}
