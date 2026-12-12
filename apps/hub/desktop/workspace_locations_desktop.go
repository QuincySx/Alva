//go:build desktop

package hubdesktop

import (
	"fmt"
	"strconv"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/internal/projectpath"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

type sourceLocation struct {
	path string
	line int
}

func (l sourceLocation) label() string { return fmt.Sprintf("%s:%d", l.path, l.line) }

// Recognize a leading relative path:line[:column] in diagnostics. Neither
// recognition nor rendering opens a path. Every click still goes through Pin.
func diagnosticLocation(text string) (sourceLocation, bool) {
	path, rest, ok := strings.Cut(strings.TrimSpace(text), ":")
	if !ok {
		return sourceLocation{}, false
	}
	path = strings.TrimPrefix(strings.TrimSpace(strings.TrimPrefix(path, "--> ")), "./")
	if path == "." || !projectpath.Valid(path) || !hub.ValidGitReviewPath(path) || strings.IndexFunc(path, unicode.IsControl) >= 0 {
		return sourceLocation{}, false
	}
	n := 0
	for n < len(rest) && rest[n] >= '0' && rest[n] <= '9' {
		n++
	}
	if n == 0 || n < len(rest) && rest[n] != ':' && rest[n] != ' ' && rest[n] != '\t' {
		return sourceLocation{}, false
	}
	line, err := strconv.ParseUint(rest[:n], 10, 31)
	if err != nil || line == 0 {
		return sourceLocation{}, false
	}
	return sourceLocation{path, int(line)}, true
}

func (p *NativePage) buildCommandLocations(c *ui.Context, tab *hub.WorkspaceTab, page *product.WorkspaceCommand) {
	if tab.BranchID != p.detail.Session.ActiveBranchID {
		return
	}
	var locations []sourceLocation
	seen := map[sourceLocation]bool{}
	for _, line := range page.Lines {
		if line.Binary || line.Continued || line.Limited {
			continue
		}
		if loc, ok := diagnosticLocation(line.Text); ok && !seen[loc] {
			locations = append(locations, loc)
			seen[loc] = true
		}
	}
	if len(locations) == 0 {
		return
	}
	id, branch := tab.ID, tab.BranchID
	current := func() bool {
		t := p.workspaceActiveResource()
		return t != nil && t.ID == id && p.resources.page.Command == page && p.detail.Session.ActiveBranchID == branch
	}
	open := func(loc sourceLocation) {
		if current() {
			p.openWorkspaceLine(loc.path, loc.line, current)
		}
	}
	ui.Row(c.Key("locations")).FillWidth().MinWidth(0).AlignItems(ui.Center).Gap(4).Children(func() {
		first := locations[0]
		kit.Button(c, first.label(), kit.ButtonProps{Key: "location", Kind: kit.Ghost, Icon: icon.Code, OnClick: func() { open(first) }}).Label("定位 " + first.label()).Tooltip(first.label()).MinWidth(0).Shrink(1)
		if len(locations) > 1 {
			workspaceFileIconButton(c, icon.ChevronDown, "选择报错位置", kit.IconButtonProps{Key: "more"}).Menu(func(m *ui.Menu) {
				for _, loc := range locations {
					if m.Item(loc.label()).ID(id + "-" + loc.label()).Chosen() {
						open(loc)
					}
				}
			})
		}
	})
}

// Hold a one-shot line request only in the pane that accepted the file.
// A saved tab retains its normal scroll position, never a repeated jump.
func (p *NativePage) revealWorkspaceResource(tab hub.WorkspaceTab, line int) {
	opened := p.openWorkspaceResourceTab(tab, true)
	if opened == nil || opened.Kind != "file" || line < 1 {
		return
	}
	pane := p
	if s := p.workspaceResourceSession(); s != nil {
		for side, group := range s.groups {
			if group.view.Active == opened.ID {
				pane = p.dockReader(side)
				break
			}
		}
	}
	if pane == nil || pane.workspaceActiveResource() == nil || pane.workspaceActiveResource().ID != opened.ID {
		return
	}
	if pane.workspaceFileDiffOpen() {
		pane.toggleWorkspaceFileDiff()
	}
	pane.resources.codeLine = line
	if workspaceFileMarkdown(workspacePreviewPath(opened), pane.resources.page.Body) {
		pane.resources.raw, pane.resources.fileMode = true, 1
	}
}

func (p *NativePage) revealWorkspaceLine() {
	r := &p.resources
	line := r.codeLine
	buf := r.code.Buffer.Snapshot()
	if line > buf.LineCount() || line == buf.LineCount() && r.page.Body.HasMore {
		r.tabNotice = fmt.Sprintf("当前预览未包含第 %d 行", line)
		if !r.page.Body.HasMore || r.page.Body.Limited {
			r.codeLine = 0
		}
		return
	}
	r.codeLine, r.codeScrollPending = 0, false
	r.code.Select(buf.LineStart(line-1), buf.LineEnd(line-1))
}
