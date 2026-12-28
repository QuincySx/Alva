//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type connectionFaultStore struct {
	hub.ConnectionsStore
	reads, writes      atomic.Int32
	failRead, failSave atomic.Bool
	forgeReceipt       atomic.Bool
	loseReceipt        atomic.Bool
	entered            chan struct{}
	release            chan struct{}
}

func (s *connectionFaultStore) Connections(ctx context.Context) ([]hub.ModelConnection, error) {
	s.reads.Add(1)
	if s.failRead.Load() {
		return nil, errors.New("read unavailable")
	}
	return s.ConnectionsStore.Connections(ctx)
}
func (s *connectionFaultStore) SaveConnection(ctx context.Context, u hub.ConnectionUpdate) (hub.ModelConnection, error) {
	return s.saveConnection(ctx, func() (hub.ModelConnection, error) { return s.ConnectionsStore.SaveConnection(ctx, u) })
}
func (s *connectionFaultStore) CreateConnection(ctx context.Context, request hub.ConnectionCreate) (hub.ModelConnection, error) {
	return s.saveConnection(ctx, func() (hub.ModelConnection, error) {
		return s.ConnectionsStore.(hub.ConnectionCreationStore).CreateConnection(ctx, request)
	})
}
func (s *connectionFaultStore) ConnectionCreation(ctx context.Context, id string) (hub.ConnectionCreationReceipt, error) {
	return s.ConnectionsStore.(hub.ConnectionCreationStore).ConnectionCreation(ctx, id)
}
func (s *connectionFaultStore) SaveConnectionTest(ctx context.Context, id string, revision uint64, test hub.ConnectionTest) error {
	return s.ConnectionsStore.(hub.ConnectionTestStore).SaveConnectionTest(ctx, id, revision, test)
}
func (s *connectionFaultStore) LoadConnectionTest(ctx context.Context, id string) (hub.ConnectionTest, uint64, bool, error) {
	return s.ConnectionsStore.(hub.ConnectionTestStore).LoadConnectionTest(ctx, id)
}
func (s *connectionFaultStore) saveConnection(ctx context.Context, commit func() (hub.ModelConnection, error)) (hub.ModelConnection, error) {
	s.writes.Add(1)
	if s.entered != nil {
		s.entered <- struct{}{}
		select {
		case <-s.release:
		case <-ctx.Done():
			return hub.ModelConnection{}, ctx.Err()
		}
	}
	if s.failSave.Load() {
		return hub.ModelConnection{}, errors.New("private backend failure")
	}
	entry, err := commit()
	if err == nil && s.loseReceipt.Load() {
		return hub.ModelConnection{}, errors.New("fixture lost committed receipt")
	}
	if err == nil && s.forgeReceipt.Load() {
		entry.Name = "unverified receipt name"
	}
	return entry, err
}

func connectionsFixture(t *testing.T) (*product.HubService, *connectionFaultStore) {
	t.Helper()
	s, _ := fixture(t)
	store := &connectionFaultStore{ConnectionsStore: s.Store.(hub.ConnectionsStore)}
	var err error
	s.Connections, err = product.NewConnectionsService(t.Context(), store)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.Connections.Close(context.Background()) })
	return s, store
}

func settleConnections(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if !p.connections.loading && !p.connections.saving {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("connection storage did not settle")
}

func connectionClick(t *testing.T, tester *ui.Tester, label string) {
	t.Helper()
	if label != "Save connection" && label != "Cancel connection draft" && label != "Back from connection form" && label != "Reload connection draft" && label != "Recover connection creation" {
		for range 12 {
			viewport, ok := tester.Find("Connection form details")
			box, found := tester.Find(label)
			if !ok && (strings.HasPrefix(label, "Enable model ") || strings.HasPrefix(label, "Model settings ") || strings.HasPrefix(label, "Test model ")) {
				viewport, ok = tester.Find("Connection details viewport")
			}
			if !ok || !found {
				break
			}
			dy := float32(0)
			if box.W == 0 && box.H == 0 && box.Y <= viewport.Y+1 {
				// A control scrolled out above the viewport collapses to zero size.
				dy = -80
			} else if box.Y < viewport.Y {
				dy = box.Y - viewport.Y - 8
			} else if box.Y+box.H > viewport.Y+viewport.H {
				dy = box.Y + box.H - viewport.Y - viewport.H + 8
			} else {
				break
			}
			tester.Scroll(viewport.X+viewport.W-12, viewport.Y+20, 0, dy)
		}
	}
	if err := tester.Click(label); err != nil {
		t.Fatal(err)
	}
}
func connectionType(t *testing.T, tester *ui.Tester, label, value string) {
	t.Helper()
	connectionClick(t, tester, label)
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type(value)
}
func openConnectionTestPage(t *testing.T, p *NativePage, width, height int) *ui.Tester {
	t.Helper()
	p.openPreferences()
	tester := ui.NewTester(workspaceStaticView(p), width, height)
	connectionClick(t, tester, "Models and connections")
	settleConnections(t, p, tester)
	return tester
}
func startOpenAIConnection(t *testing.T, tester *ui.Tester) {
	t.Helper()
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "Add OpenAI connection")
}

func TestNativeConnectionsExplicitSaveRoutesAndSecretRedaction(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	p.model.Draft = "保留任务草稿"
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	if tester.HasText("完整请求地址") || !tester.HasText("检查模型列表") || tester.HasText("获取模型列表") || tester.HasText("本机 Agent 账户") {
		t.Fatal("preset expanded by default, duplicated catalog fetch, or leaked old local label")
	}
	connectionType(t, tester, "Edit API Key", "dummy-key-never-a-real-credential")
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "exact/model-ID")
	tester.Key(0, ui.KeyEnter)
	if len(p.connections.draft.Models) != 1 || p.connections.modelID != "" {
		t.Fatal("Enter did not add exactly one draft model")
	}
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "exact/model-ID")
	connectionClick(t, tester, "Add model to connection draft")
	if len(p.connections.draft.Models) != 1 {
		t.Fatal("duplicate model added")
	}
	connectionClick(t, tester, "Back from connection form")
	if !p.connections.draft.Enabled {
		t.Fatal("a new connection did not start enabled")
	}
	if store.writes.Load() != 0 || len(s.Connections.Targets()) != 0 || tester.HasText("dummy-key-never-a-real-credential") {
		t.Fatal("draft wrote configuration, enabled routes or exposed a credential")
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entries := s.Connections.Snapshot()
	if len(entries) != 1 || entries[0].Revision != 1 || p.connections.mode != "" || len(s.Connections.Targets()) != 1 || !entries[0].HasAPIKey {
		t.Fatal("explicit save did not commit connection/model route")
	}
	id := entries[0].ID
	for _, label := range []string{"Connection OpenAI", "Edit connection"} {
		r, ok := tester.Find(label)
		manager, managerOK := tester.Find("Connection manager")
		if !ok || !managerOK || r.Y < manager.Y || r.Y+r.H > manager.Y+manager.H {
			t.Fatalf("connection manager content escaped its region: %s %+v", label, r)
		}
	}
	if p.selected != "" || p.model.Draft != "保留任务草稿" || s.Runtime.HasActive() {
		t.Fatal("settings created execution or changed the workspace draft")
	}
	connectionClick(t, tester, "Back to workspace")
	connectionClick(t, tester, "Agent and model")
	connectionClick(t, tester, "Use alva · exact/model-ID")
	if hub.RouteKey(p.workspaceComposerTarget()) != hub.RouteKey(s.Connections.Targets()[0]) || p.model.Draft != "保留任务草稿" || s.Runtime.HasActive() {
		t.Fatal("saved route did not become an explicit composer choice")
	}
	p.openConnections()
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Edit connection")
	if p.connections.draft.ID != id || p.connections.draft.APIKey != "" {
		t.Fatal("edit lost identity or read a saved secret into its draft")
	}
	connectionClick(t, tester, "Connection details")
	connectionClick(t, tester, "Advanced connection headers")
	connectionClick(t, tester, "Replace saved headers")
	connectionClick(t, tester, "Add header")
	connectionType(t, tester, "Header name 1", "X-Private-Token")
	connectionType(t, tester, "Header value 1", "dummy-header-secret")
	if tester.HasText("dummy-header-secret") {
		t.Fatal("header editor exposed secret text")
	}
	connectionClick(t, tester, "Finish connection options")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entry := s.Connections.Snapshot()[0]
	secret, err := store.ConnectionSecrets(t.Context(), id, entry.Revision)
	if err != nil || secret.APIKey != "dummy-key-never-a-real-credential" || secret.Headers["X-Private-Token"] != "dummy-header-secret" || entry.ID != id || len(entry.HeaderNames) != 1 {
		t.Fatal("edit did not preserve identity/key or save explicit headers")
	}
	for _, text := range tester.Texts() {
		if strings.Contains(text, "dummy-") {
			t.Fatal("management list exposed a credential")
		}
	}
	connectionClick(t, tester, "Edit connection")
	connectionClick(t, tester, "Delete key 1")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entry = s.Connections.Snapshot()[0]
	secret, err = store.ConnectionSecrets(t.Context(), id, entry.Revision)
	if err != nil || entry.HasAPIKey || secret.APIKey != "" || entry.Auth != "none" {
		t.Fatal("clearing the saved key did not leave a keyless connection")
	}
	connectionClick(t, tester, "Connection access details")
	connectionClick(t, tester, "Toggle connection enabled")
	settleConnections(t, p, tester)
	if len(s.Connections.Targets()) != 0 || s.Connections.Snapshot()[0].Enabled {
		t.Fatal("explicit disable did not remove future routes")
	}
	connectionClick(t, tester, "Delete connection")
	if len(s.Connections.Snapshot()) != 1 {
		t.Fatal("delete review deleted early")
	}
	connectionClick(t, tester, "Cancel delete connection")
	connectionClick(t, tester, "Delete connection")
	connectionClick(t, tester, "Confirm delete connection")
	settleConnections(t, p, tester)
	if len(s.Connections.Snapshot()) != 0 {
		t.Fatal("confirmed delete did not remove the connection")
	}
}

