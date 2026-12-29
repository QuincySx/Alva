package imbridge

import "testing"

func TestRouterDefaultOffAllowlistAndMentionGating(t *testing.T) {
	r := NewRouter()
	if err := r.Bind(ChannelBinding{
		Platform:       "telegram",
		ChatID:         "grp-100",
		Workspace:      "/repo/alva",
		CustomPrompt:   "Only report CI status.",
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

	// Authorized + mentioned passes with workspace & custom prompt binding.
	b, ok := r.Admit(InboundMessage{Platform: "telegram", ChatID: "grp-100", SenderID: "user-1", Mentioned: true, Text: "@alva status"})
	if !ok || b.Workspace != "/repo/alva" || b.CustomPrompt != "Only report CI status." {
		t.Fatalf("unexpected admitted binding: ok=%v b=%+v", ok, b)
	}
}
