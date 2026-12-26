package main

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/smallpen"
)

func TestCLISubcommandsAndMCP(t *testing.T) {
	root := t.TempDir()
	exec := func(args ...string) (int, string, string) {
		var out, errBuf bytes.Buffer
		code := run(context.Background(), args, strings.NewReader(""), &out, &errBuf)
		return code, out.String(), errBuf.String()
	}

	if code, out, errOut := exec("init", "--root", root, "--name", "demo", "--json"); code != 0 || !strings.Contains(out, `"demo.smallpen"`) {
		t.Fatalf("init failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("discover", "--root", root, "--json"); code != 0 || !strings.Contains(out, `"demo.smallpen"`) {
		t.Fatalf("discover failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("inspect", "--root", root, "--pkg", "demo.smallpen", "--json"); code != 0 || !strings.Contains(out, `"Button"`) {
		t.Fatalf("inspect failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("tokens", "--root", root, "--pkg", "demo.smallpen", "--appearance", "dark", "--json"); code != 0 || !strings.Contains(out, `"#111420"`) {
		t.Fatalf("tokens failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("components", "--root", root, "--pkg", "demo.smallpen"); code != 0 || !strings.Contains(out, "Button") {
		t.Fatalf("components failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("pages", "--root", root, "--pkg", "demo.smallpen"); code != 0 || !strings.Contains(out, "01 首页") {
		t.Fatalf("pages failed: code=%d out=%s err=%s", code, out, errOut)
	}
	code, out, errOut := exec("review-add", "--root", root, "--pkg", "demo.smallpen", "--target-kind", "page", "--target", "01 首页", "--body", "对齐标题", "--json")
	if code != 0 {
		t.Fatalf("review-add failed: code=%d err=%s", code, errOut)
	}
	var note smallpen.ReviewNote
	if err := json.Unmarshal([]byte(out), &note); err != nil || note.ID == "" {
		t.Fatalf("invalid review-add json: %s err=%v", out, err)
	}
	if code, out, errOut := exec("review-list", "--root", root, "--pkg", "demo.smallpen"); code != 0 || !strings.Contains(out, note.ID) {
		t.Fatalf("review-list failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("review-resolve", "--root", root, "--pkg", "demo.smallpen", "--id", note.ID); code != 0 || !strings.Contains(out, "resolved=true") {
		t.Fatalf("review-resolve failed: code=%d out=%s err=%s", code, out, errOut)
	}
	if code, out, errOut := exec("digest", "--root", root); code != 0 || len(strings.TrimSpace(out)) != 64 {
		t.Fatalf("digest failed: code=%d out=%q err=%s", code, out, errOut)
	}

	var mcpOut, mcpErr bytes.Buffer
	mcpIn := strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n" + `{"jsonrpc":"2.0","id":2,"method":"ping"}` + "\n")
	if code := run(context.Background(), []string{"mcp", "--root", root}, mcpIn, &mcpOut, &mcpErr); code != 0 || !strings.Contains(mcpOut.String(), `"alva-smallpen"`) {
		t.Fatalf("mcp failed: code=%d out=%s err=%s", code, mcpOut.String(), mcpErr.String())
	}
}