func TestNativeConnectionsSaveWithoutAPIKey(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	if tester.HasText("认证方式") {
		t.Fatal("the form still asks for an authentication mode")
	}
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "exact/model-ID")
	connectionClick(t, tester, "Add model to connection draft")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entries := s.Connections.Snapshot()
	if len(entries) != 1 || entries[0].Auth != "none" || entries[0].HasAPIKey || len(s.Connections.Targets()) != 1 {
		t.Fatalf("a connection without a key was not saved as a usable route: %+v", entries)
	}
	// Saving a preset without its key is allowed, but the manager says requests will likely fail.
	if !tester.HasText("未设置 OpenAI 的 API Key") || tester.HasText("还没有启用的模型") {
		t.Fatalf("keyless preset save did not warn (or warned about selection): %q", tester.Texts())
	}
	secret, err := store.ConnectionSecrets(t.Context(), entries[0].ID, entries[0].Revision)
	if err != nil || secret.APIKey != "" {
		t.Fatal("a keyless connection stored a credential", err)
	}
}

func TestNativeConnectionsBackCancelFailureConflictAndColdBuild(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	p.pane = "inspector"
	p.inspectCursor = 37
	tester := openConnectionTestPage(t, p, 1000, 720)
	startOpenAIConnection(t, tester)
	connectionType(t, tester, "Edit API Key", "dummy-draft-key")
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Add OpenAI connection")
	if p.connections.draft.APIKey != "dummy-draft-key" {
		t.Fatal("source Back discarded the draft")
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Edit connection")
	connectionType(t, tester, "Edit 连接名称", "retained edit")
	reads := store.reads.Load()
	for i := 0; i < 3; i++ {
		tester.Frame()
		p.poll()
	}
	if store.reads.Load() != reads {
		t.Fatal("Build or observation read storage")
	}
	store.failSave.Store(true)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if p.connections.draft.Name != "retained edit" || p.connections.mode != "form" || !tester.HasText("保存失败") || s.Connections.Snapshot()[0].Name != "OpenAI" || tester.HasText("private backend failure") {
		t.Fatal("failed save lost a draft, leaked backend detail or claimed success")
	}
	store.failSave.Store(false)
	entry := s.Connections.Snapshot()[0]
	if _, err := s.Connections.SetEnabled(t.Context(), entry.ID, entry.Revision, true); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if !tester.HasText("其他窗口") || p.connections.draft.Name != "retained edit" {
		t.Fatal("conflict overwrote the current draft")
	}
	store.failRead.Store(true)
	connectionClick(t, tester, "Reload connection draft")
	settleConnections(t, p, tester)
	if !p.connections.readFailed || p.connections.draft.Name != "retained edit" || !tester.HasText("无法读取连接") || tester.HasText("重新读取") {
		t.Fatal("failed form reload lost the draft or exposed a second read action")
	}
	store.failRead.Store(false)
	connectionClick(t, tester, "Reload connection draft")
	settleConnections(t, p, tester)
	if p.connections.draft.Name != "OpenAI" || p.connections.draft.ExpectedRevision != 2 {
		t.Fatal("explicit reload did not load committed revision")
	}
	connectionClick(t, tester, "Replace key 1")
	connectionType(t, tester, "Replacement for key 1", "dummy-unsaved-key")
	if p.connections.keyRows[0].value != "dummy-unsaved-key" {
		t.Fatal("row replacement did not hold the typed key")
	}
	connectionClick(t, tester, "Cancel connection draft")
	if p.connections.draft.APIKey != "" || p.connections.keyRows != nil || len(p.connections.headers) != 0 || p.connections.mode != "" {
		t.Fatal("Cancel retained secret fields")
	}
	connectionClick(t, tester, "Back to workspace")
	if p.pane != "inspector" || p.inspectCursor != 37 {
		t.Fatal("settings return lost the original Inspector")
	}
	if s.Runtime.HasActive() {
		t.Fatal("settings executed a model")
	}
}

func TestNativeConnectionsInvalidReadAndActualSaveCloseGuard(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	store.failRead.Store(true)
	tester := openConnectionTestPage(t, p, 1240, 850)
	if !p.connections.readFailed || store.reads.Load() == 0 || !tester.HasText("无法读取连接") {
		t.Fatal("entering the manager did not expose the automatic read failure")
	}
	if _, ok := tester.Find("添加连接"); ok {
		t.Fatal("failed read offered a first connection based on unknown data")
	}
	store.failRead.Store(false)
	connectionClick(t, tester, "重新读取")
	settleConnections(t, p, tester)
	if p.connections.readFailed || tester.HasText("重新读取") || tester.HasText("刷新连接") {
		t.Fatal("recovery kept an unconditional read action after success")
	}
	startOpenAIConnection(t, tester)
	connectionType(t, tester, "Edit API Key", "dummy-close-key")
	store.entered, store.release = make(chan struct{}, 1), make(chan struct{})
	connectionClick(t, tester, "Save connection")
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("save did not reach storage")
	}
	event := new(mygo.CloseEvent)
	if !p.guardConnectionsClose(event) || !event.DefaultPrevented() || !p.connections.saving || len(s.Connections.Snapshot()) != 0 {
		t.Fatal("close discarded a pending save owner or claimed it committed")
	}
	close(store.release)
	settleConnections(t, p, tester)
	if p.connections.saving || len(s.Connections.Snapshot()) != 1 || p.guardConnectionsClose(new(mygo.CloseEvent)) {
		t.Fatal("save completion did not release close guard")
	}
}

