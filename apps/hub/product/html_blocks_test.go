// INPUT: ParseHTMLBlock, HTMLPreviewDocument, HTMLPreviewCSP/Sandbox/ContentRules, HTMLInstructions and DataBlockInstructions
// OUTPUT: HTML block contract checks: size/UTF-8/NUL limits, plain safe titles, the policy first in the document, content rules as valid JSON, and a combined prompt that still fits the external-engine channel
// POS: [L7 Hub product tests] Pure, headless tests of the one HTML block contract
package product

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestParseHTMLBlockLimitsAndTitle(t *testing.T) {
	page := "<!doctype html><html><head><title>  销售 &amp; 预测\n 演示 </title></head><body><p>hi</p></body></html>"
	block, err := ParseHTMLBlock(page)
	if err != nil || block.Title != "销售 & 预测 演示" || block.Source != page || block.Bytes != len(page) {
		t.Fatalf("parse = %+v, %v", block, err)
	}
	if b, err := ParseHTMLBlock("<p>no title</p>"); err != nil || b.Title != "" {
		t.Fatalf("untitled page = %+v, %v", b, err)
	}
	for name, source := range map[string]string{
		"empty":    " \n\t",
		"too big":  "<p>" + strings.Repeat("x", HTMLMaxBytes) + "</p>",
		"bad utf8": "<p>\xff</p>",
		"nul":      "<p>a\x00b</p>",
	} {
		if _, err := ParseHTMLBlock(source); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	// Exactly the limit is accepted.
	if _, err := ParseHTMLBlock(strings.Repeat("x", HTMLMaxBytes)); err != nil {
		t.Fatal("a page of exactly HTMLMaxBytes was refused:", err)
	}
	// Titles drop controls and bidirectional overrides and stop at the limit
	// on a character boundary.
	b, _ := ParseHTMLBlock("<title>a‮bc\u0007d</title>")
	if b.Title != "abcd" {
		t.Fatalf("title with controls = %q", b.Title)
	}
	b, _ = ParseHTMLBlock("<title>" + strings.Repeat("页", 60) + "</title>")
	if len(b.Title) > HTMLMaxTitleBytes || !strings.HasPrefix(b.Title, "页") || len(b.Title)%3 != 0 {
		t.Fatalf("long title = %d bytes", len(b.Title))
	}
	if b, _ := ParseHTMLBlock("<title>unterminated"); b.Title != "" {
		t.Fatalf("unterminated title = %q", b.Title)
	}
}

func TestHTMLPreviewDocumentPutsThePolicyFirst(t *testing.T) {
	source := `<!doctype html><html><head><meta http-equiv="Content-Security-Policy" content="default-src *"><base href="https://example.com/"></head><body><script>fetch("https://example.com")</script></body></html>`
	doc := HTMLPreviewDocument(source)
	policy := strings.Index(doc, `http-equiv="Content-Security-Policy" content="`+HTMLPreviewCSP+`"`)
	model := strings.Index(doc, source)
	if policy < 0 || model < 0 || policy > model || !strings.HasPrefix(doc, "<!DOCTYPE html><html><head><meta charset=\"utf-8\">") {
		t.Fatalf("the policy must precede the model's text:\n%s", doc)
	}
	// The model's own document sits inside <body>, where its <meta> and
	// <base> cannot loosen anything.
	if !strings.Contains(doc[:model], "<body>") || strings.Count(doc[:model], "<meta") != 3 {
		t.Fatalf("unexpected prefix: %s", doc[:model])
	}
	for _, directive := range []string{"default-src 'none'", "connect-src 'none'", "frame-src 'none'", "worker-src 'none'", "form-action 'none'", "base-uri 'none'", "img-src data: blob:"} {
		if !strings.Contains(HTMLPreviewCSP, directive) {
			t.Errorf("CSP lacks %q", directive)
		}
	}
	if strings.Contains(HTMLPreviewCSP, "http") || strings.Contains(HTMLPreviewCSP, "*") || strings.Contains(HTMLPreviewCSP, "unsafe-eval") {
		t.Errorf("CSP allows a network source or eval: %s", HTMLPreviewCSP)
	}
	if HTMLPreviewSandbox != "sandbox allow-scripts allow-same-origin" {
		t.Errorf("sandbox grants more than scripts and its own storage: %s", HTMLPreviewSandbox)
	}
}

func TestHTMLPreviewContentRulesBlockEverythingButLocalURLs(t *testing.T) {
	var rules []struct {
		Trigger struct {
			URLFilter    string   `json:"url-filter"`
			ResourceType []string `json:"resource-type"`
		} `json:"trigger"`
		Action struct {
			Type string `json:"type"`
		} `json:"action"`
	}
	if err := json.Unmarshal([]byte(HTMLPreviewContentRules), &rules); err != nil {
		t.Fatal(err)
	}
	if len(rules) < 2 || rules[0].Trigger.URLFilter != ".*" || rules[0].Action.Type != "block" {
		t.Fatalf("first rule must block every load: %+v", rules)
	}
	for _, rule := range rules[1:] {
		filter := rule.Trigger.URLFilter
		if rule.Action.Type != "ignore-previous-rules" || !(filter == "^data:" || filter == "^blob:" || filter == "^about:" || filter == "^alva-html://preview/") {
			t.Fatalf("an exception reaches beyond local URLs: %+v", rule)
		}
		if filter == "^alva-html://preview/" && (len(rule.Trigger.ResourceType) != 1 || rule.Trigger.ResourceType[0] != "document") {
			t.Fatalf("the preview scheme is exempt for more than its document: %+v", rule)
		}
	}
}

func TestHTMLInstructionsFitBesideTheDataBlocks(t *testing.T) {
	if n := len(HTMLInstructions); n < 300 || n > 900 {
		t.Fatalf("HTML instructions are %d bytes", n)
	}
	for _, word := range []string{"alva-visual", "project-relative", "fenced code block tagged html", "offline", "no network", "<title>", "40 KiB"} {
		if !strings.Contains(HTMLInstructions, word) {
			t.Errorf("instructions do not mention %q", word)
		}
	}
	// External engines take the combined text through a 4 KiB channel
	// (integration/engine/process Config.ProductInstructions).
	if n := len(DataBlockInstructions); n > 4<<10 {
		t.Fatalf("combined content-block instructions are %d bytes, over the 4 KiB external channel", n)
	}
}

func TestWorkspaceHTMLVisualFileScopeAndLimit(t *testing.T) {
	s, session := resourceService(t)
	name := "对照.html"
	page := "<html><title>对照</title>" + strings.Repeat("界", 18000) + "</html>"
	if err := os.WriteFile(filepath.Join(session.Workspace, name), []byte(page), 0600); err != nil {
		t.Fatal(err)
	}
	got, err := s.ReadWorkspaceHTML(t.Context(), session.ID, session.ActiveBranchID, "./"+name)
	if err != nil || got.Source != page || got.Title != "对照" {
		t.Fatalf("file preview bytes=%d err=%v", got.Bytes, err)
	}
	if err := os.WriteFile(filepath.Join(session.Workspace, "large.html"), make([]byte, HTMLMaxBytes+1), 0600); err != nil {
		t.Fatal(err)
	}
	for _, loc := range []string{"../" + name, filepath.Join(session.Workspace, name), "large.html", "main.go", "https://example.org/page.html"} {
		if _, err := s.ReadWorkspaceHTML(t.Context(), session.ID, session.ActiveBranchID, loc); err == nil {
			t.Fatalf("accepted %q", loc)
		}
	}
	if _, err := s.ReadWorkspaceHTML(t.Context(), session.ID, "other-branch", name); err == nil {
		t.Fatal("foreign branch accepted")
	}
}
