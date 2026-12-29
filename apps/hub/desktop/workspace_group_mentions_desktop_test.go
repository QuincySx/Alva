//go:build desktop

package hubdesktop

import (
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestGroupMentionPickerTypedFilterAndRecipientChanges(t *testing.T) {
	p, u := companionPage(t)
	v := &p.companions
	v.kind, v.selected = "group", "launch"
	v.profiles = []hub.CompanionProfile{
		{ID: "red", Name: "文案", Target: p.Service.DefaultTarget, Enabled: true},
		{ID: "blue", Name: "设计", Target: p.Service.DefaultTarget, Enabled: true},
	}
	v.group = hub.CompanionGroup{ID: v.selected, Name: "春季发布", Members: []string{"red", "blue"}, ReplyMode: "mentions", ReplyLimit: 2, Enabled: true}
	v.switchDraft(companionDraftKey{group: v.selected})
	u.Frame()
	if _, ok := u.Find("Mention companion 文案"); ok {
		t.Fatal("member selection should not occupy the idle composer")
	}
	const message = "Companion group message"
	companionType(t, u, message, "请帮我")
	u.Type("@")
	u.Frame()
	if !v.picker.open || !u.Focused(message) {
		t.Fatal("typing @ must keep a live filter on the editor", v.prompt, v.picker.open)
	}
	u.Type("设")
	u.Frame()
	if _, ok := u.Find("Mention companion 文案"); ok {
		t.Fatal("unmatched member visible")
	}
	if _, ok := u.Find("Mention companion 设计"); !ok {
		t.Fatal("matching member missing", v.prompt, v.picker.query)
	}
	u.Key(0, ui.KeyEnter)
	u.Frame()
	if v.prompt != "请帮我" || !v.mentions["blue"] || v.picker.open || v.approved {
		t.Fatal("keyboard selection changed the draft or approved billing", v.prompt, v.mentions)
	}
	u.Type("画张海报")
	u.Frame()
	if v.prompt != "请帮我画张海报" {
		t.Fatal("selection failed to restore typing", v.prompt)
	}
	companionClick(t, u, "Approve group accounts and billing routes")
	if !v.approved || len(v.approvedProfiles) != 1 {
		t.Fatal("missing approval")
	}
	companionClick(t, u, "Choose group recipients")
	companionClick(t, u, "Mention companion 文案")
	if v.approved || len(v.approvedProfiles) != 0 || len(v.mentions) != 2 {
		t.Fatal("added recipient retained approval")
	}
	companionClick(t, u, "Approve group accounts and billing routes")
	companionClick(t, u, "Remove recipient 设计")
	if v.approved || !v.mentions["red"] || len(v.mentions) != 1 {
		t.Fatal("removed member kept approval or changed other members")
	}
	companionClick(t, u, message)
	u.Command("selectAll")
	u.Type("mail")
	u.Type("@")
	u.Frame()
	if v.picker.open {
		t.Fatal("opened on an email address")
	}
	u.Type("example.com ")
	u.SetClipboard("@")
	u.Command("paste")
	u.Frame()
	if v.picker.open || len(v.mentions) != 1 {
		t.Fatal("paste opened the picker or added a recipient")
	}
	u.Type("  ")
	u.Type("＠")
	u.Frame()
	if !v.picker.open {
		t.Fatal("full-width trigger did not open")
	}
	u.Key(0, ui.KeyEscape)
	u.Frame()
	if v.picker.open || v.prompt != "mail@example.com @  ＠" || len(v.mentions) != 1 || p.pane != "companions" {
		t.Fatal("cancel should preserve literal @ text and current selection", v.prompt, v.mentions, p.pane)
	}
	v.group.ReplyMode = "all"
	u.Frame()
	if _, ok := u.Find("Choose group recipients"); ok {
		t.Fatal("must not promise individual targeting in all-reply groups")
	}
	if _, ok := u.Find("All group recipients"); !ok {
		t.Fatal("all-reply group omitted audience")
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("member selection issued a request")
	}
}
