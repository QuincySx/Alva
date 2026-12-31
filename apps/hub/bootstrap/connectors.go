package bootstrap

import (
	"context"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/imbridge"
)

const connectorsModuleName = "connectors"

// ConnectorsFilePath returns the isolated connectors.json path under Hub's
// private data directory.
func ConnectorsFilePath(dataDir string) string {
	return filepath.Join(dataDir, "connectors.json")
}

func (a *Application) mountConnectorsModule(dir string) error {
	svc, err := product.NewConnectorService(ConnectorsFilePath(dir))
	if err != nil {
		return err
	}
	router := imbridge.NewRouter()
	if err := svc.AttachRouter(router); err != nil {
		return err
	}
	a.Connectors = svc
	a.IMRouter = router
	a.deps.Connectors = svc
	return a.modules.register(Module{
		Name: connectorsModuleName,
		Close: func(context.Context) error {
			return svc.Close()
		},
	})
}
