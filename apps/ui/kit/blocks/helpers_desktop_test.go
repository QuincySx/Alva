//go:build desktop

package blocks

import (
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

func kitInput(c *ui.Context, value *string, title string) {
	kit.Field(c, kit.FieldProps{Title: title, Key: "f-" + title}, func() { kit.Input(c, value, kit.InputProps{Key: "i-" + title}) })
}

var _ = ui.KeyTab
