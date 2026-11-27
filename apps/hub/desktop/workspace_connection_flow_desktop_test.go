// INPUT: Native settings and connection flows, MyGo headless input and a temporary SQLite Hub store.
// OUTPUT: End-to-end modal source selection, narrow-window form scrolling, draft navigation and persisted creation/editing.
// POS: [L7 Hub UI tests] Drives production controls without an OS window or provider requests.
//go:build desktop

package hubdesktop

import (
	"slices"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const connectionFlowExisting = "Existing API"

func openConnectionFlowManager(t *testing.T, p *NativePage, width, height int) *ui.Tester {
	t.Helper()
	tester := ui.NewTester(workspaceStaticView(p), width, height)
	connectionClick(t, tester, "Open settings")
	connectionClick(t, tester, "Models and connections")
	settleConnections(t, p, tester)
	if _, ok := tester.AccessByRole(ui.RoleButton, "Connection "+connectionFlowExisting); !ok {
		t.Fatal("the settings entry did not reach the populated connection manager")
	}
	return tester
}

func assertConnectionFlowModal(t *testing.T, tester *ui.Tester, label string) ui.Rect {
	t.Helper()
	dialog, ok := tester.AccessByRole(ui.RoleDialog, label)
	if !ok || dialog.Bounds.W <= 0 || dialog.Bounds.H <= 0 {
		t.Fatalf("missing native modal %q: %v", label, tester.Texts())
	}
	background := "Connection " + connectionFlowExisting
	if _, drawn := tester.Find(background); !drawn {
		t.Fatal("opening a connection modal replaced the manager background")
	}
	if _, exposed := tester.AccessByRole(ui.RoleButton, background); exposed {
		t.Fatal("the modal left a background connection accessible")
	}
	if err := tester.Click(background); err == nil {
		t.Fatal("the modal let a click reach a background connection")
	}
	return dialog.Bounds
}

func TestConnectionFlowPresetsEachOpenTheSameNativeModal(t *testing.T) {
	for _, tc := range []struct {
		source, protocol, endpoint, auth string
	}{
		{"OpenAI", "openai_responses", "https://api.openai.com/v1/responses", "api_key"},
		{"Anthropic", "anthropic", "https://api.anthropic.com/v1/messages", "api_key"},
		{"Gemini", "gemini", "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent", "api_key"},
		{"Custom", "openai_responses", "", "api_key"},
		{"Local", "openai_chat", "", "none"},
	} {
		t.Run(tc.source, func(t *testing.T) {
			s := defaultModelFixture(t)
			saveDefaultModelConnection(t, s, connectionFlowExisting, "old-model")
			p := NewNativePage(s)
			tester := openConnectionFlowManager(t, p, 1240, 850)
			connectionClick(t, tester, "添加连接")
			chooser := assertConnectionFlowModal(t, tester, "Connection source dialog")
			connectionClick(t, tester, "Add "+tc.source+" connection")
			form := assertConnectionFlowModal(t, tester, "Connection form dialog")
			if form != chooser {
				t.Fatalf("source-to-form navigation moved the overlay: chooser=%+v form=%+v", chooser, form)
			}
			if _, remains := tester.AccessByRole(ui.RoleDialog, "Connection source dialog"); remains {
				t.Fatal("the source chooser remains open behind the form")
			}
			if d := p.connections.draft; p.connections.source != tc.source || d.Protocol != tc.protocol || d.Endpoint != tc.endpoint || d.Auth != tc.auth || !d.Enabled {
				t.Fatalf("click opened the wrong variant: source=%q protocol=%q endpoint=%q auth=%q enabled=%t", p.connections.source, d.Protocol, d.Endpoint, d.Auth, d.Enabled)
			}
			connectionClick(t, tester, "Cancel connection draft")
			if _, ok := tester.AccessByRole(ui.RoleButton, "Connection "+connectionFlowExisting); !ok || len(s.Connections.Snapshot()) != 1 {
				t.Fatal("cancel did not return to the manager or created an unsaved connection")
			}
		})
	}
}

func TestConnectionFlowOpenAIScrollbarClearsKeyActions(t *testing.T) {
	const width, height = 960, 520
	s := defaultModelFixture(t)
	saveDefaultModelConnection(t, s, connectionFlowExisting, "old-model")
	p := NewNativePage(s)
	tester := openConnectionFlowManager(t, p, width, height)
	startOpenAIConnection(t, tester)
	dialog := assertConnectionFlowModal(t, tester, "Connection form dialog")
	if dialog.W != 520 {
		t.Fatalf("expected the regular connection modal width in a short window, got %v", dialog)
	}
	bounds := func(label string) ui.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok || r.W <= 0 || r.H <= 0 {
			t.Fatalf("missing visible control %q: %v", label, r)
		}
		return r
	}
	body := bounds("Connection form details")
	header, footer := bounds("Connection form header"), bounds("Connection form footer")
	trackStart := body.X + body.W - theme.Space3
	clickTrailingEdge := func(label string) {
		t.Helper()
		r := bounds(label)
		if r.X+r.W > trackStart-theme.Space1 || r.Y < body.Y || r.Y+r.H > body.Y+body.H {
			t.Fatalf("%q overlaps the scroll track or is clipped: control=%v body=%v", label, r, body)
		}
		x, y := r.X+r.W-1, r.Y+r.H/2
		tester.Move(x, y)
		tester.ClickAt(x, y)
	}
	clickTrailingEdge("Toggle API Key visibility")
	if !p.connections.revealAPIKey {
		t.Fatal("hovering the scrollbar viewport blocked the key visibility action")
	}
	clickTrailingEdge("Toggle API Key visibility")
	clickTrailingEdge("Add backup key")
	backup := bounds("Backup key 1")
	if p.connections.revealAPIKey || backup.X+backup.W >= trackStart {
		t.Fatal("the password action or the backup key row crossed the scrollbar gutter")
	}
	tester.Move(trackStart+theme.Space3/2, body.Y+theme.Space2)
	kittest.Screenshot(t, tester, "connection-openai-scrollbar")
	tester.Scroll(trackStart+theme.Space3/2, body.Y+body.H/2, 0, 10000)
	if bounds("Connection form header") != header || bounds("Connection form footer") != footer {
		t.Fatal("scrolling in the gutter moved the fixed dialog header or footer")
	}
	if r := bounds("Edit 模型 ID"); r.Y+r.H > body.Y+body.H || r.Y < body.Y {
		t.Fatalf("scrolling from the gutter did not reach the last field: model=%v body=%v", r, body)
	}
}

