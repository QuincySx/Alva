//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

func TestConnectionModelTestOpensColdPlanForExactSavedModel(t *testing.T) {
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { calls.Add(1) }))
	t.Cleanup(server.Close)
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{DataDirectory: filepath.Join(t.TempDir(), "private"), OpenStores: bootstrap.LocalStores})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	entry := keyedConnection(t, app.Service, "Fixture connection", server.URL, keyAlpha)
	p := NewNativePage(app.Service)
	tester := openConnectionTestPage(t, p, 1440, 960)
	connectionClick(t, tester, "Test model gamma-model")
	tester.Frame()
	targetID := product.DeveloperConnectionTargetID(entry.Target(connectionModelByID(entry, "gamma-model")))
	if p.pane != "developer" || len(p.developer.targets) != 1 || !p.developer.targets[targetID] {
		t.Fatal("model test did not open the exact saved route")
	}
	connectionClick(t, tester, "Preview developer plan")
	plan := p.developer.plan.Reports
	if calls.Load() != 0 || len(plan) != 1 || plan[0].Target.ID != targetID || plan[0].Target.Model != "gamma-model" {
		t.Fatalf("cold model test planned the wrong connection or sent a request: %+v, %d", plan, calls.Load())
	}
	connectionClick(t, tester, "Tool evaluation")
	connectionClick(t, tester, "Preview developer plan")
	plan = p.developer.plan.Reports
	if calls.Load() != 0 || len(plan) != 1 || plan[0].PlannedCalls != 18 || plan[0].Target.ID != targetID {
		t.Fatal("tool plan lost its selected model or omitted reserved continuations", plan)
	}
}

func connectionModelByID(entry hub.ModelConnection, id string) hub.ConnectionModel {
	for _, model := range entry.Models {
		if model.ID == id {
			return model
		}
	}
	return hub.ConnectionModel{}
}

func dialogOpen(tester *ui.Tester, label string) bool {
	_, ok := tester.Find(label)
	return ok
}

