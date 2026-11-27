// INPUT: Real native connection pages over a durable SQLite store and loopback catalog servers.
// OUTPUT: Multi-key edit/ReplaceKeys, per-key test bar, stale last-test, manager access disclosure and searchable model-list regressions.
// POS: [L7 Hub UI testing] Loopback only; key values are dummy strings and never appear in rendered text.
//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

const (
	keyAlpha = "dummy-key-alpha-1111"
	keyBravo = "dummy-key-bravo-2222"
	keyCarol = "dummy-key-carol-3333"
	keyShort = "short-key"
)

func saveConnectionsScreenshot(t *testing.T, tester *ui.Tester, name string) {
	t.Helper()
	dir := os.Getenv("ALVA_CONNECTIONS_SCREENSHOT_DIR")
	if dir == "" {
		return
	}
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	f, err := os.Create(filepath.Join(dir, name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if err := png.Encode(f, tester.Image()); err != nil {
		t.Fatal(err)
	}
}

// saveConnectionsScreenshotPair renders the current frame in light and dark,
// then returns the tester to light.
func saveConnectionsScreenshotPair(t *testing.T, tester *ui.Tester, base string) {
	t.Helper()
	if os.Getenv("ALVA_CONNECTIONS_SCREENSHOT_DIR") == "" {
		return
	}
	for _, dark := range []bool{false, true} {
		suffix := "light"
		if dark {
			suffix = "dark"
		}
		tester.SetDark(dark)
		tester.Frame()
		saveConnectionsScreenshot(t, tester, base+"-"+suffix+".png")
	}
	tester.SetDark(false)
	tester.Frame()
}

func keyedConnection(t *testing.T, s *product.HubService, name, endpoint string, keys ...string) hub.ModelConnection {
	t.Helper()
	edits := make([]hub.ConnectionKeyEdit, len(keys))
	for i, key := range keys {
		edits[i] = hub.ConnectionKeyEdit{Keep: -1, Value: key}
	}
	entry, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: name, Protocol: "openai_chat", Endpoint: endpoint + "/chat/completions",
		CatalogURL: endpoint + "/models", Auth: "api_key", Enabled: true, ReplaceKeys: true, Keys: edits,
		Models: []hub.ConnectionModel{{ID: "alpha-model", Enabled: true}, {ID: "beta-model", Name: "Beta", Enabled: false}, {ID: "gamma-model", Enabled: true, ImageCapable: true}}})
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func storedKeys(t *testing.T, store *connectionFaultStore, entry hub.ModelConnection) []string {
	t.Helper()
	secret, err := store.ConnectionSecrets(t.Context(), entry.ID, entry.Revision)
	if err != nil {
		t.Fatal(err)
	}
	return secret.Keys()
}

func openEdit(t *testing.T, p *NativePage, tester *ui.Tester, name string) {
	t.Helper()
	connectionClick(t, tester, "Connection "+name)
	connectionClick(t, tester, "Edit connection")
}

func TestNativeConnectionsKeyListEditBuildsReplaceKeys(t *testing.T) {
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "Multi", "http://127.0.0.1:1", keyAlpha, keyShort, keyCarol)
	if fmt.Sprint(entry.KeyHints) != "[1111  3333]" {
		t.Fatalf("hints: %q", entry.KeyHints)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	// Manager: hints and the unnamed-short-key fallback, never key text.
	connectionClick(t, tester, "Connection access details")
	if !tester.HasText("主密钥 …1111 · 备用 2 个") {
		t.Fatalf("manager access summary missing: %v", tester.Texts())
	}
	openEdit(t, p, tester, "Multi")
	for _, want := range []string{"…1111", "密钥 2", "…3333", "使用中", "备用 1", "备用 2", "添加备用密钥", "保存修改", "编辑连接"} {
		if !tester.HasText(want) {
			t.Fatalf("edit form lacks %q: %v", want, tester.Texts())
		}
	}
	for _, text := range tester.Texts() {
		if strings.Contains(text, "dummy-key") || strings.Contains(text, keyShort) {
			t.Fatal("key text rendered")
		}
	}
	// Untouched list: no ReplaceKeys at all.
	update, ok := p.connectionDraftSnapshot()
	if !ok || update.ReplaceKeys || update.Keys != nil || update.APIKey != "" || update.ClearAPIKey {
		t.Fatalf("unchanged list produced a key edit: %+v", update)
	}
	// Replace the second slot.
	connectionClick(t, tester, "Replace key 2")
	connectionType(t, tester, "Replacement for key 2", keyBravo)
	update, _ = p.connectionDraftSnapshot()
	if !update.ReplaceKeys || fmt.Sprint(update.Keys) != fmt.Sprint([]hub.ConnectionKeyEdit{{Keep: 0}, {Keep: -1, Value: keyBravo}, {Keep: 2}}) || update.Auth != "api_key" {
		t.Fatalf("replace slot: %+v", update.Keys)
	}
	if update.Keys[1].Value != keyBravo || update.Keys[0].Keep != 0 || update.Keys[2].Keep != 2 {
		t.Fatalf("replace slot edits: %+v", update.Keys)
	}
	// Delete the first key, add a backup.
	connectionClick(t, tester, "Delete key 1")
	connectionClick(t, tester, "Add backup key")
	connectionType(t, tester, "Backup key 1", keyAlpha)
	update, _ = p.connectionDraftSnapshot()
	want := []hub.ConnectionKeyEdit{{Keep: -1, Value: keyBravo}, {Keep: 2}, {Keep: -1, Value: keyAlpha}}
	if !update.ReplaceKeys || len(update.Keys) != 3 {
		t.Fatalf("delete+add: %+v", update)
	}
	for i := range want {
		if update.Keys[i] != want[i] {
			t.Fatalf("slot %d = %+v, want %+v", i, update.Keys[i], want[i])
		}
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	saved := s.Connections.Snapshot()[0]
	if got := storedKeys(t, store, saved); fmt.Sprint(got) != fmt.Sprint([]string{keyBravo, keyCarol, keyAlpha}) || fmt.Sprint(saved.KeyHints) != "[2222 3333 1111]" {
		t.Fatalf("stored order wrong: %v %q", got, saved.KeyHints)
	}
	// Replacing slot 0 of an edited list keeps the others.
	openEdit(t, p, tester, "Multi")
	if _, found := tester.Find("Edit API Key"); found {
		t.Fatal("separate key input shown beside saved key rows")
	}
	connectionClick(t, tester, "Replace key 1")
	connectionType(t, tester, "Replacement for key 1", keyShort)
	update, _ = p.connectionDraftSnapshot()
	if !update.ReplaceKeys || update.Keys[0] != (hub.ConnectionKeyEdit{Keep: -1, Value: keyShort}) || update.Keys[1] != (hub.ConnectionKeyEdit{Keep: 1}) || update.Keys[2] != (hub.ConnectionKeyEdit{Keep: 2}) {
		t.Fatalf("replacing slot 0 must keep its position: %+v", update.Keys)
	}
	// An empty replacement input still preserves the saved key.
	connectionType(t, tester, "Replacement for key 1", "")
	if update, _ = p.connectionDraftSnapshot(); update.ReplaceKeys || update.Keys != nil {
		t.Fatalf("empty replacement changed keys: %+v", update)
	}
	// Deleting everything clears keys.
	connectionClick(t, tester, "Cancel connection draft")
	openEdit(t, p, tester, "Multi")
	for range 3 {
		connectionClick(t, tester, "Delete key 1")
	}
	update, _ = p.connectionDraftSnapshot()
	if !update.ReplaceKeys || len(update.Keys) != 0 || update.Auth != "none" {
		t.Fatalf("delete all: %+v", update)
	}
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if now := s.Connections.Snapshot()[0]; now.HasAPIKey || len(now.KeyHints) != 0 {
		t.Fatalf("keys not cleared: %+v", now)
	}
}

func TestNativeConnectionsBackupKeyLimit(t *testing.T) {
	s, _ := connectionsFixture(t)
	keys := make([]string, hub.MaxConnectionKeys-1)
	for i := range keys {
		keys[i] = fmt.Sprintf("dummy-key-limit-%04d", i)
	}
	keyedConnection(t, s, "Limit", "http://127.0.0.1:1", keys...)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	openEdit(t, p, tester, "Limit")
	connectionClick(t, tester, "Add backup key")
	connectionClick(t, tester, "Add backup key")
	if p.connectionKeyCount() != hub.MaxConnectionKeys {
		t.Fatalf("key rows = %d", p.connectionKeyCount())
	}
}

// catalogByKey answers the model catalog 200 only for the listed bearer tokens.
func catalogByKey(good ...string) *httptest.Server {
	return httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		for _, key := range good {
			if r.Header.Get("Authorization") == "Bearer "+key {
				fmt.Fprint(w, `{"data":[{"id":"alpha-model"},{"id":"beta-model"}]}`)
				return
			}
		}
		w.WriteHeader(http.StatusUnauthorized)
	}))
}