func TestNativeConnectionsManagerReadsAgainAfterStorageConflict(t *testing.T) {
	for _, action := range []string{"Toggle connection enabled", "Enable model fixture-model", "Confirm delete connection"} {
		t.Run(action, func(t *testing.T) {
			s, store := connectionsFixture(t)
			update := hub.ConnectionUpdate{Name: "Previous configuration", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/chat", Auth: "none",
				Enabled: true, Models: []hub.ConnectionModel{{ID: "fixture-model", Enabled: true}}}
			entry, err := s.Connections.Save(t.Context(), update)
			if err != nil {
				t.Fatal(err)
			}
			p := NewNativePage(s)
			tester := openConnectionTestPage(t, p, 960, 680)
			if action != "Enable model fixture-model" {
				connectionClick(t, tester, "Connection access details")
			}
			if action == "Confirm delete connection" {
				connectionClick(t, tester, "Delete connection")
			}
			// An independent owner commits directly to the same store; this window's service cache is still old.
			update.ID, update.ExpectedRevision, update.Name = entry.ID, entry.Revision, "Current configuration"
			if _, err := store.ConnectionsStore.SaveConnection(t.Context(), update); err != nil {
				t.Fatal(err)
			}
			reads := store.reads.Load()
			connectionClick(t, tester, action)
			settleConnections(t, p, tester)
			if !p.connections.readConflict || p.connections.deleteReview || !tester.HasText("连接已更改或删除。") || store.reads.Load() != reads {
				t.Fatal("rejected mutation did not offer explicit recovery or retained a stale delete review")
			}
			connectionClick(t, tester, "重新读取")
			settleConnections(t, p, tester)
			if p.connections.readConflict || !tester.HasText("Current configuration") || tester.HasText("重新读取") || store.reads.Load() != reads+1 {
				t.Fatal("explicit recovery did not display the committed connection")
			}
		})
	}
}

func TestNativeConnectionsNativeChoicesValidationAndViewport(t *testing.T) {
	for _, size := range []struct{ width, height int }{{1240, 850}, {1000, 720}, {960, 680}} {
		s, store := connectionsFixture(t)
		p := NewNativePage(s)
		tester := openConnectionTestPage(t, p, size.width, size.height)
		connectionClick(t, tester, "添加连接")
		connectionClick(t, tester, "Add Local connection")
		if !tester.HasText("无需认证") || tester.HasText("API Key（可选）") || p.connections.draft.Auth != "none" || p.connections.draft.Endpoint != "" {
			t.Fatal("local connection invented an endpoint or did not start without authentication")
		}
		connectionClick(t, tester, "Connection protocol")
		connectionClick(t, tester, "Anthropic Messages")
		if p.connections.draft.Protocol != "anthropic" {
			t.Fatal("native protocol choice did not edit the draft")
		}
		connectionClick(t, tester, "Connection protocol")
		tester.Key(0, ui.KeyEscape)
		if p.connections.mode != "form" {
			t.Fatal("Escape from a select closed its form")
		}
		for _, label := range []string{"Save connection", "Cancel connection draft", "Back from connection form"} {
			r, ok := tester.Find(label)
			if !ok || r.X < workspaceWindowInset || r.Y < 0 || r.X+r.W > float32(size.width)-workspaceWindowInset || r.Y+r.H > float32(size.height)-workspaceWindowInset {
				t.Fatalf("%s outside the connection viewport: %+v", label, r)
			}
		}
		connectionType(t, tester, "Edit 完整请求地址", "http://remote.example/v1/messages?debug=1")
		connectionClick(t, tester, "Save connection")
		settleConnections(t, p, tester)
		if p.connections.mode != "form" || p.connections.draft.Endpoint != "http://remote.example/v1/messages?debug=1" || !tester.HasText("保存失败") || store.writes.Load() != 0 {
			t.Fatal("invalid endpoint reached storage or discarded the draft")
		}
		// Plain HTTP to a non-loopback host is allowed (LAN and self-hosted gateways).
		connectionType(t, tester, "Edit 完整请求地址", "http://remote.example/v1/messages")
		connectionClick(t, tester, "Save connection")
		settleConnections(t, p, tester)
		if saved := s.Connections.Snapshot(); len(saved) != 1 || saved[0].Endpoint != "http://remote.example/v1/messages" || len(s.Connections.Targets()) != 0 || s.Runtime.HasActive() {
			t.Fatal("empty-model remote HTTP connection could not save or fabricated a usable model", p.connections.problem)
		}
	}
}