func TestConnectionModelSettingsDialogSavesOneModelAndKeepsKeys(t *testing.T) {
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "OpenAI · 主连接", "http://127.0.0.1:1", keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1440, 960)
	writes := store.writes.Load()

	// The row's sliders open the 42 dialog over the manager, not the full-page editor.
	connectionClick(t, tester, "Model settings alpha-model")
	tester.Frame()
	if !dialogOpen(tester, "Model settings dialog") || p.connections.mode != "" {
		t.Fatalf("sliders did not open the model settings dialog: mode=%q %q", p.connections.mode, tester.Texts())
	}
	for _, text := range []string{"模型设置", "alpha-model · OpenAI · 主连接", "模型 ID", "显示名称", "上下文窗口", "启用此模型", "API 协议", "支持的输入", "保存设置"} {
		if !tester.HasText(text) {
			t.Fatalf("model settings dialog lacks %q: %q", text, tester.Texts())
		}
	}
	vision, visionOK := tester.Find("Model image input")
	audio, audioOK := tester.Find("Model audio input")
	video, videoOK := tester.Find("Model video input")
	enabled, enabledOK := tester.Find("Model visibility")
	if !visionOK || !audioOK || !videoOK || !enabledOK || vision.Y != audio.Y || audio.Y != video.Y ||
		vision.X+vision.W > audio.X || audio.X+audio.W > video.X || video.Y+video.H > enabled.Y {
		t.Fatal("model options should be aligned and individually reachable", vision, audio, video, enabled)
	}
	requireSettingsHelp(t, tester, "模型 ID的说明", "已有模型的身份保持不变。")
	saveConnectionsScreenshotPair(t, tester, "fx1-42-model-settings")

	// Cancel writes nothing.
	connectionType(t, tester, "Model display name", "discarded name")
	connectionClick(t, tester, "Cancel model dialog")
	tester.Frame()
	if dialogOpen(tester, "Model settings dialog") || store.writes.Load() != writes || connectionModelByID(s.Connections.Snapshot()[0], "alpha-model").Name != "" {
		t.Fatal("cancel kept the dialog open or wrote the draft")
	}
	// Escape closes without writing either.
	connectionClick(t, tester, "Model settings alpha-model")
	tester.Frame()
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if dialogOpen(tester, "Model settings dialog") || store.writes.Load() != writes {
		t.Fatal("Escape did not close the dialog without writing")
	}

	// Invalid context window stays inline; nothing is written.
	connectionClick(t, tester, "Model settings alpha-model")
	tester.Frame()
	connectionType(t, tester, "Model context window", "12")
	connectionClick(t, tester, "Save model settings")
	tester.Frame()
	if !hasTextContaining(tester, "1024") || store.writes.Load() != writes || !dialogOpen(tester, "Model settings dialog") {
		t.Fatalf("out-of-range context window was not rejected inline: %q", tester.Texts())
	}
	saveConnectionsScreenshot(t, tester, "fx1-42-model-settings-invalid-light.png")

	connectionType(t, tester, "Model display name", "GPT")
	connectionType(t, tester, "Model context window", "128000")
	connectionClick(t, tester, "Model image input")
	connectionClick(t, tester, "Model audio input")
	connectionClick(t, tester, "Model visibility")
	connectionClick(t, tester, "Save model settings")
	settleConnections(t, p, tester)
	now := s.Connections.Snapshot()[0]
	got := connectionModelByID(now, "alpha-model")
	if got.Name != "GPT" || got.ContextWindow != 128000 || !got.ImageCapable || !got.AudioCapable || got.VideoCapable || got.Enabled {
		t.Fatalf("model settings were not saved: %+v", got)
	}
	if now.Revision != entry.Revision+1 || connectionModelByID(now, "beta-model") != connectionModelByID(entry, "beta-model") ||
		connectionModelByID(now, "gamma-model") != connectionModelByID(entry, "gamma-model") || len(now.Models) != 3 {
		t.Fatalf("save touched other models or skipped the revision: %+v", now)
	}
	if fmt.Sprint(storedKeys(t, store, now)) != fmt.Sprint([]string{keyAlpha, keyBravo}) || now.Auth != "api_key" || now.Name != entry.Name {
		t.Fatalf("model save touched the keys or connection fields: %+v", now)
	}
	if dialogOpen(tester, "Model settings dialog") || !tester.HasText("GPT") || !tester.HasText("已启用 1 / 3") {
		t.Fatalf("saved dialog did not close and refresh the list: %q", tester.Texts())
	}
	for _, text := range tester.Texts() {
		if strings.Contains(text, "dummy-key") {
			t.Fatal("manager exposed a key")
		}
	}
}

func TestConnectionModelAddDialogValidatesAndAppends(t *testing.T) {
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "OpenAI · 主连接", "http://127.0.0.1:1", keyAlpha)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1440, 960)
	writes := store.writes.Load()

	connectionClick(t, tester, "Add model manually")
	tester.Frame()
	if !dialogOpen(tester, "Add model dialog") || p.connections.mode != "" {
		t.Fatalf("添加模型 did not open the manual-add dialog: %q", tester.Texts())
	}
	if tester.HasText("支持的输入") {
		t.Fatal("advanced fields should start collapsed")
	}
	for _, text := range []string{"手动添加模型", "添加到 OpenAI · 主连接", "模型 ID", "高级设置", "添加到连接"} {
		if !tester.HasText(text) {
			t.Fatalf("manual-add dialog lacks %q: %q", text, tester.Texts())
		}
	}
	saveConnectionsScreenshotPair(t, tester, "fx1-43-add-model")

	for _, tc := range []struct{ id, want string }{
		{"", "请填写准确的模型 ID。"},
		{"alpha-model", "此连接已有模型「alpha-model」。"},
		{" padded-model", "模型 ID 前后不能有空格；请按模型服务要求准确填写。"},
	} {
		connectionType(t, tester, "Model ID", tc.id)
		connectionClick(t, tester, "Add model to connection")
		tester.Frame()
		if !tester.HasText(tc.want) || store.writes.Load() != writes || !dialogOpen(tester, "Add model dialog") {
			t.Fatalf("model ID %q: want inline %q, got %q", tc.id, tc.want, tester.Texts())
		}
		if tc.id == "alpha-model" {
			saveConnectionsScreenshot(t, tester, "fx1-43-add-model-duplicate-light.png")
		}
	}
	connectionType(t, tester, "Model ID", "Exact/Model-ID.v2")
	connectionType(t, tester, "Model display name", "我的模型")
	connectionClick(t, tester, "Advanced model settings")
	if !tester.HasText("支持的输入") {
		t.Fatal("missing advanced settings")
	}
	connectionType(t, tester, "Model context window", "200,000")
	connectionClick(t, tester, "Model image input")
	connectionClick(t, tester, "Add model to connection")
	settleConnections(t, p, tester)
	now := s.Connections.Snapshot()[0]
	if len(now.Models) != 4 || now.Revision != entry.Revision+1 {
		t.Fatalf("manual model was not appended in one revision: %+v", now)
	}
	added := now.Models[3]
	if added != (hub.ConnectionModel{ID: "Exact/Model-ID.v2", Name: "我的模型", Enabled: true, ImageCapable: true, ContextWindow: 200000}) {
		t.Fatalf("added model: %+v", added)
	}
	for i := range entry.Models {
		if now.Models[i] != entry.Models[i] {
			t.Fatalf("manual add changed an existing model: %+v", now.Models[i])
		}
	}
	if fmt.Sprint(storedKeys(t, store, now)) != fmt.Sprint([]string{keyAlpha}) || dialogOpen(tester, "Add model dialog") {
		t.Fatal("manual add touched keys or left the dialog open")
	}
	if _, ok := tester.Find("Enable model Exact/Model-ID.v2"); !ok {
		t.Fatal("added model is not listed")
	}
}

