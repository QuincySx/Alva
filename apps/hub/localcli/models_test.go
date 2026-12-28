package localcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func fakeCodexDiscovery(t *testing.T, script string) ([]string, error) {
	t.Helper()
	dir := t.TempDir()
	cli := filepath.Join(dir, "codex")
	writeExecutable(t, cli, "#!/bin/sh\nset -eu\n[ \"$1\" = app-server ]\n"+script)
	return DiscoverModels(t.Context(), hub.LocalEngine{
		Vendor: "codex", Command: cli, Path: dir, ConfigDirectory: dir,
		Transport: "app-server", CodexSandbox: "readOnly", CodexApprovalPolicy: "onRequest",
	})
}

const codexListHandshake = `
read -r req
case "$req" in *'"method":"initialize"'*) ;; *) exit 1 ;; esac
echo '{"id":1,"result":{"userAgent":"test"}}'
read -r req
case "$req" in *'"method":"initialized"'*) ;; *) exit 1 ;; esac
read -r req
case "$req" in *'"method":"model/list"'*) ;; *) exit 1 ;; esac
`

func TestDiscoverCodexModelsPages(t *testing.T) {
	got, err := fakeCodexDiscovery(t, codexListHandshake+`
echo '{"method":"account/updated","params":{}}'
echo '{"id":2,"result":{"data":[{"id":"preset","model":"model-one"},{"id":"internal","hidden":true}],"nextCursor":"page-2"}}'
read -r req
case "$req" in *'"cursor":"page-2"'*) ;; *) exit 1 ;; esac
echo '{"id":3,"result":{"data":[{"id":"model-one"},{"id":"model-two"}],"nextCursor":null}}'
`)
	if err != nil || !slices.Equal(got, []string{"model-one", "model-two"}) {
		t.Fatalf("got %v, %v", got, err)
	}
}

func TestDiscoverCodexModelsUsesSelectedProfileOnly(t *testing.T) {
	for _, key := range []string{"OPENAI_API_KEY", "CODEX_API_KEY", "CODEX_THREAD_ID", "LC_PRIVATE_TOKEN", "ALVA_UNRELATED"} {
		t.Setenv(key, "fixture")
	}
	t.Setenv("CODEX_HOME", "/unselected/profile")
	t.Setenv("HOME", "/fixture/home")
	t.Setenv("MISE_DATA_DIR", "/fixture/tools")
	t.Setenv("https_proxy", "http://proxy.example.test:8080")
	t.Setenv("SSL_CERT_FILE", "/fixture/ca.crt")
	got, err := fakeCodexDiscovery(t, `
[ "$CODEX_HOME/codex" = "$0" ] && [ "$PATH" = "$CODEX_HOME" ] || exit 1
[ "$HOME" = /fixture/home ] && [ "$MISE_DATA_DIR" = /fixture/tools ] || exit 1
[ "$https_proxy" = http://proxy.example.test:8080 ] && [ "$SSL_CERT_FILE" = /fixture/ca.crt ] || exit 1
[ -z "${OPENAI_API_KEY+x}${CODEX_API_KEY+x}${CODEX_THREAD_ID+x}${LC_PRIVATE_TOKEN+x}${ALVA_UNRELATED+x}" ]
`+codexListHandshake+`echo '{"id":2,"result":{"data":[{"model":"selected"}]}}'`)
	if err != nil || !slices.Equal(got, []string{"selected"}) {
		t.Fatalf("wrong Codex discovery environment: %v, %v", got, err)
	}
}

func TestDiscoverCodexModelsDoesNotFallBackToAmbientProfile(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CODEX_HOME", dir)
	cli := filepath.Join(dir, "codex")
	writeExecutable(t, cli, "#!/bin/sh\n"+codexListHandshake+`echo '{"id":2,"result":{"data":[{"model":"unselected"}]}}'`)
	got, err := DiscoverModels(t.Context(), hub.LocalEngine{
		Vendor: "codex", Command: cli, Path: dir,
		Transport: "app-server", CodexSandbox: "readOnly", CodexApprovalPolicy: "onRequest",
	})
	if err == nil || len(got) != 0 {
		t.Fatalf("expected to reject missing Codex profile, got %v, %v", got, err)
	}
}

func TestDiscoverCodexModelsEmpty(t *testing.T) {
	got, err := fakeCodexDiscovery(t, codexListHandshake+`echo '{"id":2,"result":{"data":[],"nextCursor":null}}'`)
	if err != nil || len(got) != 0 {
		t.Fatalf("expected valid empty model list, got %v, %v", got, err)
	}
}