func TestNativeConnectionsModelListCheckReportsSingleKeyAndEmptyList(t *testing.T) {
	var empty atomic.Bool
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/models" || r.Header.Get("Authorization") != "Bearer "+keyAlpha {
			t.Error("model list check did not target the configured GET and key")
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if empty.Load() {
			fmt.Fprint(w, `{"data":[]}`)
			return
		}
		fmt.Fprint(w, `{"data":[{"id":"alpha-model"}]}`)
	}))
	t.Cleanup(server.Close)
	s, _ := connectionsFixture(t)
	keyedConnection(t, s, "Single key", server.URL, keyAlpha)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	openEdit(t, p, tester, "Single key")
	if !tester.HasText("这一步向服务商请求可用模型列表。") {
		t.Fatal("unchecked form did not explain what the action requests")
	}
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	if !tester.HasText("已收到模型列表（1 个模型）") || !hasTextContaining(tester, "· 耗时 ") ||
		tester.HasText("这一步向服务商请求可用模型列表。") ||
		hasTextContaining(tester, "1 个密钥") || tester.HasText(keyAlpha) {
		t.Fatalf("single-key check should report the list response without procedural counts or credentials: %v", tester.Texts())
	}
	empty.Store(true)
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	if !tester.HasText("服务商返回了空的模型列表") || tester.HasText("未能读取模型列表") || len(p.connections.draft.Models) != 3 {
		t.Fatalf("an empty list is a response and should keep the saved model draft: %v", tester.Texts())
	}
	connectionClick(t, tester, "Cancel connection draft")
	connectionClick(t, tester, "Connection access details")
	if !hasTextContaining(tester, "服务商返回了空的模型列表") {
		t.Fatalf("manager did not show the recorded empty list: %v", tester.Texts())
	}
}

