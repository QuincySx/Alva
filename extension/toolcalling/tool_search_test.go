package toolcalling

import (
	"context"
	"fmt"
	"reflect"
	"strings"
	"testing"
)

func TestTwoStageCatalogMonotonicOrderBlindHealAndRules(t *testing.T) {
	cat := NewTwoStageCatalog()
	cat.RegisterRule("deploy-safety", "Never deploy without passing CI checks.")

	if err := cat.RegisterTool(CatalogToolEntry{
		Name: "core_read", Category: "files", Description: "Read file", AlwaysLoad: true,
	}); err != nil {
		t.Fatal(err)
	}
	if err := cat.RegisterTool(CatalogToolEntry{
		Name: "deploy_release", Category: "deploy", Description: "Deploy app",
		RuleKeys: []string{"deploy-safety"},
		Parameters: map[string]any{
			"type":     "object",
			"required": []string{"env"},
		},
		Handler: func(ctx context.Context, args map[string]any) (any, error) {
			return "deployed:" + fmt.Sprint(args["env"]), nil
		},
	}); err != nil {
		t.Fatal(err)
	}

	// Only AlwaysLoad tool is active initially.
	if got := cat.ActiveToolNames(); !reflect.DeepEqual(got, []string{"core_read"}) {
		t.Fatalf("unexpected initial active tools: %v", got)
	}

	// Blind call silently loads and preserves monotonic prefix order.
	loaded, hint := cat.HandleBlindCall("deploy_release")
	if !loaded || !strings.Contains(hint, "loaded now") {
		t.Fatalf("expected blind-call self-heal, got loaded=%v hint=%q", loaded, hint)
	}
	if got := cat.ActiveToolNames(); !reflect.DeepEqual(got, []string{"core_read", "deploy_release"}) {
		t.Fatalf("expected monotonic append order, got %v", got)
	}

	// list_tools overview + category drilldown with deduplicated RULES.
	overview, err := cat.ListTools("")
	if err != nil || len(overview.Categories) != 2 {
		t.Fatalf("unexpected overview: %+v err=%v", overview, err)
	}
	detail, err := cat.ListTools("deploy")
	if err != nil || len(detail.Tools) != 1 || detail.Rules["deploy-safety"] == "" {
		t.Fatalf("expected category detail + rules, got %+v err=%v", detail, err)
	}

	// Missing required args returns schema + rules for single-turn self-correction.
	if _, err := cat.CallTool(context.Background(), "deploy_release", map[string]any{}); err == nil || !strings.Contains(err.Error(), "deploy-safety") {
		t.Fatalf("expected self-correcting schema+rules error, got %v", err)
	}
	res, err := cat.CallTool(context.Background(), "deploy_release", map[string]any{"env": "staging"})
	if err != nil || res != "deployed:staging" {
		t.Fatalf("CallTool failed: res=%v err=%v", res, err)
	}

	// Hard cap detection at >48 tools.
	for i := 0; i < MaxDirectTools; i++ {
		_ = cat.RegisterTool(CatalogToolEntry{Name: fmt.Sprintf("bulk_%d", i), Category: "bulk"})
	}
	if !cat.RequiresTwoStage() {
		t.Fatal("expected RequiresTwoStage() == true when >48 tools registered")
	}
}
