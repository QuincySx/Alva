package product

import (
	"reflect"
	"testing"
)

func TestBotCartridgeValidationAndNonDestructiveUpgrade(t *testing.T) {
	bad := []byte(`{"packageId":"eng","displayName":"Engineer","routines":[{"id":"r1","enabledByDefault":true}]}`)
	if _, err := DecodeBotCartridge(bad); err == nil {
		t.Fatal("expected error when cartridge routine sets enabledByDefault=true")
	}

	good := []byte(`{
		"schemaVersion": 2,
		"packageId": "engineer-bot",
		"packageVersion": "0.5.2",
		"displayName": "工程交付伙伴",
		"skills": [{"slug":"evidence","name":"交付核对","bodyPath":"skills/evidence/SKILL.md","scripts":["scripts/check.py"]}],
		"routines": [{"id":"pr-watch","name":"PR跟进","cron":"0,30 * * * *","enabledByDefault":false}]
	}`)
	m, err := DecodeBotCartridge(good)
	if err != nil {
		t.Fatalf("DecodeBotCartridge: %v", err)
	}
	if len(m.PreservePaths) == 0 {
		t.Fatal("expected default preservePaths populated")
	}

	plan := PlanCartridgeUpgrade(
		[]string{"SOUL.md", "memories/pref.md", "skills/evidence/SKILL.md"},
		[]string{"SOUL.md", "memories/pref.md", "skills/evidence/SKILL.md", "knowledge/method.md"},
		m.PreservePaths,
	)
	if !reflect.DeepEqual(plan.PreservedFiles, []string{"SOUL.md", "memories/pref.md"}) {
		t.Fatalf("unexpected preserved files: %v", plan.PreservedFiles)
	}
	if !reflect.DeepEqual(plan.WriteFiles, []string{"skills/evidence/SKILL.md", "knowledge/method.md"}) {
		t.Fatalf("unexpected write files: %v", plan.WriteFiles)
	}
}
