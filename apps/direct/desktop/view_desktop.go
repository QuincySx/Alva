//go:build desktop

package desktop

import (
	"log/slog"

	"github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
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
	theme.Apply(c, theme.Options{})
	ui.Column(c).Fill().Background(c.Theme().Background).Padding(8).Gap(8).Children(func() {
		ui.Row(c).FillWidth().Height(36).AlignItems(ui.Center).Padding(0, 12).Gap(16).Children(func() {
			ui.Text(c, "ALVA · Direct").Role(ui.RoleHeading).Level(1).FontSize(16).FontWeight(600).Grow(1)
			ui.Text(c, "Temporary session").Focusable().Tooltip("Closing Alva discards this conversation.").FontSize(12).TextColor(c.Theme().TextMuted)
			mode := "LIVE"
			if m.RouteLabel != "" {
				mode = "LIVE · " + m.RouteLabel
			}
			if m.Demo {
				mode = "DEMO · local fixture"
			}
			ui.Text(c, mode).MinWidth(0).Shrink(1).SingleLine().Tooltip(mode).FontSize(12).TextColor(c.Theme().TextMuted)
		})
		ui.Column(c).FillWidth().Grow(1).MinHeight(0).Padding(24).AlignItems(ui.Center).Radius(theme.RadiusCard).Background(c.Theme().Surface).Children(func() {
			ui.Column(c).Fill().MaxWidth(780).Children(func() { v.NativeView.Build(c) })
		})
	})
}