func TestConnectionModelDialogConflictKeepsDraftReloadsAndGuardsClose(t *testing.T) {
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "Shared", "http://127.0.0.1:1", keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	connectionClick(t, tester, "Model settings alpha-model")
	tester.Frame()
	connectionType(t, tester, "Model display name", "Mine")
	// Another window saves the same connection first.
	if _, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{ID: entry.ID, ExpectedRevision: entry.Revision, Name: "Shared renamed",
		Protocol: entry.Protocol, Endpoint: entry.Endpoint, CatalogURL: entry.CatalogURL, Auth: entry.Auth, Enabled: true, Models: entry.Models}); err != nil {
		t.Fatal(err)
	}
	connectionClick(t, tester, "Save model settings")
	settleConnections(t, p, tester)
	d := &p.connections.modelDialog
	if !dialogOpen(tester, "Model settings dialog") || d.name != "Mine" || !d.conflict || !hasTextContaining(tester, "其他窗口") {
		t.Fatalf("conflict lost the draft or closed the dialog: %+v %q", d, tester.Texts())
	}
	if connectionModelByID(s.Connections.Snapshot()[0], "alpha-model").Name != "" {
		t.Fatal("conflicting save overwrote the newer revision")
	}
	saveConnectionsScreenshot(t, tester, "fx1-42-conflict-light.png")
	connectionClick(t, tester, "Reload model dialog")
	waitWorkspace(t, p, tester, func() bool { return !p.connections.modelDialog.reloadInProgress })
	tester.Frame()
	if d.conflict || d.base.Revision != entry.Revision+1 || d.name != "" || d.base.Name != "Shared renamed" {
		t.Fatalf("explicit reload did not rebase on the current revision: %+v", d)
	}
	connectionType(t, tester, "Model display name", "Mine")
	connectionClick(t, tester, "Save model settings")
	settleConnections(t, p, tester)
	now := s.Connections.Snapshot()[0]
	if connectionModelByID(now, "alpha-model").Name != "Mine" || now.Name != "Shared renamed" || now.Revision != entry.Revision+2 ||
		fmt.Sprint(storedKeys(t, store, now)) != fmt.Sprint([]string{keyAlpha, keyBravo}) {
		t.Fatalf("save after reload: %+v", now)
	}

	// A save in flight keeps the dialog and blocks the window close.
	connectionClick(t, tester, "Model settings gamma-model")
	tester.Frame()
	connectionType(t, tester, "Model display name", "Gamma")
	store.entered, store.release = make(chan struct{}, 1), make(chan struct{})
	connectionClick(t, tester, "Save model settings")
	select {
	case <-store.entered:
	case <-time.After(time.Second):
		t.Fatal("save did not reach storage")
	}
	tester.Key(0, ui.KeyEscape)
	tester.ClickAt(8, 80)
	if !dialogOpen(tester, "Model settings dialog") || p.connections.modelDialog.name != "Gamma" {
		t.Fatal("Escape or the scrim dismissed a pending save")
	}
	event := new(mygo.CloseEvent)
	p.closeConnectionModelDialog()
	if !p.guardConnectionsClose(event) || !event.DefaultPrevented() || !p.connections.modelDialog.open {
		t.Fatal("a pending model save could be closed")
	}
	close(store.release)
	settleConnections(t, p, tester)
	store.entered, store.release = nil, nil
	if p.connections.modelDialog.open || p.guardConnectionsClose(new(mygo.CloseEvent)) || connectionModelByID(s.Connections.Snapshot()[0], "gamma-model").Name != "Gamma" {
		t.Fatal("save completion did not close the dialog and release the guard")
	}
}

