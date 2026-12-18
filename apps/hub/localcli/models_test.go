package localcli

import (
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
)

func TestModelDiscoveryParsers(t *testing.T) {
	codexRaw := json.RawMessage(`{"data":[{"id":"gpt-5.4"},{"id":"o3"},{"id":"gpt-5.4"}]}`)
	if got := parseModelIDList(codexRaw); !slices.Equal(got, []string{"gpt-5.4", "o3"}) {
		t.Fatalf("parseModelIDList: %v", got)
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