func settleConnectionProbe(t *testing.T, p *NativePage, tester *ui.Tester) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		tester.Frame()
		if !p.connections.requestBusy {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("connection request did not finish actual cleanup")
}
func startLocalCatalogForm(t *testing.T, p *NativePage, tester *ui.Tester, address string) {
	t.Helper()
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "Add Local connection")
	connectionType(t, tester, "Edit 完整请求地址", address+"/chat/completions")
	connectionClick(t, tester, "Connection details")
	connectionType(t, tester, "Edit 模型目录地址（可选，同源）", address+"/models")
	connectionClick(t, tester, "Finish connection options")
}
func TestNativeConnectionCatalogRealClickSixStatesAndManualMerge(t *testing.T) {
	var calls atomic.Int32
	var mode atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		if r.Method != "GET" || r.URL.Path != "/models" || r.Header.Get("Authorization") != "" {
			t.Error("UI request changed explicit source/method/auth")
		}
		switch mode.Load() {
		case 1:
			w.WriteHeader(401)
			fmt.Fprint(w, "secret-response-never-shown")
		case 2:
			fmt.Fprint(w, `{"data":[]}`)
		case 3:
			w.WriteHeader(404)
		case 4:
			fmt.Fprint(w, `{"data":[`)
		default:
			fmt.Fprint(w, `{"data":[{"id":"manual-ID"},{"id":"candidate-ID"},{"id":"third-ID"}`)
			for i := 0; i < 8; i++ {
				fmt.Fprintf(w, `,{"id":"extra-%02d"}`, i)
			}
			fmt.Fprint(w, `]}`)
		}
	}))
	defer server.Close()
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	startLocalCatalogForm(t, p, tester, server.URL)
	if p.connections.catalogState != "idle" || calls.Load() != 0 || store.writes.Load() != 0 {
		t.Fatal("cold form performed network/storage or lacked Idle")
	}
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "manual-ID")
	tester.Key(0, ui.KeyEnter)
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	if p.connections.catalogState != "ready" || len(p.connections.catalogModels) != 11 || len(p.connections.draft.Models) != 1 {
		t.Fatal("fetch did not produce candidates without selection")
	}
	connectionClick(t, tester, "Next model catalog page")
	if _, found := tester.Find("Add catalog model extra-07"); !found {
		t.Fatal("long catalog next page did not expose later candidates")
	}
	connectionClick(t, tester, "Previous model catalog page")
	connectionType(t, tester, "Search fetched models", "candidate")
	if !tester.HasText("candidate-ID") || tester.HasText("third-ID") {
		t.Fatal("catalog query did not filter exact results")
	}
	// Select a fetched candidate with the actual native button.
	for _, candidate := range p.connections.catalogModels {
		if candidate.Enabled {
			t.Fatal("fetching enabled a catalog candidate", candidate.ID)
		}
	}
	connectionClick(t, tester, "Add catalog model candidate-ID")
	// G2-11: an explicit add starts enabled, like a new connection (G1-03).
	if len(p.connections.draft.Models) != 2 || !p.connections.draft.Models[1].Enabled {
		t.Fatal("added catalog model was not enabled or did not merge")
	}
	for _, candidate := range p.connections.catalogModels {
		if candidate.Enabled {
			t.Fatal("adding mutated the fetched catalog", candidate.ID)
		}
	}
	// The user can still untick it before saving; the choice is kept.
	connectionClick(t, tester, "Manage draft models")
	connectionClick(t, tester, "Enable model candidate-ID")
	if p.connections.draft.Models[1].Enabled {
		t.Fatal("unticking the added model did not stick")
	}
	connectionClick(t, tester, "Enable model candidate-ID")
	if !p.connections.draft.Models[1].Enabled {
		t.Fatal("re-ticking the added model did not stick")
	}
	if os.Getenv("ALVA_CHAT_SCREENSHOT_DIR") != "" {
		tester.SetSize(960, 900) // show the added row with its 启用 box
		tester.Frame()
		saveChatScreenshot(t, tester, "fx4-catalog-added-enabled.png")
		tester.SetSize(960, 680)
		tester.Frame()
	}
	connectionClick(t, tester, "Back from connection form")
	connectionType(t, tester, "Search fetched models", "manual")
	connectionClick(t, tester, "Added catalog model manual-ID")
	if len(p.connections.draft.Models) != 2 || !p.connections.draft.Models[0].Enabled {
		t.Fatal("catalog selection duplicated or changed manual model")
	}
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	connectionClick(t, tester, "Back from connection form")
	if p.connections.testState != "ready" || !tester.HasText("已收到模型列表（11 个模型）") {
		t.Fatal("test result misstated validation scope")
	}
	connectionClick(t, tester, "Choose connection models")
	for _, tc := range []struct {
		mode  int32
		state string
	}{{1, "error"}, {2, "empty"}, {3, "unavailable"}, {4, "error"}} {
		mode.Store(tc.mode)
		connectionClick(t, tester, "Fetch connection models")
		settleConnectionProbe(t, p, tester)
		if p.connections.catalogState != tc.state || len(p.connections.draft.Models) != 2 || tester.HasText("secret-response-never-shown") {
			t.Fatal("catalog state conflated or draft lost", tc.state, p.connections.catalogState)
		}
	}
	if store.writes.Load() != 0 || s.Runtime.HasActive() {
		t.Fatal("catalog/test created execution or saved config")
	}
	for _, label := range []string{"Save connection", "Cancel connection draft", "Back from connection form"} {
		box, ok := tester.Find(label)
		if !ok || box.Y < 0 || box.Y+box.H > 680 {
			t.Fatal("fixed form action unreachable at minimum size", label, box)
		}
	}
}
func TestNativeConnectionCatalogLoadingCancelSourceEditLateAndClose(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		entered <- struct{}{}
		select {
		case <-release:
			fmt.Fprint(w, `{"data":[{"id":"obsolete-model"}]}`)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	s, _ := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	startLocalCatalogForm(t, p, tester, server.URL)
	connectionClick(t, tester, "Check connection model list")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("explicit fetch did not reach server")
	}
	if !p.connections.requestBusy || p.connections.catalogState != "loading" {
		t.Fatal("actual Loading missing")
	}
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "typed-while-loading")
	tester.Key(0, ui.KeyEnter)
	if len(p.connections.draft.Models) != 1 {
		t.Fatal("loading blocked manual entry")
	}
	connectionClick(t, tester, "Back from connection form")
	connectionType(t, tester, "Edit 完整请求地址", server.URL+"/new-source")
	settleConnectionProbe(t, p, tester)
	if p.connections.catalogState != "idle" || len(p.connections.catalogModels) != 0 || p.connections.draft.Endpoint != server.URL+"/new-source" || len(p.connections.draft.Models) != 1 {
		t.Fatal("late request overwrote edited source/manual draft")
	}
	connectionClick(t, tester, "Check connection model list")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("request did not reach explicit catalog")
	}
	connectionClick(t, tester, "Cancel connection request")
	settleConnectionProbe(t, p, tester)
	if p.connections.catalogState != "idle" || !tester.HasText("请求已取消") {
		t.Fatal("explicit cancellation not truthful")
	}
	connectionClick(t, tester, "Check connection model list")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("request did not reach explicit catalog")
	}
	event := new(mygo.CloseEvent)
	if !p.guardConnectionsClose(event) || !event.DefaultPrevented() || !p.connections.requestBusy {
		t.Fatal("Close failed to retain pending request owner")
	}
	settleConnectionProbe(t, p, tester)
	if p.guardConnectionsClose(new(mygo.CloseEvent)) {
		t.Fatal("finished cleanup retained close guard")
	}
	connectionClick(t, tester, "Check connection model list")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("request did not reach explicit catalog")
	}
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Add OpenAI connection")
	close(release)
	settleConnectionProbe(t, p, tester)
	if p.connections.source != "OpenAI" || p.connections.draft.Endpoint != "https://api.openai.com/v1/responses" || len(p.connections.catalogModels) != 0 || p.connections.testState == "ready" {
		t.Fatal("old source completion contaminated replacement draft")
	}
	connectionClick(t, tester, "Cancel connection draft")
	if p.connections.draft.APIKey != "" || p.connections.requestBusy {
		t.Fatal("cancel failed to clear secret draft/finish request")
	}
}

func TestNativeConnectionCatalogRetryKeepsItsActionWhileRequestIsInFlight(t *testing.T) {
	entered, release := make(chan struct{}, 2), make(chan struct{})
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch calls.Add(1) {
		case 1:
			fmt.Fprint(w, `{"data":[{"id":"initial-model"}]}`)
			return
		case 2:
			http.Error(w, "temporary fixture failure", http.StatusServiceUnavailable)
			return
		}
		entered <- struct{}{}
		select {
		case <-release:
			fmt.Fprint(w, `{"data":[{"id":"recovered-model"}]}`)
		case <-r.Context().Done():
		}
	}))
	defer server.Close()
	defer close(release)
	service, _ := connectionsFixture(t)
	p := NewNativePage(service)
	tester := openConnectionTestPage(t, p, 960, 680)
	startLocalCatalogForm(t, p, tester, server.URL)
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	connectionClick(t, tester, "Fetch connection models")
	settleConnectionProbe(t, p, tester)
	if p.connections.catalogState != "error" || !tester.HasText("重试") {
		t.Fatal("catalog fixture did not reach its retry state")
	}
	if view, ok := tester.Find("Connection form details"); ok {
		tester.Scroll(view.X+view.W/2, view.Y+view.H/2, 0, 10000)
	}
	before, _ := tester.Find("Fetch connection models")
	connectionClick(t, tester, "Fetch connection models")
	select {
	case <-entered:
	case <-time.After(time.Second):
		t.Fatal("explicit retry did not reach the local catalog")
	}
	if after, ok := tester.Find("Fetch connection models"); !ok || before != after || !tester.HasText("重试") || !tester.Focused("Fetch connection models") {
		t.Fatal("in-flight retry changed its action name, width or focus", before, after)
	}
	connectionClick(t, tester, "Fetch connection models")
	tester.Key(0, ui.KeyEnter)
	if calls.Load() != 3 || !p.connections.requestBusy {
		t.Fatal("busy retry dispatched another request", calls.Load())
	}
	connectionClick(t, tester, "Cancel connection request")
	settleConnectionProbe(t, p, tester)
	if p.connections.catalogState != "idle" || !tester.HasText("请求已取消") {
		t.Fatal("retry cancellation did not retain its actual cleanup result")
	}
}

