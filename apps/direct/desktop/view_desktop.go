// INPUT: Shared chat presentation, MyGo UI and product-owned diagnostic hooks
// OUTPUT: directView with direct-product framing and private diagnostic wiring
// POS: [L6 application] Direct window copy and diagnostics stay outside the shared chat controls.
//go:build desktop

package desktop

import (
	"log/slog"

	"github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/egoist/mygo/ui"
)

type directView struct {
	*chat.NativeView
	diagnosticLog                      *slog.Logger
	diagnosticFrame, diagnosticChanged func()
}

func newDirectView(model *chat.Model) *directView {
	return &directView{NativeView: chat.NewNativeView(model)}
}

func (v *directView) Build(c *ui.Context) {
	if v.diagnosticFrame != nil {
		defer v.diagnosticFrame()
	}
	m := v.Model
	ui.Column(c).Fill().Padding(16).Gap(10).Children(func() {
		ui.Row(c).Gap(12).Children(func() {
			ui.Text(c, "ALVA · Direct").Role(ui.RoleHeading).Level(1).FontSize(20).Bold().Grow(1)
			ui.Text(c, "Temporary session").Focusable().Tooltip("Closing Alva discards this conversation.").FontSize(12).TextColor(c.Theme().TextMuted)
			mode := "LIVE"
			if m.RouteLabel != "" {
				mode = "LIVE · " + m.RouteLabel
			}
			if m.Demo {
				mode = "DEMO · local fixture"
			}
			ui.Text(c, mode).FontSize(12).TextColor(c.Theme().TextMuted)
		})
		v.NativeView.Build(c)
	})
}
