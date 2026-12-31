package bootstrap

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/imbridge"
)

func TestApplicationConnectorsIsolatedPersistenceRevocationAndFailClosedRouting(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")

	app, err := Open(ctx, Config{
		OpenStores:    testStores,
		DataDirectory: dir,
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	if app.Connectors == nil || app.IMRouter == nil {
		t.Fatal("expected Connectors service and IMRouter wired by Open")
	}
	if app.Service == nil || app.Service.Connectors != app.Connectors {
		t.Fatal("expected HubService.Connectors to share the live Application.Connectors instance")
	}
	// Default OFF: zero enabled connectors, router stays disabled, no file created until write.
	if app.IMRouter.IsEnabled() {
		t.Fatal("expected IMRouter disabled by default with zero connectors")
	}
	if _, err := os.Stat(ConnectorsFilePath(dir)); !os.IsNotExist(err) {
		t.Fatalf("expected no connectors.json before explicit save, stat err=%v", err)
	}

	saved, err := app.Connectors.Save(hub.IMConnector{
		ID:        "feishu-ci",
		Name:      "Feishu CI",
		Platform:  hub.IMPlatformFeishu,
		Enabled:   true,
		AppID:     "cli_ci",
		BotName:   "AlvaCI",
		SecretRef: "keychain:feishu-ci",
		Bindings: []hub.ConnectorRouteBinding{{
			ID:             "bind-ci",
			ChatID:         "oc_ci_room",
			TargetKind:     hub.ConnectorTargetFactory,
			TargetID:       "factory-ci",
			OwnerID:        "ou_owner",
			ReplyOnMention: true,
		}},
	})
	if err != nil {
		t.Fatalf("Save connector failed: %v", err)
	}
	if _, err := os.Stat(ConnectorsFilePath(dir)); err != nil {
		t.Fatalf("expected connectors.json persisted in isolated data dir: %v", err)
	}

	// Fail-Closed inbound routing on live IMRouter: unauthorized sender rejected, owner admitted.
	if _, err := app.IMRouter.Route(imbridge.InboundMessage{
		Platform:  "feishu",
		ChatID:    "oc_ci_room",
		SenderID:  "ou_stranger",
		Mentioned: true,
	}); !errors.Is(err, imbridge.ErrSenderUnauthorized) {
		t.Fatalf("expected stranger rejected fail-closed, got %v", err)
	}
	binding, err := app.IMRouter.Route(imbridge.InboundMessage{
		Platform:  "feishu",
		ChatID:    "oc_ci_room",
		SenderID:  "ou_owner",
		Mentioned: true,
	})
	if err != nil || binding.ConnectorID != saved.ID || binding.TargetKind != imbridge.TargetKindFactory || binding.TargetID != "factory-ci" {
		t.Fatalf("expected owner routed to factory-ci, err=%v binding=%+v", err, binding)
	}

	// Close detaches & disables router cleanly.
	closeApp(t, app)
	if app.IMRouter.IsEnabled() {
		t.Fatal("expected IMRouter disabled after Application.Close")
	}

	// Reopen loads persisted connectors from isolated data dir and syncs IMRouter automatically.
	reopened, err := Open(ctx, Config{
		OpenStores:    testStores,
		DataDirectory: dir,
		Demo:          true,
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { closeApp(t, reopened) })

	if !reopened.IMRouter.IsEnabled() {
		t.Fatal("expected reopened IMRouter synced with persisted enabled connector")
	}
	if _, err := reopened.IMRouter.Route(imbridge.InboundMessage{
		Platform:  "feishu",
		ChatID:    "oc_ci_room",
		SenderID:  "ou_owner",
		Mentioned: true,
	}); err != nil {
		t.Fatalf("expected reopened IMRouter to route persisted binding: %v", err)
	}

	// Revocation cascade: deleting global connector immediately revokes downstream bindings and disables IMRouter.
	if err := reopened.Connectors.Delete("feishu-ci"); err != nil {
		t.Fatal(err)
	}
	if reopened.IMRouter.IsEnabled() {
		t.Fatal("expected IMRouter disabled after last connector deleted")
	}
	resolved, err := reopened.Connectors.ResolveBinding("feishu-ci", "oc_ci_room")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || resolved.Status != hub.ConnectorStatusRevoked {
		t.Fatalf("expected Revoked + ErrConnectorUnavailable after delete, err=%v resolved=%+v", err, resolved)
	}
	targetBindings, err := reopened.Connectors.BindingsForTarget(hub.ConnectorTargetFactory, "factory-ci")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || len(targetBindings) != 1 || targetBindings[0].Status != hub.ConnectorStatusRevoked {
		t.Fatalf("expected target revocation cascade, err=%v bindings=%+v", err, targetBindings)
	}
}
