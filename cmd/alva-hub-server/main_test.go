package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	bootstrap "github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/platform/system/loopback"
)

func TestNewTokenHasNoApplicationSideEffects(t *testing.T) {
	var output, diagnostic bytes.Buffer
	if err := run(context.Background(), []string{"--new-token"}, strings.NewReader(""), &output, &diagnostic); err != nil {
		t.Fatal(err)
	}
	token := strings.TrimSpace(output.String())
	decoded, err := base64.RawURLEncoding.DecodeString(token)
	if err != nil || len(decoded) != 32 || diagnostic.Len() != 0 {
		t.Fatal("invalid random token output")
	}
	if err = run(context.Background(), []string{"--new-token", "--demo"}, strings.NewReader(""), io.Discard, io.Discard); err == nil {
		t.Fatal("mixed token/server options")
	}
}

func TestBadInputDoesNotCreateStores(t *testing.T) {
	token, err := loopback.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	for _, test := range []struct {
		args   []string
		secret string
	}{
		{nil, `{}`},
		{[]string{"--secrets-stdin", "--claude-config-dir", t.TempDir()}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--codex-config-dir", t.TempDir()}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--codex-transport", "exec"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--external-host-approved", "--codex-command", "not-started", "--codex-transport", "exec", "--codex-sandbox", "read-only"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--external-host-approved", "--codex-command", "not-started", "--codex-approval-policy", "unknown"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--default-engine", "unknown"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin"}, `{"token":"weak"}`},
		{[]string{"--secrets-stdin", "--listen", "0.0.0.0:0"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--listen", "localhost:0"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin"}, `{"token":"` + token + `","unexpected":true}`},
		{[]string{"--secrets-stdin"}, `{"token":"` + token + `","api_key":"DO-NOT-ECHO"}`},
		{[]string{"--secrets-stdin"}, `{"token":"` + token + `","token":"` + token + `"}`},
		{[]string{"--secrets-stdin"}, `{"Token":"` + token + `"}`},
		{[]string{"--secrets-stdin"}, `{"token":"` + token + `","api_key":null}`},
		{[]string{"--secrets-stdin", "--image-capable"}, `{"token":"` + token + `"}`},
		{[]string{"--secrets-stdin", "--pi-config-dir", t.TempDir()}, `{}`},
		{[]string{"--secrets-stdin", "--pi-transport", "rpc"}, `{}`},
		{[]string{"--secrets-stdin", "--pi-command", "not-started", "--pi-transport", "unknown"}, `{}`},
	} {
		dir := filepath.Join(t.TempDir(), "not-created")
		args := append([]string{"--data-dir", dir}, test.args...)
		var output, diagnostic bytes.Buffer
		err = run(context.Background(), args, strings.NewReader(test.secret), &output, &diagnostic)
		if err == nil {
			t.Fatal("invalid input accepted")
		}
		if strings.Contains(err.Error(), token) || strings.Contains(err.Error(), "DO-NOT-ECHO") || strings.Contains(output.String(), token) || strings.Contains(diagnostic.String(), token) {
			t.Fatal("secrets leaked")
		}
		if _, statErr := os.Stat(dir); !os.IsNotExist(statErr) {
			t.Fatal("bad input created application storage", statErr)
		}
	}
}

type startupWriter struct {
	mu    sync.Mutex
	data  bytes.Buffer
	ready chan string
}

func (w *startupWriter) Write(p []byte) (int, error) {
	w.mu.Lock()
	defer w.mu.Unlock()
	n, err := w.data.Write(p)
	select {
	case w.ready <- string(p):
	default:
	}
	return n, err
}
func (w *startupWriter) String() string { w.mu.Lock(); defer w.mu.Unlock(); return w.data.String() }

