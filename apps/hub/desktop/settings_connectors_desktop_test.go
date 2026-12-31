//go:build desktop

package hubdesktop

import (
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func TestSettingsExternalConnectorsCRUDAndFailClosedValidation(t *testing.T) {
	s, _ := connectionsFixture(t)
	p := NewNativePage(s)
	tester := openConnectionTestPage(t, p, 1240, 850)

	// Top-level settings categories remain intact alongside External IM connectors inside Models & Connections.
	for _, category := range []string{"通用", "模型与连接", "权限与安全", "规则与 Skills", "插件与工具", "数据与存储", "本机 API", "开发者"} {
		if !tester.HasText(category) {
			t.Fatalf("missing top-level settings category %q", category)
		}
	}

	connectionClick(t, tester, "External IM connectors")
	tester.Frame()
	if !tester.HasText("外部连接器") || !tester.HasText("暂无外部连接器") {
		t.Fatalf("expected empty external connectors view, texts=%v", tester.Texts())
	}

	// Open Add connector form.
	connectionClick(t, tester, "Add external connector")
	tester.Frame()

	// Fill name, platform Feishu, AppID, BotName, and a route binding with enabled=true but NO OwnerID/AllowedSenders -> Fail-Closed error!
	connectionType(t, tester, "Edit connector name", "飞书告警")
	connectionType(t, tester, "Edit connector app ID", "cli_ops_1")
	connectionType(t, tester, "Edit connector bot name", "AlvaOps")
	connectionClick(t, tester, "Toggle connector enabled")
	connectionType(t, tester, "Edit binding chat ID 1", "oc_ops_chat")
	connectionClick(t, tester, "Select binding 1 target factory")
	connectionType(t, tester, "Edit binding target ID 1", "factory-ci")
	connectionClick(t, tester, "Save external connector")
	tester.Frame()
	if !p.connections.connectors.editing || p.connections.connectors.problem == "" {
		t.Fatalf("expected fail-closed validation error when enabled binding lacks owner/allowedSenders, editing=%v problem=%q", p.connections.connectors.editing, p.connections.connectors.problem)
	}

	// Provide OwnerID -> Save succeeds and persists to isolated connectors.json.
	connectionType(t, tester, "Edit binding owner ID 1", "ou_owner_1")
	connectionClick(t, tester, "Save external connector")
	tester.Frame()
	if p.connections.connectors.editing || p.connections.connectors.problem != "" {
		t.Fatalf("expected connector save to succeed, editing=%v problem=%q", p.connections.connectors.editing, p.connections.connectors.problem)
	}
	if !tester.HasText("飞书告警") || !tester.HasText("已启用") {
		t.Fatalf("expected saved enabled connector shown in list, texts=%v", tester.Texts())
	}

	// Verify persisted on disk under Service.DataDirectory.
	reloaded, err := product.NewConnectorService(filepath.Join(s.DataDirectory, "connectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	list := reloaded.List()
	if len(list) != 1 || list[0].Name != "飞书告警" || list[0].Platform != hub.IMPlatformFeishu || !list[0].Enabled || len(list[0].Bindings) != 1 || list[0].Bindings[0].TargetKind != hub.ConnectorTargetFactory {
		t.Fatalf("unexpected persisted connector list: %+v", list)
	}

	// Disable connector -> status badge updates immediately.
	connectionClick(t, tester, "Toggle connector 飞书告警")
	tester.Frame()
	if !tester.HasText("已停用") {
		t.Fatalf("expected disabled status badge after toggle, texts=%v", tester.Texts())
	}

	// Delete connector -> confirmation & immediate removal from list.
	connectionClick(t, tester, "Delete connector 飞书告警")
	tester.Frame()
	connectionClick(t, tester, "Confirm delete connector 飞书告警")
	tester.Frame()
	if !tester.HasText("暂无外部连接器") {
		t.Fatalf("expected empty connectors list after delete, texts=%v", tester.Texts())
	}
	if _, err := reloaded.Get(list[0].ID); err != nil {
		// Fresh reload reflects deletion and revocation cascade.
	}
	afterDelete, err := product.NewConnectorService(filepath.Join(s.DataDirectory, "connectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDelete.List()) != 0 {
		t.Fatalf("expected 0 connectors persisted after delete, got %+v", afterDelete.List())
	}
}
