//go:build desktop

package hubdesktop

import (
	"encoding/base64"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestFindCodeMatchesCaseSensitivityAndLineNumbers(t *testing.T) {
	text := "Alpha beta\nALPHA gamma\nalpha ALPHA\n"
	total, matches := findCodeMatches(text, "alpha", false, 128)
	if total != 4 || len(matches) != 4 {
		t.Fatalf("expected 4 case-insensitive matches, got total=%d len=%d", total, len(matches))
	}
	wantLines := []int{1, 2, 3, 3}
	for i, w := range wantLines {
		if matches[i].Line != w {
			t.Fatalf("match[%d].Line = %d, want %d", i, matches[i].Line, w)
		}
	}

	totalCS, matchesCS := findCodeMatches(text, "ALPHA", true, 128)
	if totalCS != 2 || len(matchesCS) != 2 || matchesCS[0].Line != 2 || matchesCS[1].Line != 3 {
		t.Fatalf("expected 2 case-sensitive matches on lines 2,3; got total=%d matches=%+v", totalCS, matchesCS)
	}
}

func TestFormatCodeTextSupportsJSONJSONLXMLSQLCSSGo(t *testing.T) {
	// Minified JSON
	if out, lang, changed := formatCodeText("a.json", `{"b":2,"a":[1,2]}`); !changed || lang != "json" || !strings.Contains(out, "\n  \"b\": 2") {
		t.Fatalf("JSON format failed: lang=%q changed=%v out=%q", lang, changed, out)
	}
	// JSONL
	if out, lang, changed := formatCodeText("events.jsonl", "{\"a\":1}\n{\"b\":2}"); !changed || lang != "json" || !strings.Contains(out, "\n  \"b\": 2") {
		t.Fatalf("JSONL format failed: lang=%q changed=%v out=%q", lang, changed, out)
	}
	// XML
	if out, lang, changed := formatCodeText("cfg.xml", `<root><item id="1"><name>Alva</name></item></root>`); !changed || lang != "xml" || !strings.Contains(out, "  <item id=\"1\">\n    <name>Alva</name>\n  </item>") {
		t.Fatalf("XML format failed: lang=%q changed=%v out=%q", lang, changed, out)
	}
	// SQL
	if out, lang, changed := formatCodeText("", `select id,name from users where active=1 and role='admin' order by id desc`); !changed || lang != "sql" || !strings.Contains(out, "\nFROM users\nWHERE") {
		t.Fatalf("SQL format failed: lang=%q changed=%v out=%q", lang, changed, out)
	}
	// CSS
	if out, lang, changed := formatCodeText("app.css", `.btn{color:#fff;padding:4px 8px;}`); !changed || lang != "css" || !strings.Contains(out, "  color:#fff;\n") {
		t.Fatalf("CSS format failed: lang=%q changed=%v out=%q", lang, changed, out)
	}
	// Go
	if out, lang, changed := formatCodeText("main.go", "package main\nfunc main(){println(1)}\n"); !changed || lang != "go" || !strings.Contains(out, "func main() {") {
		t.Fatalf("Go format failed: lang=%q changed=%v out=%q", lang, changed, out)
	}
}

func TestDecodeTextPayloadJWTBase64URLUnicodeEscapedJSON(t *testing.T) {
	// JWT
	hdr := base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`))
	pay := base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"user-1","exp":2000000000}`))
	jwt := hdr + "." + pay + ".signature"
	got := decodeTextPayload(jwt)
	if len(got) == 0 || got[0].Kind != "JWT" || !strings.Contains(got[0].Content, `"sub": "user-1"`) {
		t.Fatalf("JWT decode failed: %+v", got)
	}

	// Double-encoded JSON string
	escaped := `"{\"hello\":\"\u4f60\u597d\",\"n\":42}"`
	got = decodeTextPayload(escaped)
	if len(got) == 0 || !strings.Contains(got[0].Content, `"hello": "你好"`) {
		t.Fatalf("escaped JSON decode failed: %+v", got)
	}

	// Base64 containing JSON
	b64 := base64.StdEncoding.EncodeToString([]byte(`{"ok":true,"msg":"hi"}`))
	got = decodeTextPayload(b64)
	if len(got) == 0 || got[0].Kind != "Base64 解码" || !strings.Contains(got[0].Content, `"ok": true`) {
		t.Fatalf("Base64 decode failed: %+v", got)
	}

	// URL with query params
	got = decodeTextPayload(`https://example.com/api?q=%E4%BD%A0%E5%A5%BD&page=2`)
	if len(got) == 0 || got[0].Kind != "URL 解析" || !strings.Contains(got[0].Content, `"q": "你好"`) {
		t.Fatalf("URL decode failed: %+v", got)
	}

	// Unicode escapes
	got = decodeTextPayload(`\u4f60\u597d Alva`)
	if len(got) == 0 || got[0].Kind != "Unicode 转义解码" || got[0].Content != "你好 Alva" {
		t.Fatalf("Unicode decode failed: %+v", got)
	}
}