func TestRealServerStopsAndReleasesApplicationLocks(t *testing.T) {
	token, err := loopback.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	secrets, _ := json.Marshal(map[string]string{"token": token})
	dir := filepath.Join(t.TempDir(), "product")
	piConfig, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	claudeConfig, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	codexConfig, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	output := &startupWriter{ready: make(chan string, 1)}
	done := make(chan error, 1)
	go func() {
		done <- run(ctx, []string{"--data-dir", dir, "--secrets-stdin",
			"--pi-command", "not-started", "--pi-config-dir", piConfig,
			"--claude-command", "not-started", "--claude-config-dir", claudeConfig,
			"--codex-command", "not-started", "--codex-config-dir", codexConfig, "--codex-transport", "app-server",
			"--codex-sandbox", "read-only", "--codex-approval-policy", "untrusted",
			"--external-host-approved", "--default-engine", "codex", "--turn-changes"}, bytes.NewReader(secrets), output, io.Discard)
	}()
	var line string
	select {
	case line = <-output.ready:
	case err = <-done:
		t.Fatalf("early exit: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("server did not become ready")
	}
	fields := strings.Fields(line)
	if len(fields) < 4 || fields[0] != "ALVA" || fields[1] != "Hub" {
		t.Fatal("invalid startup report")
	}
	url := fields[3]
	request, err := http.NewRequest(http.MethodGet, url+"/v1/health", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	client := &http.Client{Timeout: time.Second}
	response, err := client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.Copy(io.Discard, response.Body)
	response.Body.Close()
	if response.StatusCode != 200 {
		t.Fatal("server not authenticated/ready")
	}
	request, err = http.NewRequest(http.MethodGet, url+"/v1/targets", nil)
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var targets []hub.Target
	err = json.NewDecoder(response.Body).Decode(&targets)
	response.Body.Close()
	if err != nil || response.StatusCode != 200 {
		t.Fatal("configured targets unavailable", err)
	}
	for engineID, directory := range map[string]string{"pi": piConfig, "claude": claudeConfig, "codex": codexConfig} {
		digest := sha256.Sum256([]byte(directory))
		want := "explicit CLI configuration sha256:" + hex.EncodeToString(digest[:])
		found := false
		for _, target := range targets {
			found = found || target.EngineID == engineID && target.AccountSource == want
		}
		if !found {
			t.Fatal("configured target lost its CLI account source", engineID)
		}
	}
	if info, err := os.Stat(filepath.Join(dir, "turn-changes", "snapshots")); err != nil || !info.IsDir() {
		t.Fatal("--turn-changes did not initialize snapshot storage", err)
	}
	request, err = http.NewRequest(http.MethodPost, url+"/v1/sessions", strings.NewReader(`{"title":"default route"}`))
	if err != nil {
		t.Fatal(err)
	}
	request.Header.Set("Authorization", "Bearer "+token)
	request.Header.Set("Content-Type", "application/json")
	response, err = client.Do(request)
	if err != nil {
		t.Fatal(err)
	}
	var created hub.Session
	err = json.NewDecoder(response.Body).Decode(&created)
	response.Body.Close()
	if err != nil || response.StatusCode != http.StatusCreated {
		t.Fatal("create session using default engine", response.StatusCode, err)
	}
	cancel()
	select {
	case err = <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("server failed owned shutdown")
	}
	if strings.Contains(output.String(), token) {
		t.Fatal("startup printed token")
	}
	a, err := bootstrap.Open(context.Background(), bootstrap.Config{OpenStores: bootstrap.LocalStores, OpenMemory: bootstrap.LocalMemory, OpenBindings: bootstrap.LocalBindings, DataDirectory: dir, Demo: true})
	if err != nil {
		t.Fatal("locks not released", err)
	}
	closeCtx, closeCancel := context.WithTimeout(context.Background(), time.Second)
	defer closeCancel()
	detail, err := a.Store.Detail(closeCtx, created.ID)
	if err != nil || len(detail.Branches) != 1 || detail.Branches[0].Target.EngineID != "codex" {
		t.Fatal("new session did not use --default-engine", detail.Branches, err)
	}
	if err = a.Close(closeCtx); err != nil {
		t.Fatal(err)
	}
}

func TestHelpExitsBeforeStartup(t *testing.T) {
	var usage bytes.Buffer
	if err := run(t.Context(), []string{"--help"}, nil, io.Discard, &usage); err != nil || usage.Len() == 0 {
		t.Fatalf("help returned err=%v, usage bytes=%d", err, usage.Len())
	}
	text := usage.String()
	if !strings.Contains(text, "without --workspace-host") || !strings.Contains(text, "disables saved local engines") {
		t.Fatalf("misleading --demo help text: %s", text)
	}
}

func TestWorkspaceHostModePolicy(t *testing.T) {
	token, err := loopback.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	secrets, _ := json.Marshal(map[string]string{"token": token})
	for _, tc := range []struct {
		name     string
		args     []string
		wantDemo string
	}{
		{name: "connections-only", args: []string{"--workspace-host"}, wantDemo: "demo=false"},
		{name: "demo", args: []string{"--workspace-host", "--demo"}, wantDemo: "demo=true"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			output := &startupWriter{ready: make(chan string, 1)}
			done := make(chan error, 1)
			args := append([]string{"--data-dir", filepath.Join(t.TempDir(), "data"), "--secrets-stdin"}, tc.args...)
			go func() {
				done <- run(ctx, args, bytes.NewReader(secrets), output, io.Discard)
			}()
			select {
			case line := <-output.ready:
				if !strings.Contains(line, tc.wantDemo) {
					t.Fatalf("startup line %q missing %q", line, tc.wantDemo)
				}
			case err := <-done:
				t.Fatalf("early exit: %v", err)
			case <-time.After(5 * time.Second):
				t.Fatal("server did not become ready")
			}
			cancel()
			select {
			case err := <-done:
				if err != nil {
					t.Fatal(err)
				}
			case <-time.After(5 * time.Second):
				t.Fatal("server did not shut down")
			}
		})
	}
}

func TestServerBackgroundStartFailureDoesNotAnnounceReadiness(t *testing.T) {
	token, err := loopback.NewToken()
	if err != nil {
		t.Fatal(err)
	}
	secrets, _ := json.Marshal(map[string]string{"token": token})
	output := &startupWriter{ready: make(chan string, 1)}
	var closed bool
	openWithFailingModule := func(ctx context.Context, cfg bootstrap.Config) (*bootstrap.Application, error) {
		cfg.Modules = append(cfg.Modules, bootstrap.Module{
			Name: "failing-bg",
			Start: func(context.Context) error {
				return errors.New("background module boom")
			},
			Close: func(context.Context) error {
				closed = true
				return nil
			},
		})
		return bootstrap.Open(ctx, cfg)
	}
	err = runWith(
		t.Context(),
		[]string{"--data-dir", filepath.Join(t.TempDir(), "data"), "--secrets-stdin"},
		bytes.NewReader(secrets),
		output,
		io.Discard,
		openWithFailingModule,
	)
	if err == nil || !strings.Contains(err.Error(), "background module boom") {
		t.Fatalf("expected background startup error, got %v", err)
	}
	if output.String() != "" {
		t.Fatalf("server announced readiness despite failed background start: %q", output.String())
	}
	if !closed {
		t.Fatal("application cleanup did not close modules after failed background start")
	}
}
