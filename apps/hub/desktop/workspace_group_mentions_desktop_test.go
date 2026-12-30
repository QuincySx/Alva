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
		t.Fatal("duplicate recipient control next to all-reply selector")
	}
	if _, ok := u.Find("All group recipients"); !ok {
		t.Fatal("all-reply group omitted audience")
	}
	if p.Service.Runtime.HasActive() {
		t.Fatal("member selection issued a request")
	}
}

func TestGroupMentionPickerCanNarrowAnAllReplyGroupForOneRound(t *testing.T) {
	p, u := companionPage(t)
	v := &p.companions
	v.kind, v.selected = "group", "launch"
	v.profiles = []hub.CompanionProfile{
		{ID: "red", Name: "文案", Target: p.Service.DefaultTarget, Enabled: true},
		{ID: "blue", Name: "设计", Target: p.Service.DefaultTarget, Enabled: true},
	}
	v.group = hub.CompanionGroup{ID: v.selected, Name: "发布", Members: []string{"red", "blue"}, ReplyMode: "all", ReplyLimit: 2, Enabled: true}
	key := companionDraftKey{group: v.selected}
	v.switchDraft(key)
	u.Frame()
	const approval = "Approve group accounts and billing routes"
	companionClick(t, u, approval)
	companionType(t, u, "Companion group message", "请")
	u.Type("＠")
	u.Frame()
	u.Type("设")
	u.Frame()
	if _, ok := u.Find("Mention companion 设计"); !ok {
		t.Fatal("no full-width mention in an all-reply group")
	}
	if btn, ok := u.Access("Send companion group round"); !ok || !btn.Disabled {
		t.Fatal("unresolved mention could still send to the full group")
	}
	u.Key(0, ui.KeyTab)
	u.Frame()
	if v.prompt != "请" || !v.mentions["blue"] || v.approved || v.group.ReplyMode != "all" {
		t.Fatal("mention or stale approval", v.prompt, v.mentions, v.approved)
	}
	companionClick(t, u, approval)
	if len(v.approvedProfiles) != 1 || v.approvedProfiles[0].ID != "blue" {
		t.Fatal("approved more than one profile")
	}
	companionClick(t, u, "Remove recipient 设计")
	if btn, ok := u.Access(approval); !ok || !btn.Disabled || v.approved {
		t.Fatal("removing the last recipient broadened delivery")
	}
	v.switchDraft(companionDraftKey{})
	v.switchDraft(key)
	u.Frame()
	companionClick(t, u, "Choose group recipients")
	companionClick(t, u, "Restore all group recipients")
	companionClick(t, u, approval)
	if len(v.approvedProfiles) != 2 {
		t.Fatal("full roster was not restored")
	}
	companionClick(t, u, "All group recipients")
	companionClick(t, u, "Mention companion 文案")
	if v.approved || !v.mentions["red"] {
		t.Fatal("narrowing via menu did not invalidate consent")
	}
	v.clearSubmittedPrompt(key, v.prompt)
	u.Frame()
	if _, ok := u.Find("All group recipients"); !ok || v.approved || len(v.mentions) != 0 || p.Service.Runtime.HasActive() {
		t.Fatal("one-round narrowing leaked to a later round")
	}
}
