package hub

import (
	"encoding/hex"
	"strings"
	"testing"
)

func TestConnectionAuthorizationFingerprintDetectsDriftAndIgnoresHeaderValues(t *testing.T) {
	t.Parallel()

	base := ConnectionAuthorizationFingerprint(
		"openai_chat",
		"https://api.example.com/v1/chat/completions",
		1,
		[]string{"X-Tenant", "X-Org"},
	)
	if len(base) != 64 {
		t.Fatalf("fingerprint length = %d, want 64 hex chars", len(base))
	}
	if _, err := hex.DecodeString(base); err != nil {
		t.Fatalf("fingerprint is not valid hex: %v", err)
	}

	// Header order, case, duplicates, and surrounding whitespace canonicalize identically.
	canonical := ConnectionAuthorizationFingerprint(
		" OPENAI_CHAT ",
		"  https://api.example.com/v1/chat/completions  ",
		1,
		[]string{" x-org ", "x-tenant", "X-ORG", ""},
	)
	if canonical != base {
		t.Fatalf("canonical fingerprint mismatch: got %q want %q", canonical, base)
	}

	// Changing protocol, endpoint, credential revision, or header names must change the digest.
	cases := map[string]string{
		"protocol": ConnectionAuthorizationFingerprint("openai_responses", "https://api.example.com/v1/chat/completions", 1, []string{"X-Tenant", "X-Org"}),
		"endpoint": ConnectionAuthorizationFingerprint("openai_chat", "https://evil.example.com/v1/chat/completions", 1, []string{"X-Tenant", "X-Org"}),
		"revision": ConnectionAuthorizationFingerprint("openai_chat", "https://api.example.com/v1/chat/completions", 2, []string{"X-Tenant", "X-Org"}),
		"headers":  ConnectionAuthorizationFingerprint("openai_chat", "https://api.example.com/v1/chat/completions", 1, []string{"X-Tenant", "X-Org", "X-Extra"}),
		"no-hdrs":  ConnectionAuthorizationFingerprint("openai_chat", "https://api.example.com/v1/chat/completions", 1, nil),
	}
	for name, got := range cases {
		if got == base {
			t.Errorf("%s change produced identical authorization fingerprint %q", name, got)
		}
		if strings.Contains(got, "example.com") || strings.Contains(got, "x-tenant") {
			t.Errorf("%s fingerprint leaked raw attributes: %q", name, got)
		}
	}

	// RouteKey intentionally stays stable across an endpoint move on the same
	// saved connection while AuthorizationFingerprint detects the drift.
	conn := ModelConnection{ID: "conn-1", Revision: 1, Protocol: "openai_chat", Endpoint: "https://a.example.com/v1/chat/completions"}
	model := ConnectionModel{ID: "gpt-5"}
	beforeTarget := conn.Target(model)
	beforeProto, beforeEP := conn.ResolveModelEndpoint(model)
	beforeFP := ConnectionAuthorizationFingerprint(beforeProto, beforeEP, conn.Revision, conn.HeaderNames)

	conn.Revision = 2
	conn.Endpoint = "https://b.example.com/v1/chat/completions"
	afterTarget := conn.Target(model)
	afterProto, afterEP := conn.ResolveModelEndpoint(model)
	afterFP := ConnectionAuthorizationFingerprint(afterProto, afterEP, conn.Revision, conn.HeaderNames)

	if RouteKey(beforeTarget) != RouteKey(afterTarget) {
		t.Fatal("RouteKey unexpectedly changed across connection endpoint edit")
	}
	if beforeFP == afterFP {
		t.Fatal("ConnectionAuthorizationFingerprint failed to detect endpoint/revision drift")
	}
}
