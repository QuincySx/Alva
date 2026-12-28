package bootstrap

import (
	"context"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/storage"
)

const pluginsModuleName = "plugins"

func (a *Application) mountPluginsModule(ctx context.Context, config Config, dir string) error {
	if !a.features.Plugins {
		return nil
	}
	openPlugins := config.OpenPlugins
	if openPlugins == nil {
		openPlugins = LocalPluginRegistry
	}
	pluginStore, err := openPlugins(ctx, dir)
	if !storage.Missing(pluginStore) {
		a.pluginRegistry = pluginStore
	}
	if err != nil {
		return err
	}
	svc, err := product.NewPluginsService(a.pluginRegistry, dir)
	if err != nil {
		return err
	}
	a.deps.Plugins = svc
	a.deps.ArtifactFeedback = NewArtideckFeedbackDriver()
	return a.modules.register(Module{Name: pluginsModuleName, Close: svc.Close})
}
