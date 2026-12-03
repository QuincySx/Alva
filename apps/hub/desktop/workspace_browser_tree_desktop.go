// INPUT: Relative paths selected by the file index or Git status, shared Kit row tokens, and native outline state.
// OUTPUT: A floating file-tree card, sorted path hierarchy and collapsible changed-files browser.
// POS: [L7 Hub UI] Shares file navigation presentation without coupling filesystem reads to Git writes.
//go:build desktop

package hubdesktop

import (
	"path"
	"slices"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func workspaceBrowserTreeCard(c *ui.Context, key, label string, configure func(ui.Element) ui.Element, content func()) {
	ui.Column(c.Key(key+"-slot")).WidthPercent(36).MinWidth(116).MaxWidth(theme.SizeNavigation).Shrink(0).MinHeight(0).
		Margin(0, workspaceRegionGap, workspaceRegionGap, 0).Children(func() {
		panel := workspaceAuxiliarySurface(c, key, label).FillWidth().MinHeight(0).Clip()
		if configure != nil {
			panel = configure(panel)
		}
		panel.Children(content)
	})
}

func workspaceBrowserOutlineTheme(c *ui.Context) ui.Theme {
	themed := *c.Theme()
	pl := theme.Of(c)
	themed.Accent, themed.InactiveAccent = theme.UI(pl.Border), theme.UI(pl.Border)
	themed.AccentText, themed.SurfaceHover, themed.Radius = theme.UI(pl.Text), theme.UI(pl.Hover), theme.RadiusSmall
	return themed
}

// Directory keys end in a slash: Git may report both a deleted file "src"
// and a new child "src/main.go" in the same snapshot.
func workspaceChangedTreePaths(paths []string) ([]string, map[string][]string) {
	children := make(map[string][]string)
	seen := make(map[string]bool)
	for _, file := range paths {
		for key := file; key != "" && !seen[key]; {
			seen[key] = true
			parent, _ := path.Split(strings.TrimSuffix(key, "/"))
			children[parent] = append(children[parent], key)
			key = parent
		}
	}
	for _, items := range children {
		slices.SortFunc(items, func(a, b string) int {
			aDir, bDir := strings.HasSuffix(a, "/"), strings.HasSuffix(b, "/")
			switch {
			case aDir && !bDir:
				return -1
			case !aDir && bDir:
				return 1
			default:
				return strings.Compare(a, b)
			}
		})
	}
	roots := children[""]
	delete(children, "")
	return roots, children
}

type workspaceChangedTreeOutline struct {
	outline  ui.OutlineState[string]
	roots    []string
	children map[string][]string
	selected int
}

func (t *workspaceChangedTreeOutline) update(paths []string) {
	roots, children := workspaceChangedTreePaths(paths)
	// Keep user-collapsed branches across status refreshes.
	for key := range children {
		if t.children[key] == nil {
			t.outline.Open.Add(key)
		}
	}
	for key := range t.children {
		if children[key] == nil {
			t.outline.Open.Remove(key)
		}
	}
	t.roots, t.children = roots, children
	if t.outline.List.Selected == nil {
		t.selected = -1
		t.outline.List.Selected = &t.selected
		t.outline.Prefix = func(ui.OutlineRow) {}
		t.outline.List.Label = func(i int) string { return path.Base(t.outline.Item(i)) }
	}
	t.outline.Generation++
}

func (p *NativePage) buildWorkspaceChangedFilesTree(c *ui.Context, tab *hub.WorkspaceTab, tree *workspaceFileTree, activePath string) {
	t := &tree.changesTree
	activate := func(key string, pin bool) {
		if t.children[key] != nil {
			if t.outline.Open.Has(key) {
				t.outline.Open.Remove(key)
			} else {
				t.outline.Open.Add(key)
			}
			c.AnimationFrame()
			return
		}
		p.selectWorkspaceTreeFile(tab, tree, key, pin)
	}
	themed := workspaceBrowserOutlineTheme(c)
	// The reading selection follows the preview. Keyboard focus may move
	// independently, including onto a folder or away from a clean file.
	themed.Accent, themed.InactiveAccent = ui.Transparent, ui.Transparent
	var outline ui.Element
	double := false
	ui.Themed(c, &themed).FillWidth().Grow(1).MinHeight(0).Background(ui.Transparent).Children(func() {
		outline = ui.Outline(c.Key("files-changed-tree"), &t.outline, t.roots, func(key string) []string { return t.children[key] }, func(key string) {
			dir := t.children[key] != nil
			relative := strings.TrimSuffix(key, "/")
			selected := !dir && key == activePath
			focused := t.selected >= 0 && t.selected < t.outline.Rows() && t.outline.Item(t.selected) == key && tree.changesFocusVisible
			props := kit.TreeRowProps{Key: "row", Kind: kit.TreeFile, Compact: true, Selected: selected, Focused: focused, Level: workspaceFileDepth(relative), Icon: workspaceFileIcon(relative)}
			if dir {
				props.Kind, props.Expanded = kit.TreeFolder, t.outline.Open.Has(key)
			}
			change := p.workspaceFileChange(relative, dir)
			if change.Badge != "" {
				props.Trailing = func() { workspaceFileChangeMark(c, change, dir, selected) }
			}
			row := kit.TreeRow(c, path.Base(relative), props).Label("Open resource " + relative).Tooltip(relative)
			if dir {
				if clicks := row.Clicks(); clicks > 0 {
					for range clicks {
						activate(key, false)
					}
					for i := range t.outline.Rows() {
						if t.outline.Item(i) == key {
							t.outline.List.Choose(i)
							t.outline.List.Focus(c)
							break
						}
					}
				}
			} else {
				if row.RowClicked() {
					activate(key, false)
				}
				if row.RowDoubleClicked() {
					double = true
					activate(key, true)
				}
			}
			row.ContextMenu(func(m *ui.Menu) { p.buildWorkspaceFileMenu(c, m, relative) })
		}).Label("Changed project files tree").FillWidth().Grow(1).MinHeight(0).Padding(0, theme.Space1).FocusRing(false)
	})
	if now := outline.FocusVisible(); tree.changesFocusVisible != now {
		tree.changesFocusVisible = now
		c.AnimationFrame()
	}
	if tree.changesActive != activePath {
		tree.changesActive = activePath
		for i := range t.outline.Rows() {
			if t.outline.Item(i) == activePath {
				t.outline.List.Choose(i)
				t.outline.List.ScrollIntoView(i)
				break
			}
		}
	}
	if outline.Submitted() && !double && t.selected >= 0 && t.selected < t.outline.Rows() {
		activate(t.outline.Item(t.selected), false)
	}
}