func TestNativeConnectionsTestBarShowsPerKeyResultsAndStaleLastTest(t *testing.T) {
	server := catalogByKey(keyAlpha)
	defer server.Close()
	s, _ := connectionsFixture(t)
	keyedConnection(t, s, "Tested", server.URL, keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	openEdit(t, p, tester, "Tested")
	if tester.HasText("重新检查") || !tester.HasText("检查模型列表") {
		t.Fatal("no record yet must offer 检查模型列表")
	}
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	tester.Frame()
	v := &p.connections
	if v.testState != "ready" || !v.testHas || len(v.testResult.Keys) != 2 || !v.testResult.Keys[0].OK || v.testResult.Keys[1].OK {
		t.Fatalf("partial failure: state=%q result=%+v", v.testState, v.testResult)
	}
	for _, want := range []string{"1 / 2 个密钥收到了模型列表", "…1111 ", " ms · …2222 失败", "重新检查"} {
		if !hasTextContaining(tester, want) {
			t.Fatalf("test bar lacks %q: %v", want, tester.Texts())
		}
	}
	// The unchanged saved connection persisted it: reopening shows the last test.
	connectionClick(t, tester, "Cancel connection draft")
	if !hasTextContaining(tester, "1 / 2 个密钥收到了模型列表") || slices.Contains(tester.Texts(), "Connection access") {
		t.Fatal("collapsed manager does not surface an actual partial directory failure", tester.Texts())
	}
	openEdit(t, p, tester, "Tested")
	if !hasTextPrefix(tester, "上次检查：1 / 2 个密钥收到了模型列表") || !hasTextContaining(tester, " ms · …2222 失败") {
		t.Fatalf("last test not shown: %v", tester.Texts())
	}
	connectionType(t, tester, "Edit 完整请求地址", "http://127.0.0.1:1/v1/chat/completions")
	if !tester.HasText("连接草稿已修改，请重新检查模型列表") || hasTextPrefix(tester, "上次检查：") {
		t.Fatal("saved directory test was attributed to unsaved settings", tester.Texts())
	}
	connectionClick(t, tester, "Cancel connection draft")
	openEdit(t, p, tester, "Tested")
	// Any saved change moves the revision: the record is stale, not valid.
	connectionType(t, tester, "Edit 连接名称", "Tested renamed")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	if tester.HasText("1 / 2 个密钥收到了模型列表") || tester.HasText("配置已修改，请重新检查模型列表") {
		t.Fatal("collapsed manager presents a stale test as a current result", tester.Texts())
	}
	connectionClick(t, tester, "Connection access details")
	if !tester.HasText("配置已修改，请重新检查模型列表") {
		t.Fatal("expanded manager lost the stale-test explanation", tester.Texts())
	}
	openEdit(t, p, tester, "Tested renamed")
	if !tester.HasText("配置已修改，请重新检查模型列表") || hasTextPrefix(tester, "上次检查：") {
		t.Fatalf("stale record not flagged: %v", tester.Texts())
	}
}

func TestNativeConnectionsTestBarKeepsPerKeyResultsWhenEveryKeyFails(t *testing.T) {
	server := catalogByKey() // every key is refused
	defer server.Close()
	s, _ := connectionsFixture(t)
	keyedConnection(t, s, "Refused", server.URL, keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	openEdit(t, p, tester, "Refused")
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	tester.Frame()
	v := &p.connections
	if v.testState != "error" || !v.testHas || len(v.testResult.Keys) != 2 || v.testResult.Keys[0].OK || v.testResult.Keys[1].OK {
		t.Fatalf("all failed: state=%q result=%+v", v.testState, v.testResult)
	}
	if !hasTextPrefix(tester, "所有密钥都未能读取模型列表") || !hasTextContaining(tester, "…1111 失败") || !hasTextContaining(tester, " · …2222 失败") {
		t.Fatalf("per-key failures hidden by the call error: %v", tester.Texts())
	}
}

func hasTextContaining(tester *ui.Tester, part string) bool {
	for _, text := range tester.Texts() {
		if strings.Contains(text, part) {
			return true
		}
	}
	return false
}

func hasTextPrefix(tester *ui.Tester, prefix string) bool {
	for _, text := range tester.Texts() {
		if strings.HasPrefix(text, prefix) {
			return true
		}
	}
	return false
}

func TestNativeConnectionsModelListFilterSearchAndToggle(t *testing.T) {
	models := []hub.ConnectionModel{{ID: "a", Enabled: true}, {ID: "b", Name: "Bee"}, {ID: "c", Enabled: true}}
	if all := filterConnectionModels(models, "全部", ""); !slices.Equal(all, models) {
		t.Fatal("unfiltered list changed the saved order")
	}
	if only := filterConnectionModels(models, "未启用", ""); len(only) != 1 || only[0].ID != "b" {
		t.Fatal("filter 未启用")
	}
	if only := filterConnectionModels(models, "全部", "BEE"); len(only) != 1 || only[0].ID != "b" {
		t.Fatal("search matches name case-insensitively")
	}
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "Grouped", "http://127.0.0.1:1", keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	for _, want := range []string{"已启用 2 / 3", "视觉", "连接已启用", "Beta"} {
		if !tester.HasText(want) {
			t.Fatalf("manager lacks %q: %v", want, tester.Texts())
		}
	}
	if tester.HasText("已连接") {
		t.Fatal("the saved enabled flag is not a connection test result")
	}
	detail, detailOK := tester.Find("Connection models")
	filter, filterOK := tester.Find("Model filter")
	search, searchOK := tester.Find("Search connection models")
	if !detailOK || !filterOK || !searchOK || search.W < 100 || search.X < filter.X+filter.W || search.X+search.W > detail.X+detail.W {
		t.Fatalf("model search overflowed the compact detail toolbar: detail=%+v filter=%+v search=%+v", detail, filter, search)
	}
	if _, ok := tester.Find("Enable model alpha-model"); !ok {
		t.Fatal("model row missing")
	}
	row, rowOK := tester.Find("Connection model alpha-model")
	switchBox, switchOK := tester.Find("Enable model alpha-model")
	if !rowOK || !switchOK {
		t.Fatal("model hover fixture lost the row or switch")
	}
	x, y := int(row.X+4), int(row.Y+row.H/2)
	idle := tester.Image().RGBAAt(x, y)
	tester.Move(switchBox.X+switchBox.W/2, switchBox.Y+switchBox.H/2)
	if tester.Image().RGBAAt(x, y) == idle {
		t.Fatal("hovering the trailing switch did not highlight the full model row")
	}
	connectionClick(t, tester, "Model filter 未启用")
	if _, ok := tester.Find("Enable model alpha-model"); ok {
		t.Fatal("filter 未启用 kept an enabled model")
	}
	if _, ok := tester.Find("Enable model beta-model"); !ok {
		t.Fatal("filter 未启用 dropped a disabled model")
	}
	connectionClick(t, tester, "Model filter 全部")
	for _, name := range []string{"Model group 已启用", "Model group 未启用"} {
		if _, present := tester.Find(name); present {
			t.Fatal("model states remain duplicated as groups")
		}
	}
	alpha, _ := tester.Find("Connection model alpha-model")
	beta, _ := tester.Find("Connection model beta-model")
	gamma, _ := tester.Find("Connection model gamma-model")
	if !(alpha.Y < beta.Y && beta.Y < gamma.Y) {
		t.Fatal("shown list changed saved order", alpha, beta, gamma)
	}
	connectionType(t, tester, "Search connection models", "gamma")
	if _, ok := tester.Find("Enable model alpha-model"); ok {
		t.Fatal("search kept a non-matching model")
	}
	connectionClick(t, tester, "Model filter 未启用")
	if !tester.HasText("没有匹配的模型") {
		t.Fatal("combined search and state filter lost the empty result")
	}
	connectionClick(t, tester, "Model filter 全部")
	connectionType(t, tester, "Search connection models", "")
	// The switch persists through the ordinary save and leaves keys alone.
	connectionClick(t, tester, "Enable model beta-model")
	settleConnections(t, p, tester)
	now := s.Connections.Snapshot()[0]
	if !now.Models[1].Enabled || now.Revision != entry.Revision+1 || fmt.Sprint(storedKeys(t, store, now)) != fmt.Sprint([]string{keyAlpha, keyBravo}) {
		t.Fatalf("model switch: %+v", now)
	}
	if !tester.HasText("已启用 3 / 3") {
		t.Fatal("count did not follow the switch")
	}
}

func TestNativeConnectionsModelListShowsIDsWhenTheyDisambiguate(t *testing.T) {
	s, _ := connectionsFixture(t)
	_, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
		Name: "Team API", Protocol: "openai_chat", Auth: "none", Endpoint: "http://127.0.0.1:1/v1/chat/completions", Enabled: true,
		Models: []hub.ConnectionModel{
			{ID: "gpt-4o", Name: "GPT-4o", Enabled: true, ImageCapable: true},
			{ID: "gpt-4.1-mini", Name: "GPT‑4.1 mini", Enabled: true},
			{ID: "draft-reasoner-v2", Name: "Review assistant", Enabled: true},
			{ID: "qwen-2", Name: "Qwen 2", Enabled: true},
			{ID: "qwen-2-preview", Name: "Qwen-2"},
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	for _, id := range []string{"gpt-4o", "gpt-4.1-mini"} {
		if _, present := tester.Find(id); present {
			t.Fatalf("model ID redundantly repeats the display name: %s", id)
		}
	}
	for _, text := range []string{"GPT-4o", "GPT‑4.1 mini", "draft-reasoner-v2", "qwen-2", "qwen-2-preview", "视觉"} {
		if _, present := tester.Find(text); !present {
			t.Fatalf("model list lost distinguishing information %q: %v", text, tester.Texts())
		}
	}
	connectionClick(t, tester, "Model filter 已启用")
	if _, present := tester.Find("qwen-2"); !present {
		t.Fatal("filtering hid an ID that distinguishes the model in the catalog")
	}
	connectionType(t, tester, "Search connection models", "gpt-4o")
	name, present := tester.Find("GPT-4o")
	if !present {
		t.Fatal("an ID hidden from the row is no longer searchable")
	}
	tester.Move(name.X+name.W/2, name.Y+name.H/2)
	tester.Advance(time.Second)
	if !tester.HasText("GPT-4o\ngpt-4o") {
		t.Fatal("model tooltip lost the exact ID", tester.Texts())
	}
	connectionClick(t, tester, "Model settings gpt-4o")
	if !dialogOpen(tester, "Model settings dialog") || p.connections.modelDialog.id != "gpt-4o" {
		t.Fatal("settings did not preserve the exact model ID")
	}
}

func TestNativeConnectionsAccessDisclosureIsKeyboardOperableAndScoped(t *testing.T) {
	var hits atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		hits.Add(1)
		w.WriteHeader(http.StatusUnauthorized)
	}))
	defer server.Close()
	s, store := connectionsFixture(t)
	first := keyedConnection(t, s, "Main API", server.URL, keyAlpha, keyBravo)
	second := keyedConnection(t, s, "Backup API", "http://127.0.0.1:1", keyCarol)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 960, 680)
	connectionClick(t, tester, "Connection "+first.Name)
	for _, label := range []string{"Connection access", "Delete connection", "Toggle connection enabled", "Open model list check", first.Endpoint} {
		if _, present := tester.Find(label); present {
			t.Fatalf("closed connection details expose %q", label)
		}
	}
	if _, present := tester.Find("Connection model alpha-model"); !present {
		t.Fatal("model list is missing from the collapsed view")
	}
	for i := 0; i < 30 && !tester.Focused("Connection access details"); i++ {
		tester.Key(0, ui.KeyTab)
	}
	if !tester.Focused("Connection access details") {
		t.Fatal("disclosure is outside keyboard navigation")
	}
	writes := store.writes.Load()
	tester.Key(0, ui.KeyEnter)
	if !p.connections.accessOpen || !tester.Focused("Connection access details") || !tester.HasText(first.Endpoint) || !tester.HasText("主密钥 …1111 · 备用 1 个") || !tester.HasText("尚未检查模型列表") {
		t.Fatal("keyboard did not show the selected connection's full redacted facts", tester.Texts())
	}
	if hits.Load() != 0 || store.writes.Load() != writes || tester.HasText(keyAlpha) || tester.HasText(keyBravo) {
		t.Fatal("disclosure sends network requests, writes or reveals saved keys")
	}
	connectionClick(t, tester, "Open model list check")
	if p.connections.mode != "form" || p.connections.requestBusy || hits.Load() != 0 {
		t.Fatal("opening the directory test started it without a user action")
	}
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	connectionClick(t, tester, "Cancel connection draft")
	connectionClick(t, tester, "Connection access details")
	if p.connections.accessOpen || !tester.HasText("所有密钥都未能读取模型列表") {
		t.Fatal("a real failure became invisible when details were closed", tester.Texts())
	}
	connectionClick(t, tester, "Connection access details")
	connectionClick(t, tester, "Model filter 未启用")
	connectionType(t, tester, "Search connection models", "Beta")
	connectionClick(t, tester, "Connection "+second.Name)
	if p.connections.accessOpen || p.connections.modelQuery != "" || p.connections.modelFilter != "" || tester.HasText(first.Endpoint) || tester.HasText("所有密钥都未能读取模型列表") {
		t.Fatal("switching connections kept another connection's detail or filter state", tester.Texts())
	}
}