func TestNativeConnectionsAuthChoiceMapsToNoneOrAPIKey(t *testing.T) {
	s, store := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1440, 960)

	// Official presets keep API Key: no 认证方式 even with the details open.
	startOpenAIConnection(t, tester)
	connectionClick(t, tester, "Connection details")
	if _, ok := tester.Find("Connection auth"); ok || tester.HasText("认证方式") {
		t.Fatal("a preset offered an authentication choice")
	}
	connectionClick(t, tester, "Cancel connection draft")

	// Custom starts with API Key; 无需认证 hides the key and saves Auth none.
	connectionClick(t, tester, "添加连接")
	connectionClick(t, tester, "Add Custom connection")
	if !tester.HasText("认证方式") || p.connections.draft.Auth != "api_key" {
		t.Fatalf("custom form lacks 认证方式 or does not start with API Key: %q", tester.Texts())
	}
	saveConnectionsScreenshotPair(t, tester, "fx1-26-custom-auth")
	connectionType(t, tester, "Edit 连接名称", "Open relay")
	connectionType(t, tester, "Edit 完整请求地址", "http://127.0.0.1:1/v1/chat/completions")
	connectionType(t, tester, "Edit API Key", "dummy-key-typed-then-dropped")
	connectionClick(t, tester, "Connection auth")
	connectionClick(t, tester, "无需认证")
	if _, ok := tester.Find("Edit API Key"); ok || !tester.HasText("无需认证") || tester.HasText("无需认证：请求不附带 API Key。") {
		t.Fatalf("无需认证 kept the key field: %q", tester.Texts())
	}
	if update, ok := p.connectionDraftSnapshot(); !ok || update.Auth != "none" || update.APIKey != "" || update.ReplaceKeys {
		t.Fatalf("无需认证 snapshot: %+v", update)
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	open := s.Connections.Snapshot()[0]
	if open.Auth != "none" || open.HasAPIKey || len(storedKeys(t, store, open)) != 0 {
		t.Fatalf("无需认证 saved a key: %+v", open)
	}

	// Editing a keyed connection reads back API Key; 无需认证 warns, Cancel keeps keys,
	// switching back keeps them, and an explicit 无需认证 save removes them.
	keyed := keyedConnection(t, s, "OpenAI · 主连接", "http://127.0.0.1:2", keyAlpha, keyBravo)
	p.observeConnections()
	tester.Frame()
	openEdit(t, p, tester, "OpenAI · 主连接")
	if p.connections.connectionNoAuth() || !tester.HasText("认证方式") {
		t.Fatal("a keyed connection did not read back as API Key")
	}
	connectionClick(t, tester, "Connection auth")
	connectionClick(t, tester, "无需认证")
	if !tester.HasText("保存后会移除此连接已保存的 2 个密钥。") {
		t.Fatalf("无需认证 did not warn about the saved keys: %q", tester.Texts())
	}
	saveConnectionsScreenshotPair(t, tester, "fx1-45-edit-auth-none")
	connectionClick(t, tester, "Cancel connection draft")
	if now, _ := s.Connections.Connection(keyed.ID); now.Revision != keyed.Revision || len(storedKeys(t, store, now)) != 2 {
		t.Fatal("cancel changed the keyed connection")
	}
	openEdit(t, p, tester, "OpenAI · 主连接")
	connectionClick(t, tester, "Connection auth")
	connectionClick(t, tester, "无需认证")
	connectionClick(t, tester, "Connection auth")
	connectionClick(t, tester, "API Key")
	if update, ok := p.connectionDraftSnapshot(); !ok || update.Auth != "api_key" || update.ReplaceKeys || update.APIKey != "" {
		t.Fatalf("switching back to API Key did not leave the saved keys alone: %+v", update)
	}
	saveConnectionsScreenshotPair(t, tester, "fx1-45-edit-auth")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	now, _ := s.Connections.Connection(keyed.ID)
	if now.Auth != "api_key" || fmt.Sprint(storedKeys(t, store, now)) != fmt.Sprint([]string{keyAlpha, keyBravo}) {
		t.Fatalf("API Key save changed the keys: %+v", now)
	}
	openEdit(t, p, tester, "OpenAI · 主连接")
	connectionClick(t, tester, "Connection auth")
	connectionClick(t, tester, "无需认证")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	now, _ = s.Connections.Connection(keyed.ID)
	if now.Auth != "none" || now.HasAPIKey || len(storedKeys(t, store, now)) != 0 {
		t.Fatalf("explicit 无需认证 did not remove the saved keys: %+v", now)
	}
}

