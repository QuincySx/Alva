package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestCLISubcommands(t *testing.T) {
	root := t.TempDir()

	runCmd := func(stdin string, args ...string) string {
		t.Helper()
		var out, errBuf bytes.Buffer
		if err := run(context.Background(), args, strings.NewReader(stdin), &out, &errBuf); err != nil {
			t.Fatalf("run(%v) failed: %v (stderr=%q)", args, err, errBuf.String())
		}
		return out.String()
	}

	// Empty root digest is blank.
	if got := strings.TrimSpace(runCmd("", "digest", "--root", root)); got != "" {
		t.Fatalf("expected empty digest, got %q", got)
	}

	// init --json
	initOut := runCmd("", "init", "--root", root, "--json")
	var initNote struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(initOut), &initNote); err != nil || initNote.Path != ".ailoom/notes/overview.md" {
		t.Fatalf("init output=%q err=%v", initOut, err)
	}

	// write via --content
	writeOut := runCmd("", "write", "--root", root, "--title", "Release", "--content", "Checklist item alpha", ".ailoom/notes/release.md")
	if !strings.Contains(writeOut, ".ailoom/notes/release.md") {
		t.Fatalf("unexpected write output: %q", writeOut)
	}

	// write via stdin
	runCmd("Body from stdin beta\n", "write", "--root", root, "--title", "StdinNote", ".ailoom/notes/stdin.md")

	// read
	readOut := runCmd("", "read", "--root", root, ".ailoom/notes/stdin.md")
	if !strings.Contains(readOut, "# StdinNote") || !strings.Contains(readOut, "beta") {
		t.Fatalf("unexpected read output: %q", readOut)
	}

	// pin and unpin
	pinOut := runCmd("", "pin", "--root", root, ".ailoom/notes/release.md")
	if !strings.Contains(pinOut, "pinned=true") {
		t.Fatalf("unexpected pin output: %q", pinOut)
	}
	listOut := runCmd("", "list", "--root", root)
	firstLine := strings.Split(strings.TrimSpace(listOut), "\n")[0]
	if !strings.HasPrefix(firstLine, "* .ailoom/notes/release.md") {
		t.Fatalf("expected pinned release first, got %q", listOut)
	}
	runCmd("", "pin", "--root", root, "--unpin", ".ailoom/notes/release.md")

	// search --json
	searchOut := runCmd("", "search", "--root", root, "--json", "alpha")
	var hits []struct {
		Path string `json:"path"`
	}
	if err := json.Unmarshal([]byte(searchOut), &hits); err != nil || len(hits) != 1 || hits[0].Path != ".ailoom/notes/release.md" {
		t.Fatalf("search output=%q err=%v", searchOut, err)
	}

	// digest --json
	digestOut := runCmd("", "digest", "--root", root, "--json")
	var dig struct {
		Digest string `json:"digest"`
	}
	if err := json.Unmarshal([]byte(digestOut), &dig); err != nil || dig.Digest == "" {
		t.Fatalf("digest output=%q err=%v", digestOut, err)
	}

	// mcp ping
	mcpOut := runCmd(`{"jsonrpc":"2.0","id":1,"method":"ping"}`+"\n", "mcp", "--root", root)
	if !strings.Contains(mcpOut, `"jsonrpc":"2.0"`) || !strings.Contains(mcpOut, `"id":1`) {
		t.Fatalf("unexpected mcp output: %q", mcpOut)
	}
}
