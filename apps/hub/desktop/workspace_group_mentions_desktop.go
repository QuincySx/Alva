//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Recipients are explicit IDs. A pasted name or an email address must
// never add a paid model call.
type groupMentionPicker struct {
	open, typed, pasted, composing bool
	start, end, active             int
	lastAnchor, lastCaret          int
	last, query, revealed          string
	editor                         ui.Handle
	placeCaret                     bool
}

func (v *workspaceCompanionState) allGroupRecipients() bool {
	return v.group.ReplyMode == "all" && !v.narrowed
}

func (v *workspaceCompanionState) restoreAllRecipients() {
	v.picker.open, v.narrowed = false, false
	clear(v.mentions)
	v.approved, v.approvedProfiles, v.groupBillingOpen = false, nil, false
}

func (v *workspaceCompanionState) toggleGroupMember(id string) {
	if v.allGroupRecipients() {
		v.narrowed = true
		clear(v.mentions)
	}
	if v.mentions == nil {
		v.mentions = make(map[string]bool)
	}
	if v.mentions[id] {
		delete(v.mentions, id)
	} else {
		v.mentions[id] = true
	}
	v.approved, v.approvedProfiles = false, nil
	v.groupBillingOpen = false
}

// MyGo uses rune offsets. Accept full-width punctuation and a trigger
// directly following Chinese text without opening on email addresses.
func (s *groupMentionPicker) mentionStart(after string, caret int) (int, bool) {
	left, right := []rune(s.last), []rune(after)
	i := caret - 1
	if i < 0 || i >= len(right) || (right[i] != '@' && right[i] != '＠') {
		return 0, false
	}
	// A single keystroke can replace selected text. Only accept an exact
	// replacement of that range, never a deletion next to an existing @.
	end := i
	if len(right) != len(left)+1 {
		if s.lastAnchor == s.lastCaret || min(s.lastAnchor, s.lastCaret) != i {
			return 0, false
		}
		end = max(s.lastAnchor, s.lastCaret)
	}
	if end > len(left) || string(left[:i]) != string(right[:i]) || string(left[end:]) != string(right[caret:]) {
		return 0, false
	}
	return i, i == 0 || unicode.IsSpace(right[i-1]) || unicode.Is(unicode.Han, right[i-1]) || strings.ContainsRune("([{，。！？、：；（", right[i-1])
}

func (s *groupMentionPicker) show(typed bool, start int) {
	s.open, s.typed, s.start, s.end = true, typed, start, start+1
	s.query, s.revealed, s.active = "", "", 0
}

func (v *workspaceCompanionState) chooseGroupMember(id string, key *ui.TextKey) {
	s := &v.picker
	if !s.open {
		return
	}
	s.open = false
	if s.typed {
		// Ignore a delayed selection after the IME or cursor changed.
		if s.last != v.prompt || key != nil && key.Text() != v.prompt {
			return
		}
		r := []rune(v.prompt)
		if s.start < 0 || s.end > len(r) || s.start >= s.end ||
			(r[s.start] != '@' && r[s.start] != '＠') || string(r[s.start+1:s.end]) != s.query {
			return
		}
		v.prompt = string(r[:s.start]) + string(r[s.end:])
		if key != nil {
			key.SetText(v.prompt)
		}
		s.last, s.placeCaret = v.prompt, true
	}
	// Re-typing a selected name is idempotent. Use the menu or inline
	// remove controls for deselection.
	if !s.typed || v.allGroupRecipients() || !v.mentions[id] {
		v.toggleGroupMember(id)
	}
	s.editor.RequestFocus()
}

