package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"strings"
	"testing"
)

func TestRelayTerminalIDsNeedNoServiceSelector(t *testing.T) {
	// The canceled context stops the first list request before an executable
	// is looked up or started. Valid flags should reach that boundary.
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	for _, command := range []string{"relay --terminal t1", "relay --terminal t1,t2 --vt-stream --ttl 1m"} {
		var output, diagnostic bytes.Buffer
		err := run(ctx, strings.Fields(command), io.NopCloser(strings.NewReader("")), &output, &diagnostic)
		if !errors.Is(err, context.Canceled) || output.Len() != 0 {
			t.Errorf("%s: expected cancellation before listing hc terminals, got %v", command, err)
		}
	}
}

func TestRelayRequiresExplicitTargetAndSeparateFlags(t *testing.T) {
	for _, command := range []string{
		"relay", "relay --terminal=", "relay --terminal t1 --ttl 0",
		"relay --terminal t1 --ttl 61m", "relay --terminal t1 --listen 0.0.0.0:1234",
		"relay --terminal t1 --data-dir x", "relay --terminal t1 --live",
		"relay --terminal t1 extra",
		"relay --terminal t1 --server http://relay.example.com",
		"relay --terminal t1 --server https://relay.example.com",
		"relay --terminal t1 --registration-file relative",
		"relay --terminal t1 --ca-file ca.crt",
		"relay --terminal t1 --server https://relay.example.com --listen 127.0.0.1:8443",
	} {
		var output, diagnostic bytes.Buffer
		if err := run(t.Context(), strings.Fields(command), io.NopCloser(strings.NewReader("")), &output, &diagnostic); err == nil || output.Len() > 0 {
			t.Errorf("%s: expected rejection before announcing a share", command)
		}
	}
}

func TestRelayTerminalFlagsRejectRemovedSelector(t *testing.T) {
	for _, selector := range []string{"--backend herdr", "--backend=hc", "-backend unknown"} {
		var output, diagnostic bytes.Buffer
		// An invalid TTL also prevents a live connection if a regression
		// reintroduces the obsolete flag. Rejection must come from parsing.
		args := strings.Fields("relay --terminal t1 " + selector + " --ttl 0")
		err := run(t.Context(), args, io.NopCloser(strings.NewReader("")), &output, &diagnostic)
		if err == nil || !strings.Contains(err.Error(), "flag provided but not defined: -backend") || output.Len() != 0 {
			t.Fatalf("%q should fail before relay startup: %v", selector, err)
		}
	}
	var output, diagnostic bytes.Buffer
	err := run(t.Context(), []string{"relay", "--help"}, io.NopCloser(strings.NewReader("")), &output, &diagnostic)
	if err != nil || strings.Contains(diagnostic.String(), "-backend") || !strings.Contains(diagnostic.String(), "-terminal") || !strings.Contains(diagnostic.String(), "hc") {
		t.Fatalf("unexpected relay help: %v %s", err, diagnostic.String())
	}
}
