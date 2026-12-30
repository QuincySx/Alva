//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit/kittest"
	"github.com/egoist/mygo/ui"
)

func TestGroupMentionPickerDistinguishesNumberedMembers(t *testing.T) {
	for name, want := range map[string]string{" 01 · 上海站": "01", "02 · 上海站": "02", "16": "16", "西湖": "西", "alice": "A", "": "?"} {
		if got := companionInitial(name); got != want {
			t.Errorf("avatar for %q is %q, want %q", name, got, want)
		}
	}
}

func TestGroupMentionPickerShowsSharedModelOnlyOnce(t *testing.T) {
	p, u := companionPage(t)
	u.SetSize(846, 650)
	v := &p.companions
	v.kind, v.selected = "group", "audit"
	v.group = hub.CompanionGroup{ID: v.selected, Name: "发货核对", ReplyMode: "all", ReplyLimit: 3, Enabled: true}
	v.switchDraft(companionDraftKey{group: v.selected})
	target := p.Service.DefaultTarget
	target.ModelID = "warehouse-model"
	for _, name := range []string{"杭州站 · 签收复核员", "宁波站 · 签收复核员", "南京站 · 签收复核员"} {
		v.profiles = append(v.profiles, hub.CompanionProfile{ID: name, Name: name, Target: target, Enabled: true})
		v.group.Members = append(v.group.Members, name)
	}
	u.Frame()
	companionClick(t, u, "All group recipients")
	u.Frame()
	count := func() int { return strings.Count(strings.Join(u.Texts(), "\n"), target.ModelID) }
	if count() != 1 {
		t.Fatalf("shared model should only appear once in the open menu: %v", u.Texts())
	}
	v.profiles[1].Target.AccountSource = "connection:other"
	u.Frame()
	if count() != 3 {
		t.Fatalf("separate accounts must retain per-member routes: %v", u.Texts())
	}
}

func TestGroupMentionPickerSeparatesCheckedMembersFromKeyboardFocus(t *testing.T) {
	const width = 846
	p, u := companionPage(t)
	u.SetSize(width, 650)
	v := &p.companions
	v.kind, v.selected = "group", "launch"
	v.group = hub.CompanionGroup{ID: v.selected, Name: "联合复核组", ReplyMode: "mentions", ReplyLimit: 16, Enabled: true}
	v.switchDraft(companionDraftKey{group: v.selected})
	for i := 1; i <= 16; i++ {
		id := fmt.Sprintf("%02d", i)
		v.profiles = append(v.profiles, hub.CompanionProfile{ID: id, Name: id + " · 华东地区春季新品发布会运营数据复核专员", Target: p.Service.DefaultTarget, Enabled: true})
		v.group.Members = append(v.group.Members, id)
		if i != 3 {
			v.toggleGroupMember(id)
		}
	}
	u.Frame()
	companionClick(t, u, "More selected recipients")
	u.Frame()
	row := func(i int) ui.Rect {
		t.Helper()
		item, ok := u.Access("Mention companion " + v.profiles[i].Name)
		if !ok || item.Role != ui.RoleCheckBox || item.Checked != v.mentions[v.profiles[i].ID] {
			t.Fatalf("member %d missing its checked state, role=%v checked=%v", i, item.Role, item.Checked)
		}
		return item.Bounds
	}
	list, ok := u.Find("Group mention list")
	if !ok || row(0).Y < list.Y-1 || int(list.H+0.5)%int(row(0).H) != 0 {
		t.Errorf("menu clips a member on open: list=%v row=%v", list, row(0))
	}
	if panel, ok := u.Find("Group recipients"); !ok || panel.Y < workspaceTitleBarHeight+workspaceBotHeaderHeight {
		t.Errorf("menu overlaps the group toolbar: %v", panel)
	}
	fill := func(r ui.Rect) ui.Color {
		return kittest.PixelAt(u, width, r.X+r.W/2, r.Y+5)
	}
	for _, dark := range []bool{false, true} {
		u.SetDark(dark)
		u.Frame()
		checked := row(1)
		bg := fill(checked)
		if !kittest.Near(bg, fill(row(2))) {
			t.Errorf("checked members should keep the list surface, dark=%v, fill=%v", dark, bg)
		}
		mark := ui.Rect{X: checked.X + checked.W - 24, Y: checked.Y + checked.H/2 - 8, W: 18, H: 16}
		if kittest.Within(kittest.Ink(u, width, mark, bg), bg, 40) {
			t.Errorf("selection checkmark is indistinguishable from its background, dark=%v", dark)
		}
	}
	companionClick(t, u, "Choose group recipients")
	companionType(t, u, "Companion group message", "请核对")
	u.Type("＠")
	u.Frame()
	u.Key(0, ui.KeyUp)
	u.Frame()
	u.Frame()
	last := row(15)
	list, ok = u.Find("Group mention list")
	if ok && int(list.H+0.5)%int(last.H) != 0 {
		t.Errorf("keyboard scroll clips first visible member: list=%v last=%v", list, last)
	}
	if !ok || last.Y < list.Y-1 || last.Y+last.H > list.Y+list.H+1 || kittest.Near(fill(last), fill(row(14))) {
		t.Fatal("keyboard focus should be distinct and visible on the last selected member", list, last)
	}
	u.Key(0, ui.KeyEnter)
	u.Frame()
	if v.prompt != "请核对" || len(v.mentions) != 15 || !v.mentions["16"] || v.approved || p.Service.Runtime.HasActive() {
		t.Fatal("re-selecting a checked member changed the draft or audience")
	}
}

func TestGroupMentionPickerReplacesOnlySelectedText(t *testing.T) {
	for _, tc := range []struct {
		before, after       string
		anchor, head, caret int
		want                bool
	}{
		{"请编辑附件", "请＠附件", 1, 3, 2, true},
		{"请编辑附件", "请@附件", 3, 1, 2, true},
		{"请编辑附件", "请＠附件", 0, 1, 2, false},
		{"请＠看", "请＠", 2, 3, 2, false},
		{"mail.example", "mail@example", 4, 5, 5, false},
	} {
		s := groupMentionPicker{last: tc.before, lastAnchor: tc.anchor, lastCaret: tc.head}
		if _, got := s.mentionStart(tc.after, tc.caret); got != tc.want {
			t.Errorf("%q → %q, opened=%v", tc.before, tc.after, got)
		}
	}
	p, u := companionPage(t)
	v := &p.companions
	v.kind, v.selected = "group", "launch"
	v.profiles = []hub.CompanionProfile{{ID: "editor", Name: "文案", Target: p.Service.DefaultTarget, Enabled: true}}
	v.group = hub.CompanionGroup{ID: v.selected, Name: "发布", Members: []string{"editor"}, ReplyMode: "mentions", ReplyLimit: 1, Enabled: true}
	v.switchDraft(companionDraftKey{group: v.selected})
	u.Frame()
	companionType(t, u, "Companion group message", "换一条消息")
	u.Command("selectAll")
	u.Frame()
	u.Type("＠")
	u.Frame()
	if !v.picker.open || len(v.mentions) != 0 {
		t.Fatal("typing over a selection must offer the picker without choosing for the user")
	}
	u.Key(0, ui.KeyEnter)
	u.Frame()
	u.Type("请润色")
	u.Frame()
	if v.prompt != "请润色" || !v.mentions["editor"] || v.approved || p.Service.Runtime.HasActive() {
		t.Fatal("selection replacement changed the new message, consent or recipients", v.prompt, v.mentions)
	}
}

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
