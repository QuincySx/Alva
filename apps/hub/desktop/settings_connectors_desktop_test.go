//go:build desktop

package hubdesktop

import (
	"errors"
	"path/filepath"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/extension/imbridge"
)

func TestSettingsExternalConnectorsCRUDLiveRouterAndPreservesHiddenBindingFields(t *testing.T) {
	s, _ := connectionsFixture(t)
	router := imbridge.NewRouter()
	if err := s.Connectors.AttachRouter(router); err != nil {
		t.Fatal(err)
	}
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

	// Provide OwnerID -> Save succeeds, persists, AND immediately syncs live imbridge.Router!
	connectionType(t, tester, "Edit binding owner ID 1", "ou_owner_1")
	connectionClick(t, tester, "Save external connector")
	tester.Frame()
	if p.connections.connectors.editing || p.connections.connectors.problem != "" {
		t.Fatalf("expected connector save to succeed, editing=%v problem=%q", p.connections.connectors.editing, p.connections.connectors.problem)
	}
	if !tester.HasText("飞书告警") || !tester.HasText("已启用") {
		t.Fatalf("expected saved enabled connector shown in list, texts=%v", tester.Texts())
	}
	if !router.IsEnabled() {
		t.Fatal("saving enabled connector in Desktop UI must immediately enable live IMRouter")
	}
	if _, err := router.Route(imbridge.InboundMessage{Platform: "feishu", ChatID: "oc_ops_chat", SenderID: "ou_owner_1", Mentioned: true}); err != nil {
		t.Fatalf("live IMRouter did not admit newly saved connector binding: %v", err)
	}

	// Seed Workspace and CustomPrompt on the persisted binding, then edit & save via Desktop UI:
	// both fields MUST survive the edit/save round-trip without being erased.
	list := s.Connectors.List()
	if len(list) != 1 {
		t.Fatalf("expected 1 connector, got %+v", list)
	}
	withExtra := list[0].Clone()
	withExtra.Bindings[0].Workspace = "/repo/alva"
	withExtra.Bindings[0].CustomPrompt = "Only summarize CI failures."
	if _, err := s.Connectors.Save(withExtra); err != nil {
		t.Fatal(err)
	}
	p.reloadConnectors()
	tester.Frame()

	connectionClick(t, tester, "Edit connector 飞书告警")
	tester.Frame()
	connectionType(t, tester, "Edit connector name", "飞书告警-更新")
	connectionClick(t, tester, "Save external connector")
	tester.Frame()
	updated, err := s.Connectors.Get(withExtra.ID)
	if err != nil {
		t.Fatal(err)
	}
	if updated.Name != "飞书告警-更新" || updated.Bindings[0].Workspace != "/repo/alva" || updated.Bindings[0].CustomPrompt != "Only summarize CI failures." {
		t.Fatalf("edit/save erased Workspace or CustomPrompt: %+v", updated.Bindings[0])
	}

	// Disable connector in Desktop UI -> live IMRouter immediately stops routing AND ResolveBinding reports Disabled!
	connectionClick(t, tester, "Toggle connector 飞书告警-更新")
	tester.Frame()
	if !tester.HasText("已停用") {
		t.Fatalf("expected disabled status badge after toggle, texts=%v", tester.Texts())
	}
	if router.IsEnabled() {
		t.Fatal("disabling last connector in Desktop UI must immediately disable live IMRouter")
	}
	if resolved, err := s.Connectors.ResolveBinding(withExtra.ID, "oc_ops_chat"); !errors.Is(err, hub.ErrConnectorUnavailable) || resolved.Status != hub.ConnectorStatusDisabled {
		t.Fatalf("expected immediate Disabled revocation status, err=%v resolved=%+v", err, resolved)
	}

	// Delete connector in Desktop UI -> live ResolveBinding immediately reports Revoked + ErrConnectorUnavailable.
	connectionClick(t, tester, "Delete connector 飞书告警-更新")
	tester.Frame()
	connectionClick(t, tester, "Confirm delete connector 飞书告警-更新")
	tester.Frame()
	if !tester.HasText("暂无外部连接器") {
		t.Fatalf("expected empty connectors list after delete, texts=%v", tester.Texts())
	}
	if resolved, err := s.Connectors.ResolveBinding(withExtra.ID, "oc_ops_chat"); !errors.Is(err, hub.ErrConnectorUnavailable) || resolved.Status != hub.ConnectorStatusRevoked {
		t.Fatalf("expected immediate Revoked status after delete, err=%v resolved=%+v", err, resolved)
	}
	afterDelete, err := product.NewConnectorService(filepath.Join(s.DataDirectory, "connectors.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(afterDelete.List()) != 0 {
		t.Fatalf("expected 0 connectors persisted after delete, got %+v", afterDelete.List())
	}
}
