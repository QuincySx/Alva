package desktopapi

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/imbridge"
)

func TestConnectorsPortRPCRoundTripAndRevocationError(t *testing.T) {
	path, ln := listenRPCTestSocket(t)
	ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
	defer cancel()

	svc, err := product.NewConnectorService(filepath.Join(t.TempDir(), "connectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	router := imbridge.NewRouter()
	if err := svc.AttachRouter(router); err != nil {
		t.Fatal(err)
	}

	done := make(chan error, 1)
	go func() {
		done <- Serve(ctx, ln, func(context.Context, []byte) (*Owner, error) {
			return &Owner{
				Client:     &Client{Operations: &fileFixture{}, Connectors: svc},
				Compatible: func([]byte) bool { return true },
				Close:      func(context.Context) error { return svc.Close() },
			}, nil
		})
	}()

	lease, err := Connect(ctx, path, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if lease.Client.Connectors == nil {
		t.Fatal("expected remote client ConnectorsPort populated")
	}

	saved, err := lease.Client.Connectors.Save(hub.IMConnector{
		ID:       "feishu-rpc",
		Name:     "Feishu RPC",
		Platform: hub.IMPlatformFeishu,
		Enabled:  true,
		Bindings: []hub.ConnectorRouteBinding{{
			ID:           "b1",
			ChatID:       "oc_rpc_1",
			TargetKind:   hub.ConnectorTargetFactory,
			TargetID:     "factory-1",
			Workspace:    "/repo/alva",
			CustomPrompt: "Keep concise.",
			OwnerID:      "ou_owner",
		}},
	})
	if err != nil {
		t.Fatalf("remote Save failed: %v", err)
	}
	if !router.IsEnabled() {
		t.Fatal("remote Save must immediately enable host IMRouter")
	}
	if list := lease.Client.Connectors.List(); len(list) != 1 || list[0].ID != saved.ID {
		t.Fatalf("unexpected remote List: %+v", list)
	}

	// Remote SetEnabled(false) immediately disables host IMRouter and surfaces ErrConnectorUnavailable over RPC.
	if _, err := lease.Client.Connectors.SetEnabled(saved.ID, false); err != nil {
		t.Fatalf("remote SetEnabled(false) failed: %v", err)
	}
	if router.IsEnabled() {
		t.Fatal("remote SetEnabled(false) must immediately disable host IMRouter")
	}
	resolved, err := lease.Client.Connectors.ResolveBinding(saved.ID, "oc_rpc_1")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || resolved.Status != hub.ConnectorStatusDisabled {
		t.Fatalf("expected ErrConnectorUnavailable+Disabled over RPC, err=%v resolved=%+v", err, resolved)
	}

	// Remote Delete triggers Revoked status + ErrConnectorUnavailable over RPC.
	if err := lease.Client.Connectors.Delete(saved.ID); err != nil {
		t.Fatalf("remote Delete failed: %v", err)
	}
	bindings, err := lease.Client.Connectors.BindingsForTarget(hub.ConnectorTargetFactory, "factory-1")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || len(bindings) != 1 || bindings[0].Status != hub.ConnectorStatusRevoked {
		t.Fatalf("expected Revoked+ErrConnectorUnavailable over RPC, err=%v bindings=%+v", err, bindings)
	}

	if _, err := lease.Close(ctx); err != nil {
		t.Fatal(err)
	}
	cancel()
	<-done
}