func TestDiscoverCodexModelsErrors(t *testing.T) {
	for name, script := range map[string]string{
		"initialize": `
read -r req
echo '{"id":1,"error":{"code":-32001,"message":"sensitive details"}}'
echo '{"id":2,"result":{"data":[{"id":"ignore"}]}}'
`,
		"list":           codexListHandshake + `echo '{"id":2,"error":{"code":-32001,"message":"sensitive details"}}'`,
		"invalid result": codexListHandshake + `echo '{"id":2,"result":{"other":"sensitive details"}}'`,
		"repeated cursor": codexListHandshake + `
echo '{"id":2,"result":{"data":[{"id":"partial"}],"nextCursor":"same"}}'
read -r req
echo '{"id":3,"result":{"data":[],"nextCursor":"same"}}'
`,
	} {
		t.Run(name, func(t *testing.T) {
			got, err := fakeCodexDiscovery(t, script)
			if len(got) != 0 || err == nil || strings.Contains(err.Error(), "sensitive details") {
				t.Fatalf("expected safe discovery failure, got %v, %v", got, err)
			}
		})
	}
}

func TestModelDiscoveryParsers(t *testing.T) {
	codexRaw := json.RawMessage(`{"data":[{"id":"gpt-5.4"},{"id":"o3"},{"id":"gpt-5.4"}]}`)
	var page codexModelPage
	if err := json.Unmarshal(codexRaw, &page); err != nil {
		t.Fatal(err)
	}
	if got := page.appendModels(nil); !slices.Equal(got, []string{"gpt-5.4", "o3"}) {
		t.Fatalf("codex model list: %v", got)
	}
	acpRaw := json.RawMessage(`{"configOptions":[{"id":"model","options":[{"value":"default"},{"value":"claude-opus-4-6"},{"value":"claude-sonnet-4-6"}]}]}`)
	if got := parseACPModelOptions(acpRaw); !slices.Equal(got, []string{"claude-opus-4-6", "claude-sonnet-4-6"}) {
		t.Fatalf("parseACPModelOptions: %v", got)
	}
	piTable := "PROVIDER   MODEL            CONTEXT\nopenai     gpt-5.4          400k\nanthropic  claude-sonnet-4  200k\n"
	if got := parsePiModelTable(piTable); !slices.Equal(got, []string{"openai/gpt-5.4", "anthropic/claude-sonnet-4"}) {
		t.Fatalf("parsePiModelTable: %v", got)
	}
	agyText := "Available models:\n  gemini-2.5-pro   Gemini 2.5 Pro\n* gemini-2.5-flash Fast\n"
	if got := parseAgyModelLines(agyText); !slices.Equal(got, []string{"gemini-2.5-pro", "gemini-2.5-flash"}) {
		t.Fatalf("parseAgyModelLines: %v", got)
	}
}

func TestDetectSpecsStreamReportsFastToolsBeforeSlowOnes(t *testing.T) {
	root := t.TempDir()
	home, bin := filepath.Join(root, "home"), filepath.Join(root, "bin")
	if err := os.MkdirAll(home, 0o700); err != nil {
		t.Fatal(err)
	}
	writeExecutable(t, filepath.Join(bin, "codex"), "#!/bin/sh\nsleep 0.4\necho 'codex-cli 0.177.0'\n")
	writeExecutable(t, filepath.Join(bin, "pi"), "#!/bin/sh\necho '1.10.0'\n")

	env := fixedEnvironment(home, bin)
	var mu sync.Mutex
	var order []string
	var missingAt, piAt, codexAt time.Duration
	start := time.Now()
	DetectSpecsStream(t.Context(), env, hub.BuiltinEngineSpecs(), func(c hub.LocalEngineCandidate) {
		mu.Lock()
		defer mu.Unlock()
		order = append(order, c.Vendor)
		switch c.Vendor {
		case "codex-acp":
			missingAt = time.Since(start)
		case "pi":
			piAt = time.Since(start)
		case "codex":
			codexAt = time.Since(start)
		}
	})
	if len(order) != len(hub.BuiltinEngineSpecs()) {
		t.Fatalf("expected all %d tools reported, got %v", len(hub.BuiltinEngineSpecs()), order)
	}
	if missingAt >= codexAt || piAt >= codexAt {
		t.Fatalf("expected missing (%v) and fast pi (%v) before slow codex (%v); order=%v", missingAt, piAt, codexAt, order)
	}
}
