// INPUT: Bounded Git status, shared browser outline and Kit TreeRow.
// OUTPUT: Searchable, collapsible Git change paths with status marks, line counts and diff selection.
// POS: [L7 Hub UI] Projects the last successful review status without opening project files or reading Git from the tree.
//go:build desktop

package hubdesktop

import (
	"fmt"
	"path"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceGitTree struct {
	hidden       bool
	query        string
	files        map[string]hub.GitChangedFile
	all          workspaceChangedTreeOutline
	filtered     workspaceChangedTreeOutline
	matched      string
	searchDone   bool
	openFirst    bool
	focusVisible bool
}

func (t *workspaceGitTree) setFiles(files []hub.GitChangedFile) {
	t.files = make(map[string]hub.GitChangedFile, len(files))
	paths := make([]string, 0, len(files))
	for _, file := range files {
		t.files[file.Path] = file
		paths = append(paths, file.Path)
	}
	t.all.update(paths)
	t.searchDone = false
}

func (t *workspaceGitTree) visibleOutline() *workspaceChangedTreeOutline {
	query := strings.ToLower(strings.TrimSpace(t.query))
	if query == "" {
		t.matched, t.searchDone = "", false
		return &t.all
	}
	if !t.searchDone || query != t.matched {
		var paths []string
		for key, file := range t.files {
			if strings.Contains(strings.ToLower(key), query) || strings.Contains(strings.ToLower(file.OrigPath), query) {
				paths = append(paths, key)
			}
		}
		t.filtered.update(paths)
		if query != t.matched {
			for key := range t.filtered.children {
				t.filtered.outline.Open.Add(key)
			}
			t.filtered.outline.List.Choose(-1)
			t.filtered.outline.List.ScrollTo(0, ui.Start)
		}
		t.matched, t.searchDone = query, true
	}
	return &t.filtered
}

func (p *NativePage) openWorkspaceGitTreeFile(key string, pin bool) {
	s := &p.git
	file, ok := s.tree.files[key]
	if !ok {
		return
	}
	prefer := ""
	if s.selection.Path == key {
		prefer = s.selection.Side
	}
	request := workspaceGitDiffRequest(file, prefer)
	if pin {
		if request.Side != "" {
			p.openWorkspaceGitPinned(request)
		}
		return
	}
	if s.selection != request {
		p.selectWorkspaceGitDiff(request)
	}
}

func (p *NativePage) buildWorkspaceGitTree(c *ui.Context) {
	s, t := &p.git, &p.git.tree
	clear := func() { t.query = "" }
	ui.Row(c.Key("git-tree-search")).FillWidth().Shrink(0).Padding(theme.Space2).Children(func() {
		box := ui.Column(c.Key("git-query-box")).Grow(1).MinWidth(0)
		const fullSearchWidth = 4*theme.FontSizeBody + theme.IconSmall + 3*theme.Space2
		fullSearch := box.Bounds().W >= fullSearchWidth
		placeholder := "筛选"
		var clearButton func()
		if fullSearch {
			placeholder, clearButton = "筛选改动", clear
		}
		box.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
			if (bounds.W >= fullSearchWidth) != fullSearch {
				c.AnimationFrame()
			}
		}).Children(func() {
			query := kit.Input(c, &t.query, kit.InputProps{Label: "Search Git changes", Placeholder: placeholder, Leading: icon.Search,
				Key: "git-tree-query", OnClear: clearButton}).Description("按文件名或相对路径筛选；按 Esc 清除")
			query.OnShortcut(0, ui.KeyEscape, clear)
			query.OnShortcut(0, ui.KeyDown, func() {
				outline := t.visibleOutline()
				if len(outline.roots) > 0 {
					outline.outline.List.Focus(c)
				}
			})
			query.OnSubmit(func() {
				if strings.TrimSpace(t.query) != "" {
					t.openFirst = true
					c.AnimationFrame()
				}
			})
			if query.Changed() && len(t.query) > 256 {
				t.query = toolSearchQuery(t.query[:256])
			}
		})
	})
	outline := t.visibleOutline()
	if hidden := s.status.Hidden(); hidden > 0 {
		note := fmt.Sprintf("还有 %d 个文件未列出", hidden)
		kit.Text(c, note, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "git-tree-limited"}).
			Padding(0, theme.Space2, theme.Space1, theme.Space2).Role(ui.RoleStatus).Tooltip(note)
	}
	if len(outline.roots) == 0 {
		t.openFirst = false
		note := "没有匹配的改动"
		if t.matched == "" {
			note = "没有可显示的改动"
		}
		kit.Text(c, note, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "git-tree-empty"}).
			Padding(theme.Space2).Role(ui.RoleStatus)
		return
	}

	surface := ui.Column(c.Key("git-tree-list-body")).FillWidth().Grow(1).MinHeight(0)
	width := surface.Bounds().W
	surface.DrawOver(func(_ *ui.Painter, bounds ui.Rect) {
		if width != bounds.W {
			c.AnimationFrame()
		}
	})
	toggleFolder := func(key string) {
		if outline.outline.Open.Has(key) {
			outline.outline.Open.Remove(key)
		} else {
			outline.outline.Open.Add(key)
		}
		c.AnimationFrame()
	}
	var list ui.Element
	doubleClicked := false
	surface.Children(func() {
		themed := workspaceBrowserOutlineTheme(c)
		themed.Accent, themed.InactiveAccent = ui.Transparent, ui.Transparent
		ui.Themed(c, &themed).FillWidth().Grow(1).MinHeight(0).Background(ui.Transparent).Children(func() {
			list = ui.Outline(c.Key("git-tree-list"), &outline.outline, outline.roots, func(key string) []string { return outline.children[key] }, func(key string) {
				focused := t.focusVisible && outline.selected >= 0 && outline.selected < outline.outline.Rows() && outline.outline.Item(outline.selected) == key
				if outline.children[key] != nil {
					folder := strings.TrimSuffix(key, "/")
					row := kit.TreeRow(c, path.Base(folder), kit.TreeRowProps{Kind: kit.TreeFolder, Compact: true, Key: "folder", Level: workspaceFileDepth(folder),
						Expanded: outline.outline.Open.Has(key), Focused: focused}).Label("Git change folder " + folder).Tooltip(folder)
					if clicks := row.Clicks(); clicks > 0 {
						for range clicks {
							toggleFolder(key)
						}
						for i := range outline.outline.Rows() {
							if outline.outline.Item(i) == key {
								outline.outline.List.Choose(i)
								outline.outline.List.Focus(c)
								break
							}
						}
					}
					return
				}
				file := t.files[key]
				row := p.buildWorkspaceGitTreeFileRow(c, file, focused, width)
				if row.RowDoubleClicked() {
					doubleClicked = true
					p.openWorkspaceGitTreeFile(key, true)
				} else if row.RowClicked() {
					p.openWorkspaceGitTreeFile(key, false)
				}
			}).Label("Git change paths").FillWidth().Grow(1).MinHeight(0).Padding(0, theme.Space1).FocusRing(false)
		})
	})
	if visible := list.FocusVisible(); visible != t.focusVisible {
		t.focusVisible = visible
		c.AnimationFrame()
	}
	if list.Submitted() && !doubleClicked && outline.selected >= 0 && outline.selected < outline.outline.Rows() {
		key := outline.outline.Item(outline.selected)
		if outline.children[key] != nil {
			toggleFolder(key)
		} else {
			p.openWorkspaceGitTreeFile(key, false)
		}
	}
	if t.openFirst {
		t.openFirst = false
		for i := range outline.outline.Rows() {
			key := outline.outline.Item(i)
			if _, ok := t.files[key]; ok {
				outline.outline.List.Choose(i)
				outline.outline.List.ScrollIntoView(i)
				p.openWorkspaceGitTreeFile(key, false)
				break
			}
		}
	}
}

