//go:build desktop

package hubdesktop

import (
	"image/color"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/ui"
)

func TestSettingsSearchClickMarksOnlyLocatedRow(t *testing.T) {
	for _, appearance := range []string{"light", "dark"} {
		t.Run(appearance, func(t *testing.T) {
			p := NewNativePage(preferenceFixture(t))
			tester, _ := preferenceTester(p)
			tester.SetDark(appearance == "dark")
			tester.SetTitleBar(ui.TitleBar{Height: 44, Left: 88})
			openPreferencePage(t, p, tester)
			base := p.preferences.base
			connectionClick(t, tester, "搜索设置")
			tester.Type("终端")
			tester.Frame()
			sample := func(label string, offset float32) color.RGBA {
				t.Helper()
				r, ok := tester.Find(label)
				if !ok {
					t.Fatalf("cannot sample %s", label)
				}
				return tester.Image().RGBAAt(int(r.X+offset), int(r.Y+r.H/2))
			}
			left := sample("定位终端主题", 150)
			terminal := sample("Terminal theme", 150)
			code := sample("Code theme", 150)
			keep := sample("Keep terminals setting", 150)
			connectionClick(t, tester, "定位终端主题")
			tester.Move(360, 100)
			tester.Frame()
			saveChatScreenshot(t, tester, "general-located-"+appearance+".png")
			result, ok := tester.AccessByRole(ui.RoleButton, "定位终端主题")
			field, found := tester.AccessByRole(ui.RolePopUpButton, "Select Terminal theme")
			if !ok || result.Current != ui.CurrentLocation || !found || field.Current != ui.CurrentLocation || !tester.Focused("Select Terminal theme") {
				t.Fatal("mouse activation did not identify the selected result and focus its field", ok, result.Current, found, field.Current, tester.Focused("Select Terminal theme"))
			}
			if sample("定位终端主题", 150) == left || sample("Terminal theme", 150) == terminal || sample("Code theme", 150) != code {
				t.Fatal("selection was invisible or affected unrelated rows")
			}
			connectionClick(t, tester, "定位关窗后保持工作台运行")
			tester.Frame()
			result, _ = tester.AccessByRole(ui.RoleButton, "定位终端主题")
			if result.Current != ui.CurrentNone || sample("Terminal theme", 150) != terminal || sample("Keep terminals setting", 150) == keep {
				t.Fatal("changing the selection did not move the marker")
			}
			connectionClick(t, tester, "Clear 搜索设置分类")
			tester.Frame()
			if sample("Keep terminals setting", 150) != keep || p.settingsFind.selected != "" || p.preferences.base != base || p.preferences.dirty() {
				t.Fatal("clearing search left a marker or navigation mutated the draft", p.settingsFind, p.preferences)
			}
		})
	}
}

