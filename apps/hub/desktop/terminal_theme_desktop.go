//go:build desktop

package hubdesktop

import (
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// Terminal defaults only. Applications retain their explicit VT colors.
type terminalPalette struct {
	name                          string
	dark                          bool
	paper, ink, cursor, selection ui.Color
}

var terminalPalettes = map[string]terminalPalette{
	"":       {"石墨", true, ui.Hex("#15171D"), ui.Hex("#DDE1E9"), ui.Hex("#BAC2FF"), ui.Hex("#7E96E1")},
	"ocean":  {"深海", true, ui.Hex("#091D2C"), ui.Hex("#D2E8F5"), ui.Hex("#63E1DE"), ui.Hex("#3FAFCA")},
	"forest": {"松林", true, ui.Hex("#10211E"), ui.Hex("#D7E9DC"), ui.Hex("#88EDB7"), ui.Hex("#51BD90")},
	"violet": {"暮紫", true, ui.Hex("#211B30"), ui.Hex("#EBE2FA"), ui.Hex("#E3A6FF"), ui.Hex("#B58AEC")},
	"amber":  {"琥珀", true, ui.Hex("#241C13"), ui.Hex("#F6D49F"), ui.Hex("#FFB955"), ui.Hex("#D39346")},
	"carbon": {"纯黑", true, ui.Hex("#000000"), ui.Hex("#E5E5E5"), ui.Hex("#FFFFFF"), ui.Hex("#A0A3B0")},
	"paper":  {"暖纸", false, ui.Hex("#FBF5E9"), ui.Hex("#393329"), ui.Hex("#9C4B21"), ui.Hex("#E8AD62")},
	"frost":  {"霜白", false, ui.Hex("#F2F6FC"), ui.Hex("#253349"), ui.Hex("#355CC2"), ui.Hex("#86ADE9")},
}

func terminalColors(id string) terminalPalette {
	if pal, ok := terminalPalettes[id]; ok {
		return pal
	}
	return terminalPalettes[""]
}

func (pal terminalPalette) scoped(c *ui.Context, key string) ui.Element {
	t := ui.LightTheme()
	if pal.dark {
		t = ui.DarkTheme()
	}
	t.Font = c.Theme().Font
	t.Background, t.Surface, t.Text, t.Accent = pal.paper, pal.paper, pal.ink, pal.cursor
	t.TextMuted = pal.ink.Mix(pal.paper, .23)
	t.Selection = pal.selection.Alpha(.36)
	t.SurfaceHover, t.SurfacePressed = pal.paper.Mix(pal.ink, .10), pal.paper.Mix(pal.ink, .17)
	t.Border = pal.paper.Mix(pal.ink, .15)
	t.Warning = theme.UI(theme.For(pal.dark).Warning)
	return ui.Themed(c.Key(key), t)
}

func terminalThemePreview(c *ui.Context, pal terminalPalette) {
	ui.Row(c.Key("terminal-preview")).Label("终端预览 · "+pal.name).Height(theme.ControlHeight).MinWidth(0).Shrink(1).Radius(theme.RadiusCtrl).Background(pal.paper).Padding(0, theme.Space2).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "❯").TextColor(pal.cursor).Font(terminalFont).FontSize(theme.FontSizeBody)
		ui.Text(c, "codex").TextColor(pal.ink).Font(terminalFont).FontSize(theme.FontSizeBody).SingleLine().MinWidth(0)
		ui.Box(c).Size(2, 16).Background(pal.cursor)
	})
}
