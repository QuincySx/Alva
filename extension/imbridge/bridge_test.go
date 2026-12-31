package imbridge

import (
	"errors"
	"testing"
)

func TestRouterDefaultOffAllowlistAndMentionGating(t *testing.T) {
	r := NewRouter()
	if err := r.Bind(ChannelBinding{
		ConnectorID:    "conn-tg-1",
		Platform:       "telegram",
		ChatID:         "grp-100",
		TargetKind:     TargetKindBot,
		TargetID:       "bot-ops",
		Workspace:      "/repo/alva",
		CustomPrompt:   "Only report CI status.",
		OwnerID:        "owner-1",
		AllowedSenders: []string{"user-1"},
		ReplyOnMention: true,
	}); err != nil {
		t.Fatal(err)
	}

	// Default OFF refuses everything.
	if _, ok := r.Admit(InboundMessage{Platform: "telegram", ChatID: "grp-100", SenderID: "user-1", Mentioned: true}); ok {
		t.Fatal("expected disabled router to refuse inbound messages")
	}

	r.SetEnabled(true)
	// Non-mentioned or non-allowlisted sender refused.
	if _, ok := r.Admit(InboundMessage{Platform: "telegram", ChatID: "grp-100", SenderID: "user-1", Mentioned: false}); ok {
		t.Fatal("expected unmentioned message refused")
	}
	if _, ok := r.Admit(InboundMessage{Platform: "telegram", ChatID: "grp-100", SenderID: "stranger", Mentioned: true}); ok {
		t.Fatal("expected unauthorized sender refused")
	}

	// Authorized + mentioned passes with target/connector metadata & defensive clone.
	b, ok := r.Admit(InboundMessage{Platform: "telegram", ChatID: "grp-100", SenderID: "user-1", Mentioned: true, Text: "@alva status"})
	if !ok || b.ConnectorID != "conn-tg-1" || b.TargetKind != TargetKindBot || b.TargetID != "bot-ops" || b.OwnerID != "owner-1" || b.Workspace != "/repo/alva" || b.CustomPrompt != "Only report CI status." {
		t.Fatalf("unexpected admitted binding: ok=%v b=%+v", ok, b)
	}
	// Mutating returned AllowedSenders must not mutate router state.
	b.AllowedSenders[0] = "tampered"
	if _, ok := r.Admit(InboundMessage{Platform: "telegram", ChatID: "grp-100", SenderID: "tampered", Mentioned: true}); ok {
		t.Fatal("mutating returned ChannelBinding corrupted router allowlist")
	}
}

func TestRouterFailClosedEmptyAllowedSendersAndOwnerFallback(t *testing.T) {
	r := NewRouter()
	r.SetEnabled(true)

	// Binding with neither AllowedSenders nor OwnerID must fail closed for BOTH Admit and Route.
	if err := r.Bind(ChannelBinding{
		ConnectorID: "conn-empty",
		Platform:    "feishu",
		ChatID:      "oc_empty",
		TargetKind:  TargetKindFactory,
		TargetID:    "factory-nightly",
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Admit(InboundMessage{Platform: "feishu", ChatID: "oc_empty", SenderID: "ou_anyone", Mentioned: true}); ok {
		t.Fatal("expected Admit to fail closed when AllowedSenders and OwnerID are empty")
	}
	if _, err := r.Route(InboundMessage{Platform: "feishu", ChatID: "oc_empty", SenderID: "ou_anyone", Mentioned: true}); !errors.Is(err, ErrSenderUnauthorized) {
		t.Fatalf("expected Route ErrSenderUnauthorized, got %v", err)
	}

	// Whitespace-only AllowedSenders without OwnerID also fails closed.
	if err := r.Bind(ChannelBinding{
		Platform:       "feishu",
		ChatID:         "oc_blank",
		AllowedSenders: []string{"", "   "},
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Admit(InboundMessage{Platform: "feishu", ChatID: "oc_blank", SenderID: "ou_anyone", Mentioned: true}); ok {
		t.Fatal("expected whitespace-only AllowedSenders to fail closed")
	}

	// Empty AllowedSenders + explicit OwnerID permits ONLY OwnerID.
	if err := r.Bind(ChannelBinding{
		ConnectorID: "conn-owner",
		Platform:    "feishu",
		ChatID:      "oc_owner",
		TargetKind:  TargetKindGroup,
		TargetID:    "grp-1",
		OwnerID:     "ou_owner",
	}); err != nil {
		t.Fatal(err)
	}
	if _, ok := r.Admit(InboundMessage{Platform: "feishu", ChatID: "oc_owner", SenderID: "ou_stranger", Mentioned: true}); ok {
		t.Fatal("expected stranger rejected when only OwnerID is configured")
	}
	if _, err := r.Route(InboundMessage{Platform: "feishu", ChatID: "oc_owner", SenderID: "", Mentioned: true}); !errors.Is(err, ErrSenderUnauthorized) {
		t.Fatalf("expected empty sender rejected, got %v", err)
	}
	b, ok := r.Admit(InboundMessage{Platform: "feishu", ChatID: "oc_owner", SenderID: "ou_owner", Mentioned: true})
	if !ok || b.ConnectorID != "conn-owner" || b.TargetKind != TargetKindGroup || b.TargetID != "grp-1" {
		t.Fatalf("expected owner admitted, ok=%v b=%+v", ok, b)
	}
	if b2, err := r.Route(InboundMessage{Platform: "feishu", ChatID: "oc_owner", SenderID: "ou_owner", Mentioned: true}); err != nil || b2.OwnerID != "ou_owner" {
		t.Fatalf("expected Route to admit owner, err=%v b=%+v", err, b2)
	}

	// ReplaceBindings atomically updates and removes old bindings.
	if err := r.ReplaceBindings([]ChannelBinding{{
		ConnectorID: "conn-new",
		Platform:    "telegram",
		ChatID:      "chat-2",
		TargetKind:  TargetKindWorkspace,
		TargetID:    "ws-1",
		OwnerID:     "tg-owner",
	}}); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Route(InboundMessage{Platform: "feishu", ChatID: "oc_owner", SenderID: "ou_owner", Mentioned: true}); !errors.Is(err, ErrChatNotBound) {
		t.Fatalf("expected replaced old binding removed, got %v", err)
	}
	if got := r.Bindings(); len(got) != 1 || got[0].ConnectorID != "conn-new" {
		t.Fatalf("unexpected bindings snapshot: %+v", got)
	}

	// ReplaceBindings fails closed on duplicate (platform, chatId) collisions without mutating existing table.
	if err := r.ReplaceBindings([]ChannelBinding{
		{ConnectorID: "conn-a", Platform: "feishu", ChatID: "oc_dup", OwnerID: "ou_a"},
		{ConnectorID: "conn-b", Platform: "FEISHU", ChatID: "oc_dup", OwnerID: "ou_b"},
	}); err == nil {
		t.Fatal("expected ReplaceBindings to reject duplicate platform:chatId collision")
	}
	if got := r.Bindings(); len(got) != 1 || got[0].ConnectorID != "conn-new" {
		t.Fatalf("failed ReplaceBindings mutated existing bindings: %+v", got)
	}
}