func TestNativeConnectionsFormDeleteKeepsTwoStepConfirm(t *testing.T) {
	s, _ := connectionsFixture(t)
	keyedConnection(t, s, "Doomed", "http://127.0.0.1:1", keyAlpha)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	openEdit(t, p, tester, "Doomed")
	connectionClick(t, tester, "Delete connection")
	if len(s.Connections.Snapshot()) != 1 || !tester.HasText("取消删除") {
		t.Fatal("form delete did not ask for confirmation")
	}
	connectionClick(t, tester, "Cancel delete connection")
	connectionClick(t, tester, "Delete connection")
	connectionClick(t, tester, "Confirm delete connection")
	settleConnections(t, p, tester)
	if len(s.Connections.Snapshot()) != 0 || p.connections.mode != "" {
		t.Fatal("confirmed delete did not remove the connection and leave the form")
	}
}

func TestNativeConnectionsScreenshots(t *testing.T) {
	if os.Getenv("ALVA_CONNECTIONS_SCREENSHOT_DIR") == "" {
		t.Skip("set ALVA_CONNECTIONS_SCREENSHOT_DIR to render the manager and edit form")
	}
	server := catalogByKey(keyAlpha, keyBravo)
	defer server.Close()
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{DataDirectory: filepath.Join(t.TempDir(), "private"), OpenStores: bootstrap.LocalStores})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = app.Close(context.Background()) })
	s := app.Service
	local := &uiLocalEngines{found: []hub.LocalEngineCandidate{
		{Vendor: "codex", Name: "Codex", Version: "codex-cli 0.169.0", Command: "/opt/homebrew/bin/codex", Path: "/opt/homebrew/bin:/usr/bin:/bin", ConfigDirectory: "/Users/someone/.codex"},
		{Vendor: "claude", Name: "Claude Code", Version: "Claude Code 2.1.0", Command: "/opt/homebrew/bin/claude", Path: "/opt/homebrew/bin:/usr/bin:/bin"},
	}}
	local.install(t, s)
	primary, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{
		Name: "OpenAI · 团队", Protocol: "openai_chat", Endpoint: server.URL + "/v1/chat/completions", CatalogURL: server.URL + "/v1/models",
		Auth: "api_key", Enabled: true, ReplaceKeys: true, Keys: []hub.ConnectionKeyEdit{{Keep: -1, Value: keyAlpha}, {Keep: -1, Value: keyBravo}},
		Models: []hub.ConnectionModel{{ID: "gpt-4.1-mini", Name: "GPT-4.1 mini", Enabled: true}, {ID: "gpt-4o", Name: "GPT-4o", Enabled: true, ImageCapable: true}, {ID: "gpt-4o-mini", Name: "GPT-4o mini"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetDefaultModel(t.Context(), s.Preferences.Snapshot(), primary.Target(primary.Models[0])); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "DeepSeek", Protocol: "openai_chat", Endpoint: "https://api.deepseek.com/chat/completions",
		Auth: "api_key", APIKey: keyCarol, Enabled: true, Models: []hub.ConnectionModel{{ID: "deepseek-chat", Enabled: true}, {ID: "deepseek-reasoner"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "本地模型服务", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:11434/v1/chat/completions", Auth: "none"}); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1440, 960)
	settleLocalEngines(t, p, tester)
	connectionClick(t, tester, "Connection OpenAI · 团队")
	connectionClick(t, tester, "Edit connection")
	connectionClick(t, tester, "Check connection model list")
	settleConnectionProbe(t, p, tester)
	connectionClick(t, tester, "Cancel connection draft")
	tester.Move(1, 1)
	saveConnectionsScreenshotPair(t, tester, "01-manager")
	tester.SetSize(960, 680)
	tester.Frame()
	saveConnectionsScreenshotPair(t, tester, "02-manager-960")
}