func TestNativeConnectionsFoundationGeometry(t *testing.T) {
	s, _ := connectionsFixture(t)
	_, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "OpenAI", Protocol: "openai_responses", Auth: "none", Endpoint: "https://api.openai.com/v1/responses", Models: []hub.ConnectionModel{{ID: "test-model", Name: "Test model"}}})
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	list, listOK := tester.Find("Connection list")
	models, modelsOK := tester.Find("Connection models")
	row, rowOK := tester.Find("Connection OpenAI")
	if !listOK || !modelsOK || !rowOK || list.W != 212 || list.Y != models.Y || models.X-list.X-list.W != 20 || row.H != 32 {
		t.Fatalf("Foundation manager layout: list=%+v models=%+v row=%+v", list, models, row)
	}
	tester.SetSize(960, 680)
	tester.Frame()
	detail, detailOK := tester.Find("Connection details viewport")
	for _, label := range []string{"Edit connection", "Connection access details", "Add model manually"} {
		action, found := tester.Find(label)
		if !detailOK || !found || action.W < 28 || action.H < 28 || action.X < detail.X || action.X+action.W > detail.X+detail.W ||
			action.Y < detail.Y || action.Y+action.H > detail.Y+detail.H {
			t.Fatalf("%s clipped in compact connection detail: action=%+v detail=%+v", label, action, detail)
		}
	}
	connectionClick(t, tester, "Connection access details")
	for _, label := range []string{"Toggle connection enabled", "Delete connection", "Open model list check"} {
		action, found := tester.Find(label)
		if !found || action.W < 28 || action.H < 28 || action.X < detail.X || action.X+action.W > detail.X+detail.W || action.Y < detail.Y || action.Y+action.H > detail.Y+detail.H {
			t.Fatalf("%s clipped in expanded compact connection detail: action=%+v detail=%+v", label, action, detail)
		}
	}
	connectionClick(t, tester, "Delete connection")
	connectionClick(t, tester, "Cancel delete connection")
	tester.SetSize(1240, 850)
	tester.Frame()
	startOpenAIConnection(t, tester)
	dialog, dialogOK := tester.Find("Connection form dialog")
	footer, footerOK := tester.Find("Connection form footer")
	cancel, cancelOK := tester.Find("Cancel connection draft")
	save, saveOK := tester.Find("Save connection")
	key, keyOK := tester.Find("Edit API Key")
	password, passwordOK := tester.Find("API Key password control")
	leading, leadingOK := tester.Find("API Key leading icon")
	reveal, revealOK := tester.Find("API Key reveal icon")
	fetch, fetchOK := tester.Find("Fetch connection models")
	check, checkOK := tester.Find("Check connection model list")
	if !dialogOK || !footerOK || !cancelOK || !saveOK || !keyOK || !checkOK || dialog.W != 536 || footer.W != 486 || footer.H != 36 || key.H != 40 || cancel.H != 28 || save.H != 36 || check.H != 36 || check.X-save.X-save.W != 8 || footer.X+footer.W != check.X+check.W {
		t.Fatalf("Foundation dialog controls: dialog=%+v footer=%+v key=%+v cancel=%+v save=%+v", dialog, footer, key, cancel, save)
	}
	if fetchOK {
		t.Fatal("duplicate Fetch connection models button shown while idle and untested")
	}
	if !passwordOK || !leadingOK || !revealOK || password.W != footer.W || leading.W != 14 || leading.H != 14 || reveal.W != 14 || reveal.H != 14 || leading.X-password.X != 12 || key.X-leading.X-leading.W != 8 || password.X+password.W-reveal.X-reveal.W != 10 {
		t.Fatalf("Foundation Password slots alignment: control=%+v leading=%+v input=%+v reveal=%+v", password, leading, key, reveal)
	}
	p.connections.catalogState = "ready"
	tester.Frame()
	connectionClick(t, tester, "Choose connection models")
	footer, _ = tester.Find("Connection form footer")
	if fetch, fetchOK = tester.Find("Fetch connection models"); fetchOK && fetch.H == 0 {
		view, ok := tester.Find("Connection form details")
		if !ok {
			t.Fatal("missing form viewport")
		}
		tester.Scroll(view.X+view.W/2, view.Y+view.H/2, 0, 10000)
		fetch, fetchOK = tester.Find("Fetch connection models")
	}
	if !fetchOK || fetch.X+fetch.W != footer.X+footer.W {
		t.Fatalf("Foundation model action alignment: fetch=%+v footer=%+v", fetch, footer)
	}
	connectionClick(t, tester, "Back from connection form")
	back, backOK := tester.AccessByRole(ui.RoleButton, "Back from connection form")
	if tester.HasText("模型目录地址（可选，同源）") || !tester.HasText("api.openai.com") || !backOK || back.Description != "返回选择来源" {
		t.Fatal("preset hierarchy expanded optional details or lost canonical source/header")
	}
}

func TestNativeConnectionsLongListAlignsAndScrollsIndependently(t *testing.T) {
	s, _ := connectionsFixture(t)
	for i := range 28 {
		if _, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
			Name: fmt.Sprintf("Connection fixture %02d", i), Protocol: "openai_chat", Auth: "none", Endpoint: "http://127.0.0.1:1/v1/chat/completions",
			Enabled: true, Models: []hub.ConnectionModel{{ID: "fixture-model", Enabled: true}},
		}); err != nil {
			t.Fatal(err)
		}
	}
	entries := s.Connections.Snapshot()
	last := entries[len(entries)-1]
	for _, size := range []struct{ width, height int }{{1440, 960}, {960, 680}} {
		t.Run(fmt.Sprint(size.width), func(t *testing.T) {
			p := NewNativePage(s)
			tester := openConnectionTestPage(t, p, size.width, size.height)
			list, listOK := tester.Find("Connection list")
			view, viewOK := tester.Find("Connections list viewport")
			detail, detailOK := tester.Find("Connection details viewport")
			if !listOK || !viewOK || !detailOK || list.Y != detail.Y || view.Y <= list.Y || view.Y+view.H > list.Y+list.H {
				t.Fatalf("misaligned or clipped connection panes: list=%+v viewport=%+v detail=%+v", list, view, detail)
			}
			label := "Connection " + last.Name
			if box, ok := tester.Find(label); !ok || box.Y+box.H <= view.Y+view.H {
				t.Fatalf("last list row should require scrolling: row=%+v viewport=%+v", box, view)
			}
			tester.Scroll(view.X+view.W/2, view.Y+view.H/2, 0, 10000)
			if box, ok := tester.Find(label); !ok || box.Y < view.Y || box.Y+box.H > view.Y+view.H {
				t.Fatalf("last list row did not scroll into view: row=%+v viewport=%+v", box, view)
			}
			if after, ok := tester.Find("Connection details viewport"); !ok || after != detail {
				t.Fatalf("scrolling connection names moved the detail viewport: before=%+v after=%+v", detail, after)
			}
			connectionClick(t, tester, label)
			if p.connections.selected != last.ID {
				t.Fatalf("last connection was not selectable: got %q, want %q", p.connections.selected, last.ID)
			}
		})
	}
}

func TestNativeConnectionsKeyVisibilityOnlyRevealsCurrentDraft(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	const key = "dummy-visible-only-after-explicit-action"
	connectionType(t, tester, "Edit API Key", key)
	if p.connections.revealAPIKey || tester.HasText(key) {
		t.Fatal("new key draft was not masked by default")
	}
	connectionClick(t, tester, "Toggle API Key visibility")
	tester.Frame()
	tester.Frame()
	if !p.connections.revealAPIKey || p.connections.draft.APIKey != key {
		t.Fatal("explicit reveal did not retain the current draft")
	}
	revealed := connectionInputRendering(t, tester, "Edit API Key")
	connectionClick(t, tester, "Toggle API Key visibility")
	tester.Frame()
	tester.Frame()
	if p.connections.revealAPIKey || tester.HasText(key) || connectionInputRendering(t, tester, "Edit API Key") == revealed {
		t.Fatal("explicit hide did not mask the draft")
	}
	connectionClick(t, tester, "Toggle API Key visibility")
	connectionClick(t, tester, "Back from connection form")
	connectionClick(t, tester, "Add OpenAI connection")
	if p.connections.revealAPIKey || tester.HasText(key) || p.connections.draft.APIKey != key {
		t.Fatal("returning through sources exposed or discarded the retained key draft")
	}
	connectionClick(t, tester, "Toggle API Key visibility")
	p.openPreferences()
	tester.Frame()
	p.openConnections()
	tester.Frame()
	if p.connections.revealAPIKey || tester.HasText(key) || p.connections.draft.APIKey != key {
		t.Fatal("leaving the connection page retained reveal or discarded its draft")
	}
	connectionClick(t, tester, "Toggle API Key visibility")
	store.failSave.Store(true)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if p.connections.revealAPIKey || tester.HasText(key) || p.connections.draft.APIKey != key {
		t.Fatal("failed save retained reveal or lost the editable draft")
	}
	store.failSave.Store(false)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Edit connection")
	if _, found := tester.Find("Edit API Key"); found {
		t.Fatal("a connection with saved keys must edit them through their rows")
	}
	connectionClick(t, tester, "Replace key 1")
	connectionClick(t, tester, "Toggle API Key visibility")
	if p.connections.draft.APIKey != "" || p.connections.keyRows[0].value != "" || tester.HasText(key) {
		t.Fatal("reveal read a saved credential into the empty edit draft")
	}
	connectionClick(t, tester, "Cancel connection draft")
	if p.connections.revealAPIKey || p.connections.draft.APIKey != "" {
		t.Fatal("cancel retained reveal or the key draft")
	}
}

