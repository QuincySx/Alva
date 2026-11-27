// INPUT: Alva Kit theme palette and pinned Lucide SVGs from the canonical design.
// OUTPUT: Workspace icons and semantic surface roles for native controls.
// POS: [L7 Hub UI] Preserves source geometry and font metrics without per-label or per-icon offsets.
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

//go:embed assets/lucide/*.svg assets/lucide/LICENSE assets/provenance.json
var workspaceAssets embed.FS

var workspaceIcons = sync.OnceValue(func() map[string]*ui.SVG {
	files, err := fs.Glob(workspaceAssets, "assets/lucide/*.svg")
	if err != nil {
		panic(err)
	}
	icons := make(map[string]*ui.SVG, len(files))
	for _, file := range files {
		data, err := workspaceAssets.ReadFile(file)
		if err != nil {
			panic(err)
		}
		icons[strings.TrimSuffix(path.Base(file), ".svg")] = ui.MustParseSVG(data)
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