func TestNativeConnectionsModelDialogPerModelProtocolOverride(t *testing.T) {
	s, _ := connectionsFixture(t)
	saved, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
		Name:       "OpenRouter",
		Protocol:   "openai_chat",
		Endpoint:   "https://openrouter.ai/api/v1",
		CatalogURL: "https://openrouter.ai/api/v1/models",
		Auth:       "none",
		Enabled:    true,
		Models: []hub.ConnectionModel{
			{ID: "anthropic/claude-sonnet-4", Name: "Claude Sonnet 4", Enabled: true},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1440, 960)
	connectionClick(t, tester, "Model settings anthropic/claude-sonnet-4")
	if !dialogOpen(tester, "Model settings dialog") {
		t.Fatal("model settings dialog did not open")
	}
	// Select Anthropic Messages override and save.
	connectionClick(t, tester, "Model API protocol")
	connectionClick(t, tester, "Anthropic Messages")
	connectionClick(t, tester, "Save model settings")
	settleConnections(t, p, tester)

	updated, ok := s.Connections.Connection(saved.ID)
	if !ok {
		t.Fatal("connection disappeared after model settings save")
	}
	m := connectionModelByID(updated, "anthropic/claude-sonnet-4")
	if m.Protocol != "anthropic" {
		t.Fatalf("saved model protocol = %q, want anthropic", m.Protocol)
	}
	if proto, ep := updated.ResolveModelEndpoint(m); proto != "anthropic" || ep != "https://openrouter.ai/api/v1/messages" {
		t.Fatalf("resolved route after override = (%q, %q), want (anthropic, https://openrouter.ai/api/v1/messages)", proto, ep)
	}
	if !tester.HasText("Anthropic") {
		t.Fatalf("manager row did not show protocol override badge: %q", tester.Texts())
	}
}

func TestConnectionModelAddOnlyID(t *testing.T) {
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "API", "http://127.0.0.1:1", keyAlpha)
	p := NewNativePage(s)
	v := openConnectionTestPage(t, p, 960, 680)
	connectionClick(t, v, "Add model manually")
	connectionType(t, v, "Model ID", "codex-example")
	saveConnectionsScreenshot(t, v, "add-id.png")
	connectionClick(t, v, "Add model to connection")
	settleConnections(t, p, v)
	got := s.Connections.Snapshot()[0]
	if len(got.Models) != len(entry.Models)+1 || got.Revision != entry.Revision+1 || fmt.Sprint(storedKeys(t, store, got)) != fmt.Sprint([]string{keyAlpha}) {
		t.Fatal("expected a single append without credential changes")
	}
	added := got.Models[len(entry.Models)]
	if added != (hub.ConnectionModel{ID: "codex-example", Enabled: true}) || hub.IsLocalEngineTarget(got.Target(added)) {
		t.Fatal(added)
	}
}