// Tester.Texts lists element labels, so it cannot verify a password's
// displayed value. Compare only the rendered input interior for reveal/hide.
func connectionInputRendering(t *testing.T, tester *ui.Tester, label string) [32]byte {
	t.Helper()
	r, ok := tester.Find(label)
	if !ok {
		t.Fatal("missing password input")
	}
	img := tester.Image()
	var pixels []byte
	for y := int(r.Y) + 2; y < int(r.Y+r.H)-2; y++ {
		for x := int(r.X) + 2; x < int(r.X+r.W)-2; x++ {
			pixel := img.RGBAAt(x, y)
			pixels = append(pixels, pixel.R, pixel.G, pixel.B, pixel.A)
		}
	}
	return sha256.Sum256(pixels)
}

func TestNativeConnectionsDeleteReviewCannotFollowAnotherWindowsEdit(t *testing.T) {
	s, _ := connectionsFixture(t)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "reviewed connection", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/chat", Auth: "none"})
	if err != nil {
		t.Fatal(err)
	}
	reviewer, editor := NewNativePage(s), NewNativePage(s)
	reviewUI := openConnectionTestPage(t, reviewer, 1240, 850)
	editUI := openConnectionTestPage(t, editor, 1240, 850)
	connectionClick(t, reviewUI, "Connection access details")
	connectionClick(t, reviewUI, "Delete connection")
	connectionClick(t, editUI, "Edit connection")
	connectionType(t, editUI, "Edit 连接名称", "changed after delete review")
	connectionClick(t, editUI, "Save connection")
	settleConnections(t, editor, editUI)
	reviewUI.Frame()
	if reviewer.connections.deleteReview || !reviewUI.HasText("重新审阅") {
		t.Fatal("another window's edit retained an approval to delete the newer revision")
	}
	if _, ok := reviewUI.Find("Confirm delete connection"); ok {
		t.Fatal("stale delete confirmation remained actionable")
	}
	current, ok := s.Connections.Connection(entry.ID)
	if !ok || current.Revision != entry.Revision+1 || current.Name != "changed after delete review" {
		t.Fatal("review invalidation modified the other window's committed connection")
	}
	connectionClick(t, reviewUI, "Delete connection")
	connectionClick(t, reviewUI, "Confirm delete connection")
	settleConnections(t, reviewer, reviewUI)
	if len(s.Connections.Snapshot()) != 0 || s.Runtime.HasActive() {
		t.Fatal("a fresh review could not delete exactly its current revision")
	}
}

func TestNativeConnectionsDeletedEditKeepsItsOwnDraftAndReloadExplainsAbsence(t *testing.T) {
	s, store := connectionsFixture(t)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "editing connection", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/chat", Auth: "none"})
	if err != nil {
		t.Fatal(err)
	}
	_, err = s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "other account", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:2/chat", Auth: "api_key", APIKey: "dummy-other-account-key", ReplaceHeaders: true, Headers: map[string]string{"X-Other-Account": "dummy-other-header"}})
	if err != nil {
		t.Fatal(err)
	}
	p, remover := NewNativePage(s), NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	removeUI := openConnectionTestPage(t, remover, 960, 680)
	connectionClick(t, tester, "Connection editing connection")
	connectionClick(t, tester, "Edit connection")
	// The keyless connection reads back as 无需认证; a key needs API Key first.
	connectionClick(t, tester, "Connection auth")
	connectionClick(t, tester, "API Key")
	connectionType(t, tester, "Edit API Key", "dummy-unsaved-edit")
	connectionClick(t, tester, "Connection details")
	connectionClick(t, tester, "Advanced connection headers")
	connectionClick(t, tester, "Finish connection options")
	connectionClick(t, removeUI, "Connection editing connection")
	connectionClick(t, removeUI, "Connection access details")
	connectionClick(t, removeUI, "Delete connection")
	connectionClick(t, removeUI, "Confirm delete connection")
	settleConnections(t, remover, removeUI)
	tester.Frame()
	if _, found := tester.Find("Clear saved API Key"); found || tester.HasText("已保存：X-Other-Account") {
		t.Fatal("deleted connection's draft borrowed another account's saved secret metadata")
	}
	connectionClick(t, tester, "Reload connection draft")
	settleConnections(t, p, tester)
	if !tester.HasText("已被删除") || p.connections.draft.ID != entry.ID || p.connections.draft.APIKey != "dummy-unsaved-edit" {
		t.Fatal("reload silently retained a missing edit or discarded its recoverable draft")
	}
	for _, label := range []string{"Save connection", "Cancel connection draft", "Reload connection draft"} {
		bounds, ok := tester.Find(label)
		if !ok || bounds.Y < 24 || bounds.Y+bounds.H > 656 {
			t.Fatalf("missing-connection error moved %s outside the viewport: %+v", label, bounds)
		}
	}
	writes := store.writes.Load()
	connectionClick(t, tester, "Save connection")
	if p.connections.saving || store.writes.Load() != writes {
		t.Fatal("known deleted edit accepted another save")
	}
	connectionClick(t, tester, "Cancel connection draft")
	if p.connections.draft.APIKey != "" || !tester.HasText("other account") || s.Runtime.HasActive() {
		t.Fatal("return from missing edit blocked current connections or retained its secret draft")
	}
}

func TestNativeConnectionsUnverifiedSaveKeepsEditUntilExplicitReload(t *testing.T) {
	s, store := connectionsFixture(t)
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "before edit", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:1/chat", Auth: "none"})
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	connectionClick(t, tester, "Edit connection")
	connectionType(t, tester, "Edit 连接名称", "actual committed edit")
	store.forgeReceipt.Store(true)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if p.connections.mode != "form" || p.connections.draft.Name != "actual committed edit" || !tester.HasText("保存失败") || !tester.HasText("reload before retrying") {
		t.Fatal("an unverified save receipt cleared the draft or claimed success")
	}
	if current, _ := s.Connections.Connection(entry.ID); current.Revision != entry.Revision || current.Name != "before edit" {
		t.Fatal("unverified receipt was published as committed configuration")
	}
	store.forgeReceipt.Store(false)
	connectionClick(t, tester, "Reload connection draft")
	settleConnections(t, p, tester)
	if p.connections.draft.ExpectedRevision != entry.Revision+1 || p.connections.draft.Name != "actual committed edit" {
		t.Fatal("explicit reload did not reconcile the actual committed result")
	}
	connectionType(t, tester, "Edit 连接名称", "reviewed final edit")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if current, _ := s.Connections.Connection(entry.ID); current.Revision != entry.Revision+2 || current.Name != "reviewed final edit" || p.connections.mode != "" {
		t.Fatal("explicit edit after reconciliation did not save the verified revision")
	}
}