func (p *NativePage) buildGroupRecipients(c *ui.Context, recipients []hub.CompanionProfile, blocked bool) ui.Element {
	v, s := &p.companions, &p.companions.picker
	var anchor ui.Element
	ui.Row(c.Key("group-addressees")).FillWidth().Height(28).Gap(4).AlignItems(ui.Center).Children(func() {
		toggle := func() {
			if s.open {
				s.open = false
				return
			}
			v.groupBillingOpen = false
			s.show(false, 0)
		}
		if v.allGroupRecipients() {
			anchor = kit.Button(c, fmt.Sprintf("全员回复 · %d 人", len(recipients)), kit.ButtonProps{
				Key: "all", Kind: kit.Ghost, Icon: kiticon.Users, TrailingIcon: kiticon.ChevronDown, Disabled: blocked, Tooltip: "选择本轮回复的成员", OnClick: toggle,
			}).Label("All group recipients").Expanded(s.open)
			return
		}
		n := min(3, len(recipients))
		for _, profile := range recipients[:n] {
			kit.Button(c, "@"+profile.Name, kit.ButtonProps{
				Key: "to-" + profile.ID, Kind: kit.Ghost, TrailingIcon: kiticon.Close, Disabled: blocked,
				Tooltip: "移除 " + profile.Name + " · " + companionTargetAuditTooltip(profile.Target),
				OnClick: func() { v.toggleGroupMember(profile.ID) },
			}).Label("Remove recipient "+profile.Name).TextColor(theme.UI(theme.Of(c).Accent)).MinWidth(0).MaxWidth(140).Shrink(1).Padding(0, 5).Height(26)
		}
		if len(recipients) > n {
			kit.Button(c, fmt.Sprintf("+%d", len(recipients)-n), kit.ButtonProps{Key: "more", Kind: kit.Ghost, Disabled: blocked,
				Tooltip: "查看全部回复人", OnClick: func() { s.show(false, 0) },
			}).Label("More selected recipients").Padding(0, 4)
		}
		if len(recipients) == 0 {
			anchor = kit.Button(c, "@ 选成员", kit.ButtonProps{
				Key: "choose", Kind: kit.Ghost, Disabled: blocked, Tooltip: "选择本轮回复的成员", OnClick: toggle,
			}).Label("Choose group recipients").Expanded(s.open).Height(26).Padding(0, 6).TextColor(theme.UI(theme.Of(c).Accent))
		} else {
			icon := kiticon.Plus
			if len(recipients) >= len(v.group.Members) || len(recipients) >= v.group.ReplyLimit {
				icon = kiticon.ChevronDown
			}
			anchor = kit.IconButton(c, icon, "Choose group recipients", kit.IconButtonProps{
				Key: "choose", Disabled: blocked, Tooltip: "选择本轮回复的成员", OnClick: toggle,
			}).Expanded(s.open)
		}
	})
	return anchor
}

// Keep the available width for names when the whole roster uses one
// model and account. Filtering must not change how the routes are shown.
func sharedMentionRoute(profiles []hub.CompanionProfile) bool {
	if len(profiles) < 2 {
		return false
	}
	first := profiles[0].Target
	for _, m := range profiles {
		t := m.Target
		if !m.Enabled || m.Deleted || t.EngineID != first.EngineID || t.ModelID != first.ModelID ||
			t.ProviderID != first.ProviderID || t.AccountSource != first.AccountSource || t.BillingRoute != first.BillingRoute {
			return false
		}
	}
	return true
}

