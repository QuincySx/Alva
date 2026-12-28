package bootstrap

import (
	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/apps/gateway"
	"github.com/QuincySx/Alva/apps/hub/product"
)

const (
	developerModuleName = "developer"
	gatewayModuleName   = "gateway"
)

func (a *Application) mountDeveloperModule(config Config, connections *product.ConnectionsService, connectionsOnly bool) error {
	if !a.features.Developer {
		return nil
	}
	developerRoutes := append([]developer.Route(nil), config.DeveloperRoutes...)
	if !config.Demo && !connectionsOnly {
		developerRoutes = append(developerRoutes, developer.Route{ID: "configured", Protocol: config.ProviderKind, Provider: config.Provider})
	}
	svc, err := developer.NewServiceWithSource(developerRoutes, connectionDeveloperSource{connections: connections})
	if err != nil {
		return err
	}
	a.deps.Developer = svc
	return a.modules.register(Module{Name: developerModuleName, Close: svc.Close})
}

func (a *Application) mountGatewayModule(config Config, connectionsOnly bool) error {
	if config.Demo || connectionsOnly {
		return nil
	}
	svc, err := gateway.NewLocal(map[string]gateway.Route{"alva": {Kind: config.ProviderKind, Provider: config.Provider}})
	if err != nil {
		return err
	}
	a.deps.Gateway = svc
	return a.modules.register(Module{Name: gatewayModuleName, Close: svc.Close})
}