func TestNativeConnectionsLostCreationReceiptRetryRecoverAndCancel(t *testing.T) {
	for _, action := range []string{"retry", "recover", "cancel"} {
		t.Run(action, func(t *testing.T) {
			s, store := connectionsFixture(t)
			p := NewNativePage(s)
			p.model.Draft = "keep workspace text"
			tester := openConnectionTestPage(t, p, 960, 680)
			startOpenAIConnection(t, tester)
			connectionType(t, tester, "Edit API Key", "dummy-original-creation-key")
			connectionClick(t, tester, "Manage draft models")
			connectionType(t, tester, "Edit 模型 ID", "accurate-created-model")
			tester.Key(0, ui.KeyEnter)
			store.loseReceipt.Store(true)
			connectionClick(t, tester, "Save connection")
			settleConnections(t, p, tester)
			request := p.connections.creationRequest
			stored, err := store.ConnectionsStore.Connections(t.Context())
			if err != nil || len(stored) != 1 || request == "" || !tester.HasText("创建结果尚未确认") || p.connections.draft.APIKey != "dummy-original-creation-key" {
				t.Fatal("lost receipt did not retain one actual entity and its recoverable draft", err)
			}
			for _, label := range []string{"Recover connection creation", "Save connection", "Cancel connection draft"} {
				bounds, ok := tester.Find(label)
				if !ok || bounds.Y < 24 || bounds.Y+bounds.H > 656 {
					t.Fatalf("uncertain creation moved %s outside 960x680 viewport: %+v", label, bounds)
				}
			}
			connectionClick(t, tester, "Back from connection form")
			connectionClick(t, tester, "Back from connection form")
			connectionClick(t, tester, "Add OpenAI connection")
			if p.connections.creationRequest != request {
				t.Fatal("Back regenerated the uncertain creation identity")
			}
			store.loseReceipt.Store(false)
			switch action {
			case "retry":
				connectionClick(t, tester, "Save connection")
			case "recover":
				connectionClick(t, tester, "Recover connection creation")
			case "cancel":
				connectionClick(t, tester, "Cancel connection draft")
				connectionClick(t, tester, "Back to workspace")
				p.openConnections()
			}
			settleConnections(t, p, tester)
			actual, err := store.ConnectionsStore.Connections(t.Context())
			if err != nil || len(actual) != 1 || actual[0].ID != stored[0].ID || actual[0].Revision != 1 || p.connections.mode != "" || p.connections.creationRequest != "" || p.connections.draft.APIKey != "" {
				t.Fatal("explicit recovery/retry/cancel duplicated, edited or lost the committed creation", err)
			}
			if p.model.Draft != "keep workspace text" || p.selected != "" || s.Runtime.HasActive() {
				t.Fatal("creation recovery modified the workspace or executed")
			}
		})
	}
}

// The catalog field sits under 高级设置. A preset's catalog that stayed on the
// preset host after the endpoint moved elsewhere failed validation with no
// visible field to fix, so the form keeps a form-filled catalog on the
// endpoint's origin and never overrides one the user typed.
func TestNativeConnectionsPresetCatalogFollowsEditedEndpoint(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	connectionClick(t, tester, "Connection details")
	connectionType(t, tester, "Edit 完整请求地址", "https://api.deepseek.com/chat/completions")
	if got := p.connections.draft.CatalogURL; got != "https://api.deepseek.com/models" {
		t.Fatal("preset catalog stayed on its own host after the endpoint moved", got)
	}
	connectionClick(t, tester, "Finish connection options")
	connectionType(t, tester, "Edit API Key", "dummy-deepseek-key")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	saved := s.Connections.Snapshot()
	if len(saved) != 1 || saved[0].CatalogURL != "https://api.deepseek.com/models" || store.writes.Load() == 0 {
		t.Fatal("moved preset connection did not save with a same-origin catalog", saved, p.connections.problem)
	}
	connectionClick(t, tester, "Edit connection")
	connectionClick(t, tester, "Connection details")
	connectionType(t, tester, "Edit 模型目录地址（可选，同源）", "https://api.deepseek.com/v1/models")
	connectionClick(t, tester, "Finish connection options")
	connectionType(t, tester, "Edit 完整请求地址", "https://api.deepseek.com/beta/chat/completions")
	if got := p.connections.draft.CatalogURL; got != "https://api.deepseek.com/v1/models" {
		t.Fatal("editing the endpoint replaced a catalog the user typed", got)
	}
}

