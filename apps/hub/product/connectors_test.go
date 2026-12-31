package product

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/extension/imbridge"
)

func TestConnectorServicePersistenceCloneIsolationAndNoPlaintextSecrets(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connectors.json")
	svc, err := NewConnectorService(path)
	if err != nil {
		t.Fatal(err)
	}

	saved, err := svc.Save(hub.IMConnector{
		ID:             "feishu-main",
		Name:           "Feishu Main",
		Platform:       hub.IMPlatformFeishu,
		Enabled:        true,
		AppID:          "cli_abc",
		BotOpenID:      "ou_bot_main",
		BotName:        "Alva",
		WebhookBaseURL: "https://open.feishu.cn",
		SecretRef:      "keychain:feishu-main",
		Secret:         "NEVER-PERSIST-APP-SECRET",
		SigningSecret:  "NEVER-PERSIST-SIGNING-SECRET",
		Bindings: []hub.ConnectorRouteBinding{{
			ID:             "bind-ops",
			ChatID:         "oc_ops_1",
			TargetKind:     hub.ConnectorTargetBot,
			TargetID:       "bot-ops",
			OwnerID:        "ou_owner",
			AllowedSenders: []string{"ou_owner", "ou_dev"},
			ReplyOnMention: true,
		}},
	})
	if err != nil {
		t.Fatalf("Save failed: %v", err)
	}
	if saved.Secret != "" || saved.SigningSecret != "" {
		t.Fatal("Save must strip runtime secrets from returned metadata")
	}

	// Verify raw JSON on disk never contains raw secret strings.
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "NEVER-PERSIST-APP-SECRET") || strings.Contains(string(raw), "NEVER-PERSIST-SIGNING-SECRET") {
		t.Fatalf("raw secrets persisted to connectors.json: %s", string(raw))
	}

	// Verify clone isolation: mutating returned slices must not mutate store state.
	saved.Bindings[0].AllowedSenders[0] = "tampered"
	got, err := svc.Get("feishu-main")
	if err != nil {
		t.Fatal(err)
	}
	if got.Bindings[0].AllowedSenders[0] != "ou_owner" {
		t.Fatalf("clone isolation violated: %+v", got.Bindings[0].AllowedSenders)
	}

	// Reopen from disk and confirm full fidelity.
	reopened, err := NewConnectorService(path)
	if err != nil {
		t.Fatal(err)
	}
	list := reopened.List()
	if len(list) != 1 || list[0].ID != "feishu-main" || list[0].SecretRef != "keychain:feishu-main" || len(list[0].Bindings) != 1 {
		t.Fatalf("unexpected reopened connectors: %+v", list)
	}
}

func TestConnectorServiceRevocationCascadeAndRouterSync(t *testing.T) {
	path := filepath.Join(t.TempDir(), "connectors.json")
	svc, err := NewConnectorService(path)
	if err != nil {
		t.Fatal(err)
	}
	router := imbridge.NewRouter()
	if err := svc.AttachRouter(router); err != nil {
		t.Fatal(err)
	}
	if router.IsEnabled() {
		t.Fatal("router must stay disabled when zero connectors exist")
	}

	// Save two connectors targeting the same factory so we can verify ZERO silent fallback.
	if _, err := svc.Save(hub.IMConnector{
		ID:       "feishu-primary",
		Name:     "Feishu Primary",
		Platform: hub.IMPlatformFeishu,
		Enabled:  true,
		Bindings: []hub.ConnectorRouteBinding{{
			ID:         "b-primary",
			ChatID:     "oc_factory_1",
			TargetKind: hub.ConnectorTargetFactory,
			TargetID:   "factory-alpha",
			OwnerID:    "ou_owner",
		}},
	}); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Save(hub.IMConnector{
		ID:       "tg-backup",
		Name:     "Telegram Backup",
		Platform: hub.IMPlatformTelegram,
		Enabled:  true,
		Bindings: []hub.ConnectorRouteBinding{{
			ID:         "b-backup",
			ChatID:     "-1001",
			TargetKind: hub.ConnectorTargetFactory,
			TargetID:   "factory-alpha",
			OwnerID:    "42",
		}},
	}); err != nil {
		t.Fatal(err)
	}

	if !router.IsEnabled() {
		t.Fatal("router should be enabled when active connector bindings exist")
	}
	if b, err := router.Route(imbridge.InboundMessage{Platform: "feishu", ChatID: "oc_factory_1", SenderID: "ou_owner", Mentioned: true}); err != nil || b.ConnectorID != "feishu-primary" || b.TargetID != "factory-alpha" {
		t.Fatalf("expected active route admission, err=%v b=%+v", err, b)
	}

	// Active ResolveBinding + BindingsForTarget succeed.
	res, err := svc.ResolveBinding("feishu-primary", "oc_factory_1")
	if err != nil || res.Status != hub.ConnectorStatusActive {
		t.Fatalf("expected active resolved binding, err=%v res=%+v", err, res)
	}
	targetBindings, err := svc.BindingsForTarget(hub.ConnectorTargetFactory, "factory-alpha")
	if err != nil || len(targetBindings) != 2 {
		t.Fatalf("expected 2 active target bindings, err=%v bindings=%+v", err, targetBindings)
	}

	// Disable feishu-primary -> ResolveBinding reports Disabled + ErrConnectorUnavailable (NO fallback to tg-backup!),
	// BindingsForTarget reports Disabled + ErrConnectorUnavailable, and router drops feishu binding.
	if _, err := svc.SetEnabled("feishu-primary", false); err != nil {
		t.Fatal(err)
	}
	res, err = svc.ResolveBinding("feishu-primary", "oc_factory_1")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || res.Status != hub.ConnectorStatusDisabled {
		t.Fatalf("expected Disabled + ErrConnectorUnavailable, err=%v res=%+v", err, res)
	}
	targetBindings, err = svc.BindingsForTarget(hub.ConnectorTargetFactory, "factory-alpha")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || len(targetBindings) != 2 {
		t.Fatalf("expected ErrConnectorUnavailable cascade on target bindings, err=%v bindings=%+v", err, targetBindings)
	}
	if _, err := router.Route(imbridge.InboundMessage{Platform: "feishu", ChatID: "oc_factory_1", SenderID: "ou_owner", Mentioned: true}); !errors.Is(err, imbridge.ErrChatNotBound) {
		t.Fatalf("expected disabled connector binding removed from router, got %v", err)
	}

	// Delete feishu-primary -> ResolveBinding reports Revoked + ErrConnectorUnavailable even after reload.
	if err := svc.Delete("feishu-primary"); err != nil {
		t.Fatal(err)
	}
	if _, err := svc.Get("feishu-primary"); !errors.Is(err, hub.ErrNotFound) {
		t.Fatalf("expected deleted connector missing from Get, got %v", err)
	}
	res, err = svc.ResolveBinding("feishu-primary", "oc_factory_1")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || res.Status != hub.ConnectorStatusRevoked {
		t.Fatalf("expected Revoked + ErrConnectorUnavailable, err=%v res=%+v", err, res)
	}

	// Reopen from disk: revocation tombstone survives restart.
	reopened, err := NewConnectorService(path)
	if err != nil {
		t.Fatal(err)
	}
	res, err = reopened.ResolveBinding("feishu-primary", "oc_factory_1")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || res.Status != hub.ConnectorStatusRevoked {
		t.Fatalf("expected persisted Revoked status after reload, err=%v res=%+v", err, res)
	}
	// Never-existed connector reports Missing + ErrConnectorUnavailable.
	res, err = reopened.ResolveBinding("does-not-exist", "oc_any")
	if !errors.Is(err, hub.ErrConnectorUnavailable) || res.Status != hub.ConnectorStatusMissing {
		t.Fatalf("expected Missing + ErrConnectorUnavailable, err=%v res=%+v", err, res)
	}

	// Disabling the last active connector switches router OFF cleanly.
	if _, err := svc.SetEnabled("tg-backup", false); err != nil {
		t.Fatal(err)
	}
	if router.IsEnabled() {
		t.Fatal("expected router disabled once all connectors are disabled")
	}
}