func TestWorkspaceFilePreviewCtrlFGoToLineFormatAndDecode(t *testing.T) {
	p, session := resourcePageFixture(t)
	rawJSON := `{"alpha":1,"Alpha":2,"token":"` +
		base64.RawURLEncoding.EncodeToString([]byte(`{"alg":"HS256","typ":"JWT"}`)) + "." +
		base64.RawURLEncoding.EncodeToString([]byte(`{"sub":"alva-user","role":"dev"}`)) + `.sig"}`
	writeResourceFiles(t, session.Workspace, map[string]string{
		"payload.json": rawJSON,
	})
	tester := resourceTester(p, 760, 720)
	settleResource(t, p, tester, func() bool { return p.workspaceResourceSession().loaded })
	openWorkspaceFilesForTest(t, p, tester)
	settleResource(t, p, tester, func() bool { return resourceFilesCount(p) == 1 })
	connectionClick(t, tester, "Open resource payload.json")
	settleResource(t, p, tester, func() bool { return p.resources.page.Body.Title == "payload.json" })

	// Code folding is enabled by default for project file views.
	if p.resources.code == nil || p.resources.code.NoFolding {
		t.Fatal("expected code folding enabled in project file viewer")
	}

	// Format minified JSON via menu without touching disk file.
	connectionClick(t, tester, "文件操作")
	if err := tester.ChooseMenuItem("格式化代码"); err != nil {
		t.Fatalf("choose format menu: %v", err)
	}
	tester.Frame()
	if !p.resources.codeFormatted || p.resources.code == nil || !strings.Contains(p.resources.code.Buffer.String(), "\n  \"alpha\": 1") {
		t.Fatalf("expected formatted JSON in code editor, got %q", p.resources.code.Buffer.String())
	}

	// Focus preview body (past line-number gutter) and press Cmd+F / Ctrl+F.
	preview, ok := tester.Find("Project file preview")
	if !ok {
		t.Fatal("missing Project file preview")
	}
	tester.ClickAt(preview.X+120, preview.Y+40)
	tester.Key(ui.Cmd, ui.KeyF)
	tester.Frame()
	if !p.resources.find || !tester.Focused("Find in currently loaded content") {
		t.Fatal("Cmd+F did not open and focus file find bar")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	// Click at a fresh spot so we don't double-click-select a word, then press Ctrl+F.
	tester.ClickAt(preview.X+180, preview.Y+40)
	tester.Key(ui.Ctrl, ui.KeyF)
	tester.Frame()
	if !p.resources.find || !tester.Focused("Find in currently loaded content") {
		t.Fatal("Ctrl+F did not open and focus file find bar")
	}
	tester.Type("alpha")
	tester.Frame()
	// Default case-insensitive matches both "alpha" and "Alpha".
	if p.resources.findTotal != 2 {
		t.Fatalf("expected 2 case-insensitive matches, got %d (query=%q find=%v codeText=%q)", p.resources.findTotal, p.resources.findQuery, p.resources.find, p.resources.codeText)
	}
	// Press Enter to step to match #2 (index 1).
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if p.resources.findIndex != 1 {
		t.Fatalf("expected Enter to advance findIndex to 1, got %d", p.resources.findIndex)
	}
	// Toggle case-sensitive (Aa): only lowercase "alpha" matches (1 match).
	connectionClick(t, tester, "区分大小写")
	tester.Frame()
	if !p.resources.findCaseSensitive || p.resources.findTotal != 1 {
		t.Fatalf("expected case-sensitive toggle to narrow to 1 match, cs=%v total=%d", p.resources.findCaseSensitive, p.resources.findTotal)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.resources.find {
		t.Fatal("Escape did not close find bar")
	}

	// Ctrl+G opens Go-to-Line bar and jumps to line 3.
	tester.ClickAt(preview.X+20, preview.Y+40)
	tester.Key(ui.Ctrl, ui.KeyG)
	tester.Frame()
	if !p.resources.gotoOpen {
		t.Fatal("Ctrl+G did not open go-to-line bar")
	}
	tester.Type("3")
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if p.resources.gotoOpen {
		t.Fatal("Enter in go-to-line bar should jump and close")
	}

	// Decode selected JWT token in code editor.
	buf := p.resources.code.Buffer.String()
	jwtStart := strings.Index(buf, "eyJ")
	jwtEnd := strings.Index(buf[jwtStart:], `"`) + jwtStart
	p.resources.code.Select(jwtStart, jwtEnd)
	p.triggerWorkspaceFileDecode()
	tester.Frame()
	if !p.resources.decodeOpen || len(p.resources.decodeResults) == 0 || p.resources.decodeResults[0].Kind != "JWT" {
		t.Fatalf("expected JWT decode result in drawer, got open=%v results=%+v", p.resources.decodeOpen, p.resources.decodeResults)
	}
	if !strings.Contains(p.resources.decodeResults[0].Content, `"sub": "alva-user"`) {
		t.Fatalf("decoded JWT missing expected claim: %s", p.resources.decodeResults[0].Content)
	}
}

func TestWorkspaceTraceDetailCtrlFFormatAndDecode(t *testing.T) {
	seed := newTraceSeed(t)
	seed.turn(t, 1, "check payload", false)
	p, tester := seed.page(t)
	openTraceView(t, tester, p)

	var toolStep string
	for _, st := range p.trace.steps {
		if st.Kind == "tool" {
			toolStep = st.ID
			break
		}
	}
	if toolStep == "" {
		t.Fatal("expected a tool step in trace seed")
	}
	connectionClick(t, tester, "Trace step "+toolStep)
	settleTrace(t, tester, p)
	connectionClick(t, tester, "Trace detail 预览")
	tester.Frame()

	// Tool arguments JSON should be rendered in syntax-highlighted foldable editor.
	entry := p.trace.detailEditors[toolStep+"-arguments"]
	if entry == nil || entry.state == nil || entry.state.NoFolding {
		t.Fatalf("expected foldable syntax-highlighted editor for trace arguments, got %+v", entry)
	}
	if !strings.Contains(entry.text, "\n") {
		t.Fatalf("expected trace JSON arguments auto-formatted with newlines, got %q", entry.text)
	}

	// Open Trace detail search via 查找 button (same path as Cmd+F / Ctrl+F).
	connectionClick(t, tester, "查找")
	tester.Frame()
	if !p.trace.detailFindOpen {
		t.Fatal("expected trace detail find bar open")
	}
	p.trace.detailFindQuery = "file"
	tester.Frame()
	if p.trace.detailFindTotal == 0 {
		t.Fatal("expected trace detail find matches for 'file'")
	}

	// Trigger decode on a base64 payload in detailActiveText.
	p.trace.detailActiveText = base64.StdEncoding.EncodeToString([]byte(`{"decoded":true}`))
	p.triggerTraceDecode()
	tester.Frame()
	if !p.trace.detailDecodeOpen || len(p.trace.detailDecodeItems) == 0 || !strings.Contains(p.trace.detailDecodeItems[0].Content, `"decoded": true`) {
		t.Fatalf("expected trace decode drawer with decoded JSON, got open=%v items=%+v", p.trace.detailDecodeOpen, p.trace.detailDecodeItems)
	}
}