func TestNativeGeneralInteraction(t *testing.T) {
	s := preferenceFixture(t)
	p := NewNativePage(s)
	tester, _ := preferenceTester(p)
	tester.SetTitleBar(ui.TitleBar{Height: 44, Left: 88})
	openPreferencePage(t, p, tester)
	before := s.Preferences.Snapshot()
	click := func(label string) {
		t.Helper()
		if err := tester.Click(label); err != nil {
			t.Fatal(err)
		}
		tester.Frame()
	}
	saveChatScreenshot(t, tester, "general-light.png")
	click("Select Color theme")
	saveChatScreenshot(t, tester, "general-menu.png")
	if !tester.HasText("深色") {
		t.Fatal("color choices did not open")
	}
	tester.Key(0, ui.KeyEnd)
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.pane != "preferences" || p.preferences.dirty() || tester.HasText("深色") || !tester.Focused("Select Color theme") {
		t.Fatal("Escape must dismiss only the popup, leaving its choice, focus and page intact", p.pane, p.preferences)
	}
	tester.SetDark(true)
	tester.Frame()
	saveChatScreenshot(t, tester, "general-dark.png")
	tester.SetSize(850, 680)
	tester.Frame()
	saveChatScreenshot(t, tester, "general-compact-dark.png")
	click("Select Body size")
	saveChatScreenshot(t, tester, "general-compact-menu.png")
	click("16 px")
	if s.Preferences.Snapshot() != before || p.preferences.size != "16" || !tester.HasText("放弃更改") {
		t.Fatal("select did not create a reversible local draft", p.preferences)
	}
	click("搜索设置")
	input, ok := tester.Find("搜索设置分类")
	side, sideOK := tester.Find("Settings navigation")
	if !ok || !sideOK || input.X < side.X || input.W < 120 || input.Y < side.Y || input.X+input.W > side.X+side.W {
		t.Fatalf("native traffic lights squeezed the search input: input=%+v side=%+v", input, side)
	}
	tester.Type("颜色主题")
	tester.Frame()
	saveChatScreenshot(t, tester, "general-compact-search.png")
	tester.Key(0, ui.KeyEnter)
	waitWorkspace(t, p, tester, func() bool { return tester.Focused("Select Color theme") })
	click("Select Color theme")
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if !p.settingsFind.open || tester.HasText("深色") {
		t.Fatal("popup dismissal also dismissed search or left the list open")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.settingsFind.open || p.pane != "preferences" || !tester.Focused("搜索设置") || p.preferences.size != "16" {
		t.Fatal("Escape on a located control did not return to the search button", p.pane, p.settingsFind)
	}
	tester.SetSize(672, 540)
	tester.SetDark(false)
	tester.Frame()
	saveChatScreenshot(t, tester, "general-narrow.png")
	click("Reload preferences")
	settlePreferences(t, p, tester)
	if p.preferences.dirty() || p.preferences.base != before {
		t.Fatal("explicit discard did not restore the saved values")
	}
	click("Select Color theme")
	click("深色")
	click("Restore workspace")
	if p.preferences.restore || p.preferences.keep || s.Preferences.Snapshot() != before {
		t.Fatal("turning off workspace restore must only affect its draft", p.preferences)
	}
	tester.Key(ui.Cmd, ui.KeyF)
	tester.Frame()
	tester.Type("关窗后")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	waitWorkspace(t, p, tester, func() bool { return tester.Focused("Restore workspace") })
	if p.preferences.restore || p.preferences.keep {
		t.Fatal("finding a disabled switch changed the preference")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyS)
	settlePreferences(t, p, tester)
	store := s.Store.(hub.PreferencesStore)
	want := before
	want.Revision++
	want.Theme, want.SkipWorkspaceRestore = "dark", true
	if stored, err := store.Preferences(t.Context()); err != nil || stored != want || p.preferences.dirty() {
		t.Fatal("keyboard save did not persist the selected theme and workspace policy", stored, err)
	}
	saveChatScreenshot(t, tester, "general-narrow-saved.png")
	click("Restore default preferences")
	if !p.preferences.matches(hub.DefaultPreferences()) || !p.preferences.dirty() || s.Preferences.Snapshot() != want {
		t.Fatal("defaults should be a pending, reversible change", p.preferences)
	}
	click("Save preferences")
	settlePreferences(t, p, tester)
	want = before
	want.Revision += 2
	if stored, err := store.Preferences(t.Context()); err != nil || stored != want || p.preferences.dirty() {
		t.Fatal("native Save did not persist restored defaults", stored, err)
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.pane != "" {
		t.Fatal("Escape could not return to workspace after dismissing all overlays", p.pane)
	}
}

func TestSettingsSearchCategoryEnterAndClear(t *testing.T) {
	p := NewNativePage(preferenceFixture(t))
	tester, _ := preferenceTester(p)
	openPreferencePage(t, p, tester)
	connectionClick(t, tester, "搜索设置")
	tester.Type("权限与安全")
	tester.Frame()
	tester.Key(0, ui.KeyEnter)
	tester.Frame()
	if p.pane != "settings-security" || !p.settingsFind.open {
		t.Fatal("Enter on a matching category did not navigate", p.pane, p.settingsFind)
	}
	connectionClick(t, tester, "Clear 搜索设置分类")
	tester.Frame()
	if p.settingsFind.query != "" || !tester.Focused("搜索设置分类") || !tester.HasText("General settings") {
		t.Fatal("clearing did not restore categories and focus", p.settingsFind)
	}
	tester.Type("模型与连接")
	tester.Frame()
	if !tester.HasText("没有匹配的设置") {
		t.Fatal("search offered an unavailable connection manager")
	}
}

func TestNativeGeneralThemePreviewUsesOSAppearanceBeforeCommit(t *testing.T) {
	s := preferenceFixture(t)
	p := NewNativePage(s)
	tester, window := preferenceTester(p)
	tester.SetDark(false)
	openPreferencePage(t, p, tester)
	preview, ok := tester.Find("Reading preview")
	if !ok {
		t.Fatal("missing reading preview")
	}
	x, y := int(preview.X+preview.W-20), int(preview.Y+preview.H/2)
	light := tester.Image().RGBAAt(x, y)
	choosePreference(t, tester, "Color theme", "dark")
	tester.Frame()
	dark := tester.Image().RGBAAt(x, y)
	if light == dark || window.Dark || s.Preferences.Snapshot().Theme != "system" {
		t.Fatal("choosing dark should change only the preview", light, dark)
	}
	saveChatScreenshot(t, tester, "general-theme-draft.png")
	connectionClick(t, tester, "Save preferences")
	settlePreferences(t, p, tester)
	choosePreference(t, tester, "Color theme", "system")
	tester.Frame()
	if !window.Dark || s.Preferences.Snapshot().Theme != "dark" || tester.Image().RGBAAt(x, y) != light {
		t.Fatal("preview inherited forced dark instead of the system's light appearance")
	}
	tester.SetDark(true)
	tester.Frame()
	if tester.Image().RGBAAt(x, y) != dark {
		t.Fatal("the pending system appearance did not track OS changes")
	}
}