func TestConnectorServiceSetEnabledEnforcesFailClosed(t *testing.T) {
	svc, err := NewConnectorService("")
	if err != nil {
		t.Fatal(err)
	}
	// Disabled draft connector with empty OwnerID & AllowedSenders may be saved,
	// but enabling it MUST fail closed.
	saved, err := svc.Save(hub.IMConnector{
		ID:       "tg-draft",
		Name:     "Draft TG",
		Platform: hub.IMPlatformTelegram,
		Enabled:  false,
		Bindings: []hub.ConnectorRouteBinding{{
			ChatID:     "-555",
			TargetKind: hub.ConnectorTargetBot,
			TargetID:   "bot-1",
		}},
	})
	if err != nil {
		t.Fatalf("expected disabled draft save to succeed, got %v", err)
	}
	if _, err := svc.SetEnabled(saved.ID, true); err == nil {
		t.Fatal("expected SetEnabled(true) to reject binding with empty AllowedSenders and OwnerID")
	}
}

func TestConnectorServiceLoadFromDiskRejectsDuplicateIDsAndChatCollisions(t *testing.T) {
	cases := []struct {
		name string
		raw  string
	}{
		{
			name: "duplicate connector ID",
			raw: `{"version":1,"connectors":[
				{"id":"dup-1","name":"A","platform":"feishu","enabled":false},
				{"id":"dup-1","name":"B","platform":"feishu","enabled":false}
			]}`,
		},
		{
			name: "active and revoked ID overlap",
			raw: `{"version":1,"connectors":[
				{"id":"overlap-1","name":"A","platform":"feishu","enabled":false}
			],"revoked":[
				{"id":"overlap-1","name":"A","platform":"feishu","enabled":false,"revoked":true}
			]}`,
		},
		{
			name: "enabled chat collision across connectors",
			raw: `{"version":1,"connectors":[
				{"id":"c1","name":"A","platform":"feishu","enabled":true,"bindings":[{"id":"b1","chatId":"oc_shared","targetKind":"bot","targetId":"bot-1","ownerId":"ou_1"}]},
				{"id":"c2","name":"B","platform":"feishu","enabled":true,"bindings":[{"id":"b2","chatId":"oc_shared","targetKind":"bot","targetId":"bot-2","ownerId":"ou_2"}]}
			]}`,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			path := filepath.Join(t.TempDir(), "connectors.json")
			if err := os.WriteFile(path, []byte(tc.raw), 0o600); err != nil {
				t.Fatal(err)
			}
			if _, err := NewConnectorService(path); err == nil {
				t.Fatalf("expected NewConnectorService to reject %s", tc.name)
			}
		})
	}
}