func TestNativeConnectionsRecoverCreationPreservesLaterFieldsAndSecrets(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	startOpenAIConnection(t, tester)
	connectionType(t, tester, "Edit API Key", "dummy-original-creation-key")
	store.loseReceipt.Store(true)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	request := p.connections.creationRequest
	connectionClick(t, tester, "Connection details")
	connectionType(t, tester, "Edit 连接名称", "later unsaved title")
	connectionClick(t, tester, "Finish connection options")
	connectionType(t, tester, "Edit API Key", "dummy-later-unsaved-key")
	store.loseReceipt.Store(false)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if p.connections.creationRequest != request || !tester.HasText("连接的创建结果有冲突。") {
		t.Fatal("changed request silently created another connection")
	}
	connectionClick(t, tester, "Recover connection creation")
	settleConnections(t, p, tester)
	if p.connections.mode != "form" || p.connections.draft.ID == "" || p.connections.draft.ExpectedRevision != 1 || p.connections.draft.Name != "later unsaved title" || p.connections.draft.APIKey != "dummy-later-unsaved-key" {
		t.Fatal("recovery discarded later fields/secrets or failed to bind the stable created ID")
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	actual := s.Connections.Snapshot()
	if len(actual) != 1 || actual[0].Revision != 2 || actual[0].Name != "later unsaved title" {
		t.Fatal("explicit post-recovery edit duplicated or failed to update the same connection")
	}
	secret, err := store.ConnectionSecrets(t.Context(), actual[0].ID, actual[0].Revision)
	if err != nil || secret.APIKey != "dummy-later-unsaved-key" {
		t.Fatal("post-recovery save lost the explicit replacement key", err)
	}
}

func TestNativeConnectionsRecoverRevisedOrDeletedCreationRequiresReview(t *testing.T) {
	for _, action := range []string{"edit", "delete"} {
		t.Run(action, func(t *testing.T) {
			s, store := connectionsFixture(t)
			p := NewNativePage(s)
			tester := openConnectionTestPage(t, p, 960, 680)
			startOpenAIConnection(t, tester)
			connectionType(t, tester, "Edit API Key", "dummy-uncertain-key")
			store.loseReceipt.Store(true)
			connectionClick(t, tester, "Save connection")
			settleConnections(t, p, tester)
			store.loseReceipt.Store(false)
			other := NewNativePage(s)
			otherUI := openConnectionTestPage(t, other, 960, 680)
			original := s.Connections.Snapshot()[0]
			if action == "edit" {
				connectionClick(t, otherUI, "Edit connection")
				connectionType(t, otherUI, "Edit 连接名称", "other window title")
				connectionClick(t, otherUI, "Save connection")
			} else {
				connectionClick(t, otherUI, "Connection access details")
				connectionClick(t, otherUI, "Delete connection")
				connectionClick(t, otherUI, "Confirm delete connection")
			}
			settleConnections(t, other, otherUI)
			connectionClick(t, tester, "Recover connection creation")
			settleConnections(t, p, tester)
			if p.connections.mode != "form" || p.connections.draft.ID != original.ID || p.connections.draft.ExpectedRevision != 1 || p.connections.draft.APIKey != "dummy-uncertain-key" {
				t.Fatal("recovery lost the original identity or unsaved private draft")
			}
			writes := store.writes.Load()
			connectionClick(t, tester, "Save connection")
			if p.connections.saving || store.writes.Load() != writes {
				t.Fatal("recovery overwrote a later edit or recreated a deleted connection")
			}
			if action == "edit" {
				connectionClick(t, tester, "Reload connection draft")
				settleConnections(t, p, tester)
				if p.connections.draft.ExpectedRevision != 2 || p.connections.draft.Name != "other window title" || p.connections.draft.APIKey != "" {
					t.Fatal("explicit reload did not review the newer committed connection")
				}
			} else if !tester.HasText("被删除") || len(s.Connections.Snapshot()) != 0 {
				t.Fatal("deleted recovery did not explain the preserved tombstone identity")
			}
		})
	}
}

func TestNativeConnectionsCreateStartsEnabledAndEditKeepsSavedFlag(t *testing.T) {
	s, _ := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	if !p.connections.draft.Enabled {
		t.Fatal("a new connection did not start enabled")
	}
	connectionType(t, tester, "Edit API Key", "dummy-key-g1-create")
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "picked-model")
	tester.Key(0, ui.KeyEnter)
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entries := s.Connections.Snapshot()
	if len(entries) != 1 || !entries[0].Enabled || len(s.Connections.Targets()) != 1 {
		t.Fatalf("saving a new connection without touching the checkbox did not make its model selectable: %+v", entries)
	}
	if tester.HasText("还没有启用的模型") || tester.HasText("未设置 OpenAI 的 API Key") {
		t.Fatalf("a usable connection showed a notice: %q", tester.Texts())
	}
	// Editing shows the saved flag, not the create default.
	if _, err := s.Connections.SetEnabled(t.Context(), entries[0].ID, entries[0].Revision, false); err != nil {
		t.Fatal(err)
	}
	p.reloadConnections()
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Edit connection")
	if p.connections.draft.Enabled {
		t.Fatal("editing a disabled connection showed it enabled")
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if entries = s.Connections.Snapshot(); entries[0].Enabled || len(s.Connections.Targets()) != 0 {
		t.Fatal("saving an edit re-enabled a disabled connection")
	}
	if !hasTextContaining(tester, "连接已停用") || hasTextContaining(tester, "工作台才会列出这些模型") {
		t.Fatalf("a disabled connection did not show its compact status: %q", tester.Texts())
	}
	if _, err := s.Connections.SetEnabled(t.Context(), entries[0].ID, entries[0].Revision, true); err != nil {
		t.Fatal(err)
	}
	p.reloadConnections()
	settleConnections(t, p, tester)
	connectionClick(t, tester, "Edit connection")
	if !p.connections.draft.Enabled {
		t.Fatal("editing an enabled connection showed it disabled")
	}
}

func TestNativeConnectionsZeroEnabledModelsExplainsModelSelection(t *testing.T) {
	s, _ := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	startOpenAIConnection(t, tester)
	connectionType(t, tester, "Edit API Key", "dummy-key-g1-zero")
	connectionClick(t, tester, "Manage draft models")
	connectionType(t, tester, "Edit 模型 ID", "picked-model")
	tester.Key(0, ui.KeyEnter)
	connectionClick(t, tester, "Enable model picked-model")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	entries := s.Connections.Snapshot()
	if len(entries) != 1 || !entries[0].Enabled || entries[0].Models[0].Enabled || len(s.Connections.Targets()) != 0 {
		t.Fatalf("fixture: want an enabled connection with no enabled model: %+v", entries)
	}
	if !tester.HasText("还没有启用的模型") || hasTextContaining(tester, "打开下方模型的开关") {
		t.Fatalf("saving with zero enabled models did not show its compact status: %q", tester.Texts())
	}
	saveConnectionsScreenshotPair(t, tester, "g1-03-zero-enabled")
	connectionClick(t, tester, "Enable model picked-model")
	settleConnections(t, p, tester)
	if len(s.Connections.Targets()) != 1 || tester.HasText("还没有启用的模型") {
		t.Fatalf("enabling a model did not clear the notice: %q", tester.Texts())
	}
}

func TestConnectionNoticesExplainUnselectableAndKeylessConnections(t *testing.T) {
	model := func(enabled bool) []hub.ConnectionModel { return []hub.ConnectionModel{{ID: "m", Enabled: enabled}} }
	for _, tc := range []struct {
		name  string
		entry hub.ModelConnection
		want  []string
	}{
		{"usable", hub.ModelConnection{Enabled: true, HasAPIKey: true, Endpoint: "https://api.openai.com/v1/responses", Models: model(true)}, nil},
		{"disabled", hub.ModelConnection{Endpoint: "https://api.example.com/v1", Models: model(true)}, nil},
		{"no models", hub.ModelConnection{Enabled: true, Endpoint: "http://127.0.0.1:11434/v1/chat/completions"}, []string{"还没有添加模型"}},
		{"none enabled", hub.ModelConnection{Enabled: true, Endpoint: "https://api.example.com/v1", Models: model(false)}, []string{"还没有启用的模型"}},
		{"keyless gemini", hub.ModelConnection{Enabled: true, Endpoint: "https://generativelanguage.googleapis.com/v1beta/models/{model}:generateContent", Models: model(true)},
			[]string{"未设置 Google Gemini 的 API Key"}},
		{"keyless anthropic none enabled", hub.ModelConnection{Enabled: true, Endpoint: "https://api.anthropic.com/v1/messages", Models: model(false)},
			[]string{"还没有启用的模型", "未设置 Anthropic 的 API Key"}},
	} {
		got := connectionNotices(tc.entry)
		if len(got) != len(tc.want) {
			t.Fatalf("%s: notices %q, want %q", tc.name, got, tc.want)
		}
		for i := range got {
			if !strings.Contains(got[i], tc.want[i]) {
				t.Fatalf("%s: notice %q, want %q", tc.name, got[i], tc.want[i])
			}
		}
	}
}

func TestNativeConnectionsPresetKeyWordingIsRequiredAndCustomStaysOptional(t *testing.T) {
	s, _ := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	hasExact := func(text string) bool {
		for _, shown := range tester.Texts() {
			if shown == text {
				return true
			}
		}
		return false
	}
	for _, preset := range connectionPresets {
		connectionClick(t, tester, "添加连接")
		connectionClick(t, tester, "Add "+preset.source+" connection")
		if preset.optionalKey {
			if _, placeholder, _ := connectionKeyCopy(p.connections.source, false); placeholder != "服务不需要认证时留空" {
				t.Fatalf("%s: local preset placeholder %q", preset.source, placeholder)
			}
		} else {
			if _, placeholder, _ := connectionKeyCopy(p.connections.source, false); placeholder != "粘贴你的 API Key" {
				t.Fatalf("%s: preset placeholder %q", preset.source, placeholder)
			}
			if !hasExact("API Key") || tester.HasText("API Key（可选）") {
				t.Fatalf("%s: preset key not presented as required: %q", preset.source, tester.Texts())
			}
			requireSettingsHelp(t, tester, "API Key的说明", preset.keyHint)
		}
		if preset.source == "OpenAI" {
			saveConnectionsScreenshotPair(t, tester, "g1-04-preset-key")
		}
		connectionClick(t, tester, "Cancel connection draft")
	}
	for _, source := range []string{"Custom", "Local"} {
		connectionClick(t, tester, "添加连接")
		connectionClick(t, tester, "Add "+source+" connection")
		if _, placeholder, _ := connectionKeyCopy(p.connections.source, true); placeholder != "服务不需要认证时留空" {
			t.Fatalf("%s: optional placeholder %q", source, placeholder)
		}
		if source == "Local" {
			// A local service starts with 无需认证 (design 26): no key field until API Key is chosen.
			if !hasExact("无需认证") || hasExact("API Key（可选）") {
				t.Fatalf("Local: did not start without authentication: %q", tester.Texts())
			}
			connectionClick(t, tester, "Connection auth")
			connectionClick(t, tester, "API Key")
		}
		// "API Key" alone is now only the 认证方式 value; the key field keeps its optional wording.
		if !hasExact("API Key（可选）") || tester.HasText("创建 API Key") {
			t.Fatalf("%s: key wording is not optional: %q", source, tester.Texts())
		}
		connectionClick(t, tester, "Cancel connection draft")
	}
}