func TestConnectionFlowNarrowCreateAndEditPreserveFooterAndSave(t *testing.T) {
	const width, height = 960, 680
	const name, renamed = "Release API", "Release API updated"
	const endpoint = "https://release.example.test/v1/responses"
	const catalog = "https://release.example.test/catalog/models"
	const modelID = "review-model"
	s := defaultModelFixture(t)
	saveDefaultModelConnection(t, s, connectionFlowExisting, "old-model")
	p := NewNativePage(s)
	tester := openConnectionFlowManager(t, p, width, height)
	rect := func(label string) ui.Rect {
		t.Helper()
		r, ok := tester.Find(label)
		if !ok {
			t.Fatalf("missing control %q: %v", label, tester.Texts())
		}
		return r
	}
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "Add Custom connection")
	form := assertConnectionFlowModal(t, tester, "Connection form dialog")
	footer := rect("Connection form footer")
	save := rect("Save connection")
	cancel := rect("Cancel connection draft")
	for label, r := range map[string]ui.Rect{"footer": footer, "save": save, "cancel": cancel} {
		if r.W <= 0 || r.H <= 0 || r.X < form.X || r.X+r.W > form.X+form.W || r.Y < form.Y || r.Y+r.H > form.Y+form.H || r.Y+r.H >= height {
			t.Fatalf("%s is outside the narrow dialog: control=%+v dialog=%+v", label, r, form)
		}
	}
	connectionType(t, tester, "Edit 连接名称", name)
	connectionType(t, tester, "Edit 完整请求地址", endpoint)
	nameBefore := rect("Edit 连接名称")
	connectionClick(t, tester, "Advanced connection headers")
	body := rect("Connection form details")
	tester.Scroll(body.X+body.W/2, body.Y+body.H/2, 0, 10000)
	if nameAfter := rect("Edit 连接名称"); nameAfter == nameBefore {
		t.Fatal("the narrow form's body did not scroll")
	}
	connectionType(t, tester, "Edit 模型目录地址（可选，同源）", catalog)
	connectionType(t, tester, "Edit 模型 ID", modelID)
	tester.Key(0, ui.KeyEnter)
	if rect("Connection form footer") != footer || rect("Save connection") != save || rect("Cancel connection draft") != cancel {
		t.Fatal("scrolling the form moved the fixed footer or its actions")
	}
	connectionClick(t, tester, "Back from connection form")
	assertConnectionFlowModal(t, tester, "Connection source dialog")
	connectionClick(t, tester, "Add Custom connection")
	assertConnectionFlowModal(t, tester, "Connection form dialog")
	if d := p.connections.draft; d.Name != name || d.Endpoint != endpoint || d.CatalogURL != catalog || len(d.Models) != 1 || d.Models[0].ID != modelID {
		t.Fatalf("Back to sources lost the current connection draft: name=%q endpoint=%q catalog=%q models=%v", d.Name, d.Endpoint, d.CatalogURL, d.Models)
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)

	readSaved := func(wantName string) hub.ModelConnection {
		t.Helper()
		entries, err := s.Connections.Read(t.Context())
		if err != nil || len(entries) != 2 {
			t.Fatalf("expected the existing and newly persisted API connection: count=%d err=%v", len(entries), err)
		}
		i := slices.IndexFunc(entries, func(entry hub.ModelConnection) bool { return entry.Name == wantName })
		if i < 0 {
			t.Fatalf("expected %q in durable storage", wantName)
		}
		saved := entries[i]
		if saved.Endpoint != endpoint || saved.CatalogURL != catalog || len(saved.Models) != 1 || saved.Models[0].ID != modelID {
			t.Fatalf("save changed the connection settings: %+v", saved)
		}
		if _, ok := tester.AccessByRole(ui.RoleButton, "Connection "+wantName); !ok {
			t.Fatal("saved connection did not return to its manager")
		}
		return saved
	}
	created := readSaved(name)
	connectionClick(t, tester, "Connection "+name)
	connectionClick(t, tester, "Edit connection")
	assertConnectionFlowModal(t, tester, "Connection form dialog")
	connectionType(t, tester, "Edit 连接名称", "Canceled edit")
	connectionClick(t, tester, "Cancel connection draft")
	if afterCancel := readSaved(name); afterCancel.ID != created.ID || afterCancel.Revision != created.Revision {
		t.Fatal("cancel wrote or replaced the existing connection")
	}
	connectionClick(t, tester, "Edit connection")
	connectionType(t, tester, "Edit 连接名称", renamed)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if updated := readSaved(renamed); updated.ID != created.ID || updated.Revision != created.Revision+1 || s.Runtime.HasActive() {
		t.Fatal("edit did not commit the same connection exactly once or started model execution")
	}
}
