//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

func workspaceControlSwitch(c *ui.Context, key string, value *bool, disabled bool) ui.Element {
	return kit.Switch(c, value, key, kit.SwitchProps{Key: key, Disabled: disabled})
}

func workspaceControlCheckbox(c *ui.Context, key string, value *bool, text string) ui.Element {
	return kit.Checkbox(c, value, text, kit.CheckboxProps{Key: key})
}
