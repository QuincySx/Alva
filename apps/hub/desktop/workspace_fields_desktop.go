//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

func workspaceControlInput(c *ui.Context, key string, value *string) ui.Element {
	e := kit.StyleFieldText(c, ui.TextInputBase(c.Key(key), value)).Height(workspaceControlHeight).Padding(0, 8)
	workspaceFieldState(e).Apply(c, e)
	return e
}

// Password uses Input.Kind=Password's two 14px slots. Revealing is an
// explicit page-local choice and only ever displays the supplied draft.
func workspaceControlPassword(c *ui.Context, key string, value *string, reveal *bool, disabled bool) ui.Element {
	return workspaceControlPasswordAtHeight(c, key, value, reveal, disabled, workspaceControlHeight)
}

func workspaceControlPasswordAtHeight(c *ui.Context, key string, value *string, reveal *bool, disabled bool, height float32) ui.Element {
	t := c.Theme()
	var input ui.Element
	container := ui.Row(c.Key(key+"-control")).Label("API Key password control").FillWidth().Height(height).Padding(0, 6, 0, 12).Gap(4).
		AlignItems(ui.Center).Disabled(disabled).Children(func() {
		ui.Icon(c, workspaceIcon("key-round")).Label("API Key leading icon").Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).MarginEnd(4).TextColor(t.TextMuted)
		input = kit.StyleFieldText(c, ui.TextInputBase(c.Key(key), value)).Grow(1).MinWidth(0).Height(height).Padding(0)
		if !*reveal {
			input.Password()
		}
		kit.InlineAction(c, icon.Eye, "Toggle API Key visibility", kit.InlineActionProps{
			Key: key + "-reveal", IconLabel: "API Key reveal icon", Tooltip: "显示或隐藏本窗 Key 草稿",
			Selected: *reveal, Disabled: disabled, OnClick: func() { *reveal = !*reveal },
		})
	})
	state := workspaceFieldState(input)
	state.Hovered = state.Hovered || container.Hovered()
	state.Apply(c, container)
	return input
}

func workspaceControlTextArea(c *ui.Context, key string, value *string) ui.Element {
	e := kit.StyleFieldText(c, ui.TextAreaBase(c.Key(key), value)).Padding(12)
	workspaceFieldState(e).Apply(c, e)
	return e
}

func workspaceFieldState(e ui.Element) kit.FieldState {
	return kit.FieldState{Focused: e.FocusVisible(), Editing: e.Focused(), Hovered: e.Hovered(), Disabled: e.IsDisabled()}
}

func paintWorkspaceInputStroke(p *ui.Painter, r ui.Rect, radius float32, t *ui.Theme, border ui.Color, active, hovered bool) {
	kit.FieldState{Focused: active, Hovered: hovered, Invalid: border == t.Danger}.DrawFrame(p, r, radius, t)
}

func workspaceControlInputBorder(e ui.Element, t *ui.Theme, border ui.Color) {
	state := workspaceFieldState(e)
	state.Invalid = border == t.Danger
	e.DrawOver(func(p *ui.Painter, r ui.Rect) {
		state.DrawFrame(p, r, 8, t)
	})
}

func workspaceControlSelect(c *ui.Context, key string, value *string, options []string) ui.Element {
	return workspaceControlSelectAppearance(c, key, value, options, false)
}

// SettingRow uses a compact value trigger; the same native popup/keyboard
// implementation serves ordinary bordered inputs and borderless value rows.
func workspaceControlValueSelect(c *ui.Context, key string, value *string, options []string) ui.Element {
	return workspaceControlSelectAppearance(c, key, value, options, true)
}

func workspaceControlSelectAppearance(c *ui.Context, key string, value *string, options []string, plain bool) ui.Element {
	choices := make([]kit.Option[string], len(options))
	for i, option := range options {
		choices[i] = kit.Option[string]{Value: option, Label: option}
	}
	return kit.Select(c, value, choices, kit.SelectProps{Key: key, Placeholder: *value, Plain: plain})
}
