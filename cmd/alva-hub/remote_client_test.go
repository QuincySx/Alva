package main

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRemoteClientModesWithoutLocalDB(t *testing.T) {
	const token = "secret-bearer-token"
	tokenFile := filepath.Join(t.TempDir(), "token")
	if err := os.WriteFile(tokenFile, []byte(token+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	var gotPaths []string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer "+token {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		gotPaths = append(gotPaths, r.Method+" "+r.URL.RequestURI())
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/v1/sessions") && !strings.Contains(r.URL.Path, "/history"):
			_ = json.NewEncoder(w).Encode(map[string]any{"sessions": []map[string]string{{"id": "hub-1", "title": "Remote Task"}}})
		case r.Method == http.MethodGet && r.URL.Path == "/v1/sessions/hub-1/history":
			// Match apps/hub/server/events.go: top-level JSON array []hub.HistoryEntry.
			_ = json.NewEncoder(w).Encode([]map[string]any{{"seq": 2, "role": "user", "text": "hi"}})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions":
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": "hub-new"})
		case r.Method == http.MethodPost && r.URL.Path == "/v1/sessions/hub-new/turns":
			w.WriteHeader(http.StatusAccepted)
			_ = json.NewEncoder(w).Encode(map[string]any{"turn_id": "turn-1", "execution_id": "exec-1", "status": "admitted"})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer srv.Close()

	// Reject non-loopback plain HTTP.
	if _, err := validateServerURL("http://example.com:8080"); err == nil {
		t.Fatal("expected non-loopback http:// rejected")
	}

	// --sessions
	var out, diag bytes.Buffer
	if err := run(t.Context(), []string{"--server", srv.URL, "--token-file", tokenFile, "--sessions"}, io.NopCloser(strings.NewReader("")), &out, &diag); err != nil {
		t.Fatalf("remote --sessions failed: %v", err)
	}
	if !strings.Contains(out.String(), "hub-1\tRemote Task") {
		t.Fatalf("unexpected --sessions output: %q", out.String())
	}

	// --history
	out.Reset()
	if err := run(t.Context(), []string{"--server", srv.URL, "--token-file", tokenFile, "--history", "--session", "hub-1", "--after", "1"}, io.NopCloser(strings.NewReader("")), &out, &diag); err != nil {
		t.Fatalf("remote --history failed: %v", err)
	}
	if !strings.Contains(out.String(), `"seq":2`) {
		t.Fatalf("unexpected --history output: %q", out.String())
	}

	// --prompt (creates session then admits turn)
	out.Reset()
	if err := run(t.Context(), []string{"--server", srv.URL, "--token-file", tokenFile, "--prompt", "hello remote"}, io.NopCloser(strings.NewReader("")), &out, &diag); err != nil {
		t.Fatalf("remote --prompt failed: %v", err)
	}
	if !strings.Contains(out.String(), "session=hub-new") || !strings.Contains(out.String(), "turn=turn-1") {
		t.Fatalf("unexpected --prompt output: %q", out.String())
	}
}

func TestTUIMixedFlagsRejected(t *testing.T) {
	err := run(t.Context(), []string{"--tui", "--prompt", "ignored"}, io.NopCloser(strings.NewReader("")), io.Discard, io.Discard)
	if err == nil || !strings.Contains(err.Error(), "--tui alone") {
		t.Fatalf("expected --tui alone error, got: %v", err)
	}
}

func TestRemoteClientRejectsLocalOnlyFlags(t *testing.T) {
	for _, args := range [][]string{
		{"--server", "http://127.0.0.1:9999", "--sessions", "--data-dir", "/tmp/x"},
		{"--server", "http://127.0.0.1:9999", "--sessions", "--live"},
		{"--server", "http://127.0.0.1:9999", "--sessions", "--repl"},
		{"--server", "http://127.0.0.1:9999", "--sessions", "--after", "1"},
	} {
		err := run(t.Context(), args, io.NopCloser(strings.NewReader("")), io.Discard, io.Discard)
		if err == nil {
			t.Fatalf("expected error for args %v, got nil", args)
		}
	}
}
