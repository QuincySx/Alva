package hub

import (
	"strings"
	"testing"
)

func TestActionSheet(t *testing.T) {
	const valid = "v1|test|检查\nfact|通过|8\nchoose|分支|main|dev\nask|运行测试"
	s, ok := ReplyActionSheet("text\n```alva-ui\n" + valid + "\n```")
	if !ok || s.ID != "test" || s.Options[1] != "dev" || s.Facts[0][1] != "8" {
		t.Fatal(s)
	}
	// Trailing closing prose after the fenced alva-ui block should still render as an ActionSheet.
	s2, ok2 := ReplyActionSheet("summary\n\n```alva-ui\n" + valid + "\n```\n\n如果你想，我可以直接按上面顺序开始改。")
	if !ok2 || s2.ID != "test" || len(s2.Actions) != 1 || s2.Actions[0] != "运行测试" {
		t.Fatalf("trailing prose broke ReplyActionSheet: %+v ok=%v", s2, ok2)
	}
	for _, v := range []string{"", valid + "|hidden", valid + "\nask|运行测试", valid + "\nask|\u202ehidden", valid + "\nrun|whoami", valid + "\nask|" + strings.Repeat("好", 22), "v1|a|title\nchoose|a|1|1\nask|run"} {
		if _, ok := ParseActionSheet(v); ok {
			t.Error(v)
		}
	}
	p := DefaultPreferences()
	for i := range 12 {
		var err error
		p, err = p.Apply(PreferenceUpdate{ExpectedRevision: p.Revision, Action: &ActionPreference{Label: string(rune(65 + i))}})
		if err != nil {
			t.Fatal(err)
		}
	}
	if _, err := p.Apply(PreferenceUpdate{ExpectedRevision: p.Revision, Action: &ActionPreference{Label: "more"}}); err == nil {
		t.Fatal("unbounded")
	}
	if p, err := p.Apply(PreferenceUpdate{ExpectedRevision: p.Revision, Action: &ActionPreference{Label: "A", Remove: true}}); err != nil || len(p.SavedActions.Labels()) != 11 {
		t.Fatal(err)
	}
}

func TestActionKitConstraints(t *testing.T) {
	p := DefaultPreferences()
	apply := func(manifest string) error {
		next, err := p.Apply(PreferenceUpdate{ExpectedRevision: p.Revision, Kit: &KitUpdate{Manifest: manifest}})
		if err == nil {
			p = next
		}
		return err
	}
	for _, invalid := range []string{"a", "x|", "x|a|a", "x|a\nb|c", "x|act\u202e", "x|1|2|3|4|5"} {
		if apply(invalid) == nil {
			t.Fatal(invalid)
		}
	}
	for i := range 8 {
		if err := apply(string(rune('a'+i)) + "|检查"); err != nil {
			t.Fatal(err)
		}
	}
	if apply("a|修改") == nil || apply("extra|check") == nil {
		t.Fatal("overwrote kit or exceeded budget")
	}
}