func (p *NativePage) buildGroupMentionPicker(c *ui.Context, input, trigger ui.Element, profiles []hub.CompanionProfile, blocked bool) {
	v, s := &p.companions, &p.companions.picker
	if blocked {
		s.open, s.last = false, v.prompt
		s.lastAnchor, s.lastCaret = 0, 0
		return
	}
	input.Bind(&s.editor).OnPaste(func(string) bool { s.pasted = true; return false })
	start, caret := input.TextSelection()
	if s.placeCaret {
		input.SetTextSelection(s.start, s.start)
		start, caret = s.start, s.start
		s.placeCaret = false
	}
	changed, composing := input.Changed(), input.Composing()
	if s.pasted {
		s.open = false
	}
	if changed && !composing && !s.pasted {
		if i, ok := s.mentionStart(v.prompt, caret); ok && start == caret {
			s.show(true, i)
			v.groupBillingOpen = false
		} else if s.open && s.typed {
			r := []rune(v.prompt)
			if start != caret || caret <= s.start || caret > len(r) || (r[s.start] != '@' && r[s.start] != '＠') || strings.ContainsAny(string(r[s.start+1:caret]), "\n\t\r ") {
				s.open = false
			} else {
				s.end, s.query, s.active, s.revealed = caret, string(r[s.start+1:caret]), 0, ""
			}
		}
	}
	if s.open && s.typed && !changed && !composing && input.Focused() && (start != caret || caret != s.end) {
		s.open = false
	}
	s.last, s.pasted, s.composing = v.prompt, false, composing
	s.lastAnchor, s.lastCaret = start, caret
	if !s.open {
		return
	}
	var matches []hub.CompanionProfile
	for _, profile := range profiles {
		if strings.Contains(strings.ToLower(profile.Name), strings.ToLower(s.query)) {
			matches = append(matches, profile)
		}
	}
	if s.active >= len(matches) {
		s.active = 0
	}
	input.OnTextKey(func(k ui.TextKey) bool {
		if !s.open || k.Mods != 0 || s.composing {
			return false
		}
		switch k.Key {
		case ui.KeyEscape:
			s.open = false
		case ui.KeyUp, ui.KeyDown:
			if len(matches) > 0 {
				dir := 1
				if k.Key == ui.KeyUp {
					dir = -1
				}
				s.active = (s.active + dir + len(matches)) % len(matches)
			}
		case ui.KeyTab, ui.KeyEnter:
			if s.active < len(matches) {
				m := matches[s.active]
				if m.Enabled && !m.Deleted {
					v.chooseGroupMember(m.ID, &k)
				}
			}
		default:
			return false
		}
		return true
	})
	owner := trigger
	if s.typed {
		owner = input
	}
	// Keep the text editor as keyboard owner when filtering from the prompt.
	// Snap to full rows at both scroll ends, leaving the group toolbar
	// visible even when the picker offers a restore-all button.
	const rowHeight, headingHeight = 40, 36
	const overhead = workspaceTitleBarHeight + workspaceBotHeaderHeight + headingHeight + 2*8 + 12 + 6
	rows := min(8, max(2, int((trigger.Bounds().Y-overhead)/rowHeight)))
	available := float32(rows * rowHeight)
	shared := sharedMentionRoute(profiles)
	kit.Popover(c.Key("member-picker"), owner, &s.open, kit.PopoverProps{
		Label: "Group recipients", Width: 310, Configure: func(panel ui.Element) {
			panel.AttachTo(owner, ui.AnchorTopLeft, ui.AnchorBottomLeft).MaxWidthPercent(94).Margin(0, 0, owner.Bounds().Y-trigger.Bounds().Y+12, 0)
		},
	}, func() {
		ui.Row(c).FillWidth().Height(headingHeight).Shrink(0).Padding(0, 9).AlignItems(ui.Center).Children(func() {
			title := "本轮回复"
			if shared {
				model, _, _ := strings.Cut(p.companionTargetShortLabel(profiles[0].Target), " · ")
				title += " · " + model
			}
			ui.Text(c, title).SingleLine().MinWidth(0).Grow(1).Shrink(1).FontSize(12).TextColor(c.Theme().TextMuted).Tooltip(title)
			if v.group.ReplyMode == "all" && !s.typed && !v.allGroupRecipients() {
				kit.Button(c, "全员回复", kit.ButtonProps{Key: "restore-all", Kind: kit.Ghost, OnClick: v.restoreAllRecipients}).Label("Restore all group recipients")
			} else if v.allGroupRecipients() {
				ui.Text(c, fmt.Sprintf("全员 · %d 人", len(profiles))).FontSize(12).TextColor(c.Theme().TextMuted)
			} else {
				ui.Text(c, fmt.Sprintf("已选 %d / %d", len(v.mentions), min(v.group.ReplyLimit, len(v.group.Members)))).FontSize(12).TextColor(c.Theme().TextMuted)
			}
		})
		ui.Scroll(c.Key("choices")).Label("Group mention list").Column().FocusGroup(ui.Vertical).FillWidth().MaxHeight(available).Children(func() {
			if len(matches) == 0 {
				ui.Text(c, "没有匹配的成员").Padding(10).TextColor(c.Theme().TextMuted)
			}
			for i, m := range matches {
				enabled := m.Enabled && !m.Deleted
				route := p.companionTargetShortLabel(m.Target)
				model, _, _ := strings.Cut(route, " · ")
				// Checkmarks describe the audience. The row highlight follows the keyboard.
				checked := v.mentions[m.ID]
				row := workspaceComposerMenuItem(c.Key("member-"+m.ID), "Mention companion "+m.Name).
					KeepFocus().Role(ui.RoleCheckBox).Checked(checked).Disabled(!enabled).Tooltip(m.Name + " · " + route).
					OnClick(func() { v.chooseGroupMember(m.ID, nil) })
				if s.typed && i == s.active {
					row.Background(kit.MenuSelection(c))
					if s.revealed != m.ID {
						row.ScrollIntoView()
						s.revealed = m.ID
					}
				}
				row.Height(rowHeight).Shrink(0).Children(func() {
					companionAgentAvatar(c, "avatar-"+m.ID, m.Name, 26)
					ui.Text(c, m.Name).FontSize(workspaceFontBody).SingleLine().TruncateMiddle().MinWidth(0).Grow(1)
					if !enabled {
						model = "已停用"
					}
					if !shared {
						ui.Text(c, model).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().TruncateMiddle().MaxWidth(112)
					}
					if checked {
						kit.Icon(c, kiticon.Check, kit.IconProps{Small: true, Tone: kit.ToneAccent})
					}
				})
			}
		})
	})
}
