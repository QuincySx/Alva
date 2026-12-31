package hub

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestIMConnectorValidationAndFailClosedRules(t *testing.T) {
	valid := IMConnector{
		ID:             "feishu-ops",
		Name:           "Ops Feishu",
		Platform:       IMPlatformFeishu,
		Enabled:        true,
		AppID:          "cli_12345",
		BotOpenID:      "ou_bot_1",
		BotName:        "AlvaOps",
		WebhookBaseURL: "https://open.feishu.cn",
		SecretRef:      "keychain:feishu/ops",
		Secret:         "raw-secret-must-never-serialize",
		SigningSecret:  "raw-signing-must-never-serialize",
		Bindings: []ConnectorRouteBinding{{
			ID:             "bind-1",
			ChatID:         "oc_group_1",
			TargetKind:     ConnectorTargetFactory,
			TargetID:       "factory-nightly",
			OwnerID:        "ou_owner",
			ReplyOnMention: true,
		}},
	}
	if err := valid.Validate(); err != nil {
		t.Fatalf("expected valid connector, got %v", err)
	}

	// Raw secrets must NEVER serialize to JSON.
	raw, err := json.Marshal(valid)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "raw-secret-must-never-serialize") || strings.Contains(string(raw), "raw-signing-must-never-serialize") {
		t.Fatalf("raw secret leaked into JSON: %s", string(raw))
	}

	// Invalid platform rejected.
	badPlatform := valid.Clone()
	badPlatform.Platform = "discord"
	if err := badPlatform.Validate(); err == nil {
		t.Fatal("expected unsupported platform rejected")
	}

	// Invalid target kind rejected.
	badTarget := valid.Clone()
	badTarget.Bindings[0].TargetKind = "unknown"
	if err := badTarget.Validate(); err == nil {
		t.Fatal("expected unsupported targetKind rejected")
	}

	// Fail-Closed: enabled connector binding with empty AllowedSenders and empty OwnerID rejected.
	failClosed := valid.Clone()
	failClosed.Bindings[0].OwnerID = ""
	failClosed.Bindings[0].AllowedSenders = nil
	if err := failClosed.Validate(); err == nil {
		t.Fatal("expected enabled connector binding without OwnerID or AllowedSenders rejected")
	}

	// Disabled connector may keep a draft binding until enabled, while still validating target/chat.
	failClosed.Enabled = false
	if err := failClosed.Validate(); err != nil {
		t.Fatalf("expected disabled draft connector allowed, got %v", err)
	}

	// Revoked connector cannot be enabled.
	revokedEnabled := valid.Clone()
	revokedEnabled.Revoked = true
	revokedEnabled.Enabled = true
	if err := revokedEnabled.Validate(); err == nil {
		t.Fatal("expected revoked+enabled connector rejected")
	}

	// Duplicate chatId within one connector rejected.
	dupChat := valid.Clone()
	dupChat.Bindings = append(dupChat.Bindings, ConnectorRouteBinding{
		ID:         "bind-2",
		ChatID:     "oc_group_1",
		TargetKind: ConnectorTargetBot,
		TargetID:   "bot-1",
		OwnerID:    "ou_owner",
	})
	if err := dupChat.Validate(); err == nil {
		t.Fatal("expected duplicate chatId rejected")
	}

	// Bounds checks.
	tooLongName := valid.Clone()
	tooLongName.Name = strings.Repeat("a", MaxConnectorNameLen+1)
	if err := tooLongName.Validate(); err == nil {
		t.Fatal("expected overly long connector name rejected")
	}

	// ConnectorUnavailableError unwraps to ErrConnectorUnavailable.
	unavail := &ConnectorUnavailableError{ConnectorID: "feishu-ops", Status: ConnectorStatusRevoked}
	if !errors.Is(unavail, ErrConnectorUnavailable) {
		t.Fatalf("expected ConnectorUnavailableError to match ErrConnectorUnavailable")
	}
}