func workspaceGitFileSide(file hub.GitChangedFile, side string) (hub.GitChange, *hub.GitLineStats) {
	if side == hub.GitDiffStaged || file.Conflicted() {
		return file.Staged, file.StagedStats
	}
	return file.Unstaged, file.UnstagedStats
}

func workspaceGitLineLabels(stats *hub.GitLineStats) (string, string) {
	return fmt.Sprintf("+%d", stats.Added), fmt.Sprintf("−%d", stats.Removed)
}

func workspaceGitLineStats(c *ui.Context, stats *hub.GitLineStats) {
	added, removed := workspaceGitLineLabels(stats)
	kit.Text(c, added, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSuccess, SingleLine: true, Key: "insertions"}).
		Shrink(0).Label(fmt.Sprintf("新增 %d 行", stats.Added))
	kit.Text(c, removed, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, SingleLine: true, Key: "deletions"}).
		Shrink(0).Label(fmt.Sprintf("删除 %d 行", stats.Removed))
}

func (p *NativePage) buildWorkspaceGitTreeFileRow(c *ui.Context, file hub.GitChangedFile, focused bool, width float32) ui.Element {
	s := &p.git
	selected := s.selection.Path == file.Path
	prefer := ""
	if selected {
		prefer = s.selection.Side
	}
	request := workspaceGitDiffRequest(file, prefer)
	change, stats := workspaceGitFileSide(file, request.Side)
	badge, tone := workspaceGitBadge(change)
	side := workspaceGitSideLabel(file, request.Side)
	label := side + " · " + workspaceFileGitChangeName(change)
	if change == hub.GitUntracked {
		label = side
	}
	if file.Conflicted() {
		label = "Git 冲突"
	}
	name := path.Base(file.Path)
	tooltip := file.Path + " · " + label
	if file.OrigPath != "" {
		tooltip = file.OrigPath + " → " + tooltip
	}
	level := workspaceFileDepth(file.Path)
	// Keep the file name legible in narrow cards. The full counts remain
	// available in the tooltip and selected diff.
	showStats := false
	if stats != nil {
		added, removed := workspaceGitLineLabels(stats)
		tooltip += " · " + added + " " + removed
		minimum := float32(110 + min(level, 3)*theme.Space2 + (len(added)+len(removed))*6)
		showStats = width >= minimum
	}
	props := kit.TreeRowProps{Key: "change", Compact: true, Kind: kit.TreeFile, Level: level,
		Selected: selected, Focused: focused, Icon: workspaceFileIcon(name), Trailing: func() {
			if showStats {
				workspaceGitLineStats(c, stats)
			}
			workspaceFileChangeMark(c, workspaceFileChange{Badge: badge, Tone: tone, Label: label}, false, selected)
		}}
	if width < 144 {
		props.Leading = func() {}
	}
	return kit.TreeRow(c, name, props).Label("Open Git change " + file.Path).Description(label).Tooltip(tooltip)
}
