//go:build desktop

package hubdesktop

import (
	"embed"
	"io/fs"
	"path"
	"strings"
	"sync"

	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

//go:embed assets/lucide/*.svg assets/lucide/LICENSE assets/brands/*.svg assets/brands/LICENSE assets/provenance.json
var workspaceAssets embed.FS

var workspaceIcons = sync.OnceValue(func() map[string]*ui.SVG {
	icons := map[string]*ui.SVG{
		"new-conversation": ui.MustParseSVG([]byte(`<svg xmlns="http://www.w3.org/2000/svg" viewBox="0 0 24 24" stroke="currentColor" stroke-width="2" fill="none" stroke-linejoin="round" stroke-linecap="round"><path d="M6 4h12a3 3 0 0 1 3 3v9a3 3 0 0 1-3 3H8l-5 3V7a3 3 0 0 1 3-3Z"/><path d="M12 8v7M8.5 11.5h7"/></svg>`)),
	}
	for _, spec := range []struct{ glob, prefix string }{
		{"assets/lucide/*.svg", ""},
		{"assets/brands/*.svg", "brand:"},
	} {
		files, err := fs.Glob(workspaceAssets, spec.glob)
		if err != nil {
			panic(err)
		}
		for _, file := range files {
			data, err := workspaceAssets.ReadFile(file)
			if err != nil {
				panic(err)
			}
			icons[spec.prefix+strings.TrimSuffix(path.Base(file), ".svg")] = ui.MustParseSVG(data)
		}
	}
	return icons
})

func workspaceIcon(name string) *ui.SVG {
	icon, ok := workspaceIcons()[name]
	if !ok {
		panic("unknown workspace icon: " + name)
	}
	return icon
}

func workspaceBrandIconName(brand, fallback string) string {
	if brand != "" {
		if _, ok := workspaceIcons()["brand:"+brand]; ok {
			return "brand:" + brand
		}
	}
	return fallback
}

func brandAvatar(c *ui.Context, brand, fallbackName string, size float32) {
	iconName := workspaceBrandIconName(brand, "")
	if iconName == "" {
		connectionAvatar(c, fallbackName, size)
		return
	}
	t := c.Theme()
	glyph := size * 0.58
	ui.Box(c).Size(size, size).Shrink(0).Radius(8).Background(workspacePalette(c).subtle).AlignItems(ui.Center).Justify(ui.Center).
		DrawOver(func(painter *ui.Painter, r ui.Rect) { painter.Stroke(r, t.Border, 8, 1) }).Children(func() {
		ui.Icon(c, workspaceIcon(iconName)).Size(glyph, glyph).TextColor(t.Text)
	})
}

type workspaceColors struct{ subtle, hover, selection, controlBorder, dangerBg, scrim ui.Color }

func workspacePalette(c *ui.Context) workspaceColors {
	p := theme.Of(c)
	return workspaceColors{
		subtle:        theme.UI(p.Subtle),
		hover:         theme.UI(p.Hover),
		selection:     theme.UI(p.AccentSoft),
		controlBorder: theme.UI(p.ControlBorder),
		dangerBg:      theme.UI(p.DangerBg),
		scrim:         theme.UI(p.Scrim),
	}
}

// workspacePressFill returns the calm pressed fill paired with workspacePalette(c).hover.
func workspacePressFill(c *ui.Context) ui.Color {
	t := c.Theme()
	if t.Dark {
		return workspacePalette(c).hover.Mix(t.Text, .08)
	}
	return workspacePalette(c).hover.Mix(t.Text, .06)
}

// workspaceToolbarHoverFill returns one calm Rex-style neutral hover fill that
// reads consistently over Canvas, Sidebar, Surface, and Composer backgrounds
// without inverting contrast.
func workspaceToolbarHoverFill(c *ui.Context) ui.Color {
	t := c.Theme()
	if t.Dark {
		return t.Text.Alpha(.08)
	}
	return t.Text.Alpha(.065)
}

// workspaceToolbarPressFill returns the calm pressed fill paired with workspaceToolbarHoverFill.
func workspaceToolbarPressFill(c *ui.Context) ui.Color {
	t := c.Theme()
	if t.Dark {
		return t.Text.Alpha(.13)
	}
	return t.Text.Alpha(.11)
}
