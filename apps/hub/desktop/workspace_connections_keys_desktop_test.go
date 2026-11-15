// INPUT: Real native connection pages over a durable SQLite store and loopback catalog servers.
// OUTPUT: Multi-key edit/ReplaceKeys, per-key test bar, stale last-test, grouped model list and screenshot regressions.
// POS: [L7 Hub UI testing] Loopback only; key values are dummy strings and never appear in rendered text.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"image/png"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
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
	if !tester.HasText("…1111 使用中 · 备用 2 个（额度用完或限流时接替）") {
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

func TestNativeConnectionsTestBarShowsPerKeyResultsAndStaleLastTest(t *testing.T) {
	server := catalogByKey(keyAlpha)
	defer server.Close()
	s, _ := connectionsFixture(t)
	keyedConnection(t, s, "Tested", server.URL, keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	openEdit(t, p, tester, "Tested")
	if tester.HasText("重新测试") || !tester.HasText("测试连接") {
		t.Fatal("no record yet must offer 测试连接")
	}
	connectionClick(t, tester, "Test connection catalog access")
	settleConnectionProbe(t, p, tester)
	tester.Frame()
	v := &p.connections
	if v.testState != "ready" || !v.testHas || len(v.testResult.Keys) != 2 || !v.testResult.Keys[0].OK || v.testResult.Keys[1].OK {
		t.Fatalf("partial failure: state=%q result=%+v", v.testState, v.testResult)
	}
	for _, want := range []string{"部分密钥可用：1 / 2", "…1111 ", " ms · …2222 失败", "只验证目录访问，不代表每个模型都可调用。", "重新测试"} {
		if !hasTextContaining(tester, want) {
			t.Fatalf("test bar lacks %q: %v", want, tester.Texts())
		}
	}
	// The unchanged saved connection persisted it: reopening shows the last test.
	connectionClick(t, tester, "Cancel connection draft")
	openEdit(t, p, tester, "Tested")
	if !hasTextPrefix(tester, "上次测试：1 / 2 个密钥可访问模型目录") || !hasTextContaining(tester, " ms · …2222 失败") {
		t.Fatalf("last test not shown: %v", tester.Texts())
	}
	// Any saved change moves the revision: the record is stale, not valid.
	connectionType(t, tester, "Edit 连接名称", "Tested renamed")
	connectionClick(t, tester, "Save connection")
	settleConnections(t, p, tester)
	openEdit(t, p, tester, "Tested renamed")
	if !tester.HasText("配置已修改，需重新测试") || hasTextPrefix(tester, "上次测试：") {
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
	connectionClick(t, tester, "Test connection catalog access")
	settleConnectionProbe(t, p, tester)
	tester.Frame()
	v := &p.connections
	if v.testState != "error" || !v.testHas || len(v.testResult.Keys) != 2 || v.testResult.Keys[0].OK || v.testResult.Keys[1].OK {
		t.Fatalf("all failed: state=%q result=%+v", v.testState, v.testResult)
	}
	if !hasTextPrefix(tester, "测试失败：所有密钥") || !hasTextContaining(tester, "…1111 失败") || !hasTextContaining(tester, " · …2222 失败") {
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

func TestNativeConnectionsModelGroupsFilterSearchAndToggle(t *testing.T) {
	enabled, disabled := connectionModelGroups([]hub.ConnectionModel{{ID: "a", Enabled: true}, {ID: "b", Name: "Bee"}, {ID: "c", Enabled: true}}, "全部", "")
	if len(enabled) != 2 || len(disabled) != 1 {
		t.Fatal("grouping by enabled state")
	}
	if e, d := connectionModelGroups([]hub.ConnectionModel{{ID: "a", Enabled: true}, {ID: "b"}}, "未启用", ""); len(e) != 0 || len(d) != 1 {
		t.Fatal("filter 未启用")
	}
	if e, d := connectionModelGroups([]hub.ConnectionModel{{ID: "a", Enabled: true}, {ID: "b", Name: "Bee"}}, "全部", "BEE"); len(e) != 0 || len(d) != 1 {
		t.Fatal("search matches name case-insensitively")
	}
	s, store := connectionsFixture(t)
	entry := keyedConnection(t, s, "Grouped", "http://127.0.0.1:1", keyAlpha, keyBravo)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)
	for _, want := range []string{"已启用 2 / 3", "视觉", "已连接", "Beta"} {
		if !tester.HasText(want) {
			t.Fatalf("manager lacks %q: %v", want, tester.Texts())
		}
	}
	if _, ok := tester.Find("Enable model alpha-model"); !ok {
		t.Fatal("model row missing")
	}
	connectionClick(t, tester, "Model filter 未启用")
	if _, ok := tester.Find("Enable model alpha-model"); ok {
		t.Fatal("filter 未启用 kept an enabled model")
	}
	if _, ok := tester.Find("Enable model beta-model"); !ok {
		t.Fatal("filter 未启用 dropped a disabled model")
	}
	connectionClick(t, tester, "Model filter 全部")
	connectionClick(t, tester, "Model group 已启用")
	if _, ok := tester.Find("Enable model alpha-model"); ok {
		t.Fatal("collapsed group still lists its models")
	}
	connectionClick(t, tester, "Model group 已启用")
	connectionType(t, tester, "Search connection models", "gamma")
	if _, ok := tester.Find("Enable model alpha-model"); ok {
		t.Fatal("search kept a non-matching model")
	}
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
	s, _ := connectionsFixture(t)
	keyedConnection(t, s, "OpenAI · 主连接", server.URL, keyAlpha, keyBravo)
	if _, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "DeepSeek", Protocol: "openai_chat", Endpoint: "https://api.deepseek.com/chat/completions",
		Auth: "api_key", APIKey: keyCarol, Enabled: true, Models: []hub.ConnectionModel{{ID: "deepseek-chat", Enabled: true}, {ID: "deepseek-reasoner"}}}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "本地模型服务", Protocol: "openai_chat", Endpoint: "http://127.0.0.1:11434/v1/chat/completions", Auth: "none"}); err != nil {
		t.Fatal(err)
	}
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1440, 960)
	connectionClick(t, tester, "Connection OpenAI · 主连接")
	for _, dark := range []bool{false, true} {
		suffix := "light"
		if dark {
			suffix = "dark"
		}
		tester.SetDark(dark)
		tester.Frame()
		saveConnectionsScreenshot(t, tester, "manager-"+suffix+".png")
	}
	tester.SetDark(false)
	connectionClick(t, tester, "Edit connection")
	connectionClick(t, tester, "Test connection catalog access")
	settleConnectionProbe(t, p, tester)
	tester.Frame()
	for _, dark := range []bool{false, true} {
		suffix := "light"
		if dark {
			suffix = "dark"
		}
		tester.SetDark(dark)
		tester.Frame()
		saveConnectionsScreenshot(t, tester, "edit-"+suffix+".png")
	}
}
