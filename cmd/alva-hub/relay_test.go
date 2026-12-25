package main

import (
	"bytes"
	"io"
	"strings"
	"testing"
)

func TestRelayRequiresExplicitTargetAndSeparateFlags(t *testing.T) {
	for _, command := range []string{
		"relay", "relay --terminal t1", "relay --backend hc",
		"relay --backend unknown --terminal t1", "relay --backend hc --terminal t1 --ttl 0",
		"relay --backend hc --terminal t1 --ttl 61m", "relay --backend hc --terminal t1 --listen 0.0.0.0:1234",
		"relay --backend hc --terminal t1 --data-dir x", "relay --backend hc --terminal t1 --live",
		"relay --backend hc --terminal t1 extra",
		"relay --backend hc --terminal t1 --server http://relay.example.com",
		"relay --backend hc --terminal t1 --server https://relay.example.com",
		"relay --backend hc --terminal t1 --registration-file relative",
		"relay --backend hc --terminal t1 --ca-file ca.crt",
		"relay --backend hc --terminal t1 --server https://relay.example.com --listen 127.0.0.1:8443",
	} {
		var output, diagnostic bytes.Buffer
		if err := run(t.Context(), strings.Fields(command), io.NopCloser(strings.NewReader("")), &output, &diagnostic); err == nil || output.Len() > 0 {
			t.Errorf("%s: expected rejection before announcing a share", command)
		}
	}
}
