//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/smallpen"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	workspaceSmallPenPanelID   = "right.smallpen"
	workspaceSmallPenPanelName = "设计稿"
	workspaceSmallPenViewKind  = "plugin:smallpen"
)

type workspaceSmallPenPanelState struct {
	tracker workspacePluginAutoOpenTracker

	root    string
	loaded  bool
	loading bool
	saving  bool
	problem string

	packages    []smallpen.PackageSummary
	selectedPkg string
	detail      *smallpen.PackageDetail

	activeTab       int // 0=页面 1=组件 2=令牌 3=批注
	tokenAppearance int // 0=浅色 1=深色
	filter          string

	selectedPage string
	selectedComp string

	reviewTargetKind int // 0=页面 1=组件 2=令牌 3=包
	reviewTarget     string
	reviewDraft      string
	feedbackDraft    string

	listGen      uint64
	detailGen    uint64
	writeGen     uint64
	listCancel   context.CancelFunc
	detailCancel context.CancelFunc

	htmlPreview    *pluginHTMLPreview
	previewHTML    string
	previewKey     string
	previewLoading bool
	previewErr     string
	previewGen     uint64
	previewCancel  context.CancelFunc
}

func (s *workspaceSmallPenPanelState) cancelOps() {
	if s.listCancel != nil {
		s.listCancel()
		s.listCancel = nil
	}
	if s.detailCancel != nil {
		s.detailCancel()
		s.detailCancel = nil
	}
	if s.previewCancel != nil {
		s.previewCancel()
		s.previewCancel = nil
	}
	s.loading = false
	s.previewLoading = false
}

func (s *workspaceSmallPenPanelState) resetWorkspace(root string) {
	s.cancelOps()
	if s.htmlPreview != nil {
		s.htmlPreview.stop()
	}
	s.listGen++
	s.detailGen++
	s.writeGen++
	s.previewGen++
	s.root = root
	s.loaded = false
	s.saving = false
	s.problem = ""
	s.packages = nil
	s.selectedPkg = ""
	s.detail = nil
	s.filter = ""
	s.selectedPage = ""
	s.selectedComp = ""
	s.reviewTarget = ""
	s.reviewDraft = ""
	s.feedbackDraft = ""
	s.previewHTML = ""
	s.previewKey = ""
	s.previewErr = ""
}

type workspaceSmallPenPanel struct {
	host RightPanelHost
}

// BindWorkspaceSmallPenPanel mounts the SmallPen design-package right panel
// strictly against the narrow RightPanelHost capability interface.
func BindWorkspaceSmallPenPanel(host RightPanelHost) RightPanelPlugin {
	return (workspaceSmallPenPanel{host: host}).bindWorkspaceSmallPenPanel().asRightPanelPlugin(workspaceSmallPenPanelID, workspaceSmallPenPanelName)
}

func (p workspaceSmallPenPanel) bindWorkspaceSmallPenPanel() workspacePanel {
	state := &workspaceSmallPenPanelState{
		tracker: workspacePluginAutoOpenTracker{
			kind:  workspaceSmallPenViewKind,
			title: workspaceSmallPenPanelName,
		},
		htmlPreview: p.host.NewHTMLPreview(nil),
	}
	return workspacePanel{
		id:   workspaceSmallPenPanelID,
		name: workspaceSmallPenPanelName,
		entries: []workspacePanelEntry{
			{kind: workspaceSmallPenViewKind, title: workspaceSmallPenPanelName, icon: kiticon.Image},
		},
		views: []workspacePanelView{
			{
				kind:   workspaceSmallPenViewKind,
				icon:   "image",
				reader: true,
				match:  sameWorkspacePanelKind,
				load: func(*hub.WorkspaceTab) {
					p.smallpenEnsureLoaded(state)
				},
				build: func(c *ui.Context, _ *hub.WorkspaceTab) {
					p.buildWorkspaceSmallPenPanel(c, state)
				},
				describe: func(*hub.WorkspaceTab) workspacePanelTab {
					return workspacePanelTab{
						label:   workspaceSmallPenPanelName,
						icon:    "image",
						kitIcon: kiticon.Image,
					}
				},
			},
		},
		observe: func() {
			state.tracker.observe(p.host, func(_ context.Context, root string) (string, error) {
				return smallpen.Digest(root)
			}, func(string) {
				if root := p.host.WorkspaceRoot(); root != "" && state.root == root {
					p.smallpenRefresh(state, root)
				}
			})
		},
		stop: func() {
			state.tracker.stop()
			state.cancelOps()
			if state.htmlPreview != nil {
				state.htmlPreview.stop()
			}
		},
		reset: func(bool) {
			state.tracker.reset("")
			state.resetWorkspace("")
		},
		forget: func(kind string) {
			if kind == "" || kind == workspaceSmallPenViewKind {
				state.tracker.forget()
			}
		},
	}
}

func (p workspaceSmallPenPanel) smallpenEnsureLoaded(s *workspaceSmallPenPanelState) {
	root := p.host.WorkspaceRoot()
	if root != s.root {
		s.resetWorkspace(root)
	}
	if root != "" && !s.loaded && !s.loading {
		p.smallpenRefresh(s, root)
	}
}

func (p workspaceSmallPenPanel) smallpenRefresh(s *workspaceSmallPenPanelState, root string) {
	if root == "" {
		return
	}
	if s.listCancel != nil {
		s.listCancel()
	}
	_, cancel := context.WithCancel(p.host.Context())
	s.listCancel = cancel
	s.listGen++
	gen := s.listGen
	s.loading = true
	s.problem = ""
	go func() {
		pkgs, err := smallpen.Discover(root)
		digest, _ := smallpen.Digest(root)
		p.host.Dispatch(func() {
			cancel()
			if s.listGen != gen || s.root != root {
				return
			}
			s.listCancel = nil
			s.loading = false
			s.loaded = true
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.packages = pkgs
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			if len(pkgs) == 0 {
				s.selectedPkg = ""
				s.detail = nil
				return
			}
			stillExists := false
			for _, pkg := range pkgs {
				if pkg.RelPath == s.selectedPkg {
					stillExists = true
					break
				}
			}
			if !stillExists {
				s.selectedPkg = pkgs[0].RelPath
				s.selectedPage = ""
				s.selectedComp = ""
			}
			p.smallpenLoadDetail(s, root, s.selectedPkg)
		})
	}()
}

func (p workspaceSmallPenPanel) smallpenLoadDetail(s *workspaceSmallPenPanelState, root, pkgRel string) {
	if root == "" || pkgRel == "" {
		return
	}
	if s.detailCancel != nil {
		s.detailCancel()
	}
	_, cancel := context.WithCancel(p.host.Context())
	s.detailCancel = cancel
	s.detailGen++
	gen := s.detailGen
	s.selectedPkg = pkgRel
	s.loading = true
	s.problem = ""
	go func() {
		detail, err := smallpen.Inspect(root, pkgRel)
		p.host.Dispatch(func() {
			cancel()
			if s.detailGen != gen || s.root != root {
				return
			}
			s.detailCancel = nil
			s.loading = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.detail = &detail
			// Sync package summary counts in header list.
			for i := range s.packages {
				if s.packages[i].RelPath == detail.Summary.RelPath {
					s.packages[i] = detail.Summary
					break
				}
			}
			// Keep valid page selection or auto-select first page.
			if len(detail.Pages) > 0 {
				found := false
				for _, pg := range detail.Pages {
					if pg.RelPath == s.selectedPage {
						found = true
						break
					}
				}
				if !found {
					s.selectedPage = detail.Pages[0].RelPath
				}
			} else {
				s.selectedPage = ""
			}
			// Keep valid component selection or auto-select first component.
			if len(detail.Components) > 0 {
				found := false
				for _, comp := range detail.Components {
					if comp.Name == s.selectedComp {
						found = true
						break
					}
				}
				if !found {
					s.selectedComp = detail.Components[0].Name
				}
			} else {
				s.selectedComp = ""
			}
		})
	}()
}

func (p workspaceSmallPenPanel) smallpenInitStarter(s *workspaceSmallPenPanelState) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.saving {
		return
	}
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		summary, err := smallpen.InitStarter(root, "design")
		digest, _ := smallpen.Digest(root)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			s.selectedPkg = summary.RelPath
			p.smallpenRefresh(s, root)
		})
	}()
}

func smallpenReviewKindString(idx int) string {
	switch idx {
	case 0:
		return "page"
	case 1:
		return "component"
	case 2:
		return "token"
	default:
		return "package"
	}
}

func smallpenReviewKindLabel(kind string) string {
	switch kind {
	case "page":
		return "页面"
	case "component":
		return "组件"
	case "token":
		return "令牌"
	default:
		return "包"
	}
}

func (p workspaceSmallPenPanel) smallpenAddReview(s *workspaceSmallPenPanelState) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.selectedPkg == "" || s.saving {
		return
	}
	body := strings.TrimSpace(s.reviewDraft)
	if body == "" {
		s.problem = "请输入批注内容"
		return
	}
	targetKind := smallpenReviewKindString(s.reviewTargetKind)
	target := strings.TrimSpace(s.reviewTarget)
	if target == "" {
		target = s.defaultReviewTarget(targetKind)
	}
	pkgRel := s.selectedPkg
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		_, err := smallpen.AddReview(root, pkgRel, targetKind, target, body, "user")
		digest, _ := smallpen.Digest(root)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			s.reviewDraft = ""
			p.smallpenLoadDetail(s, root, pkgRel)
		})
	}()
}

func (s *workspaceSmallPenPanelState) defaultReviewTarget(kind string) string {
	if s.detail == nil {
		return s.selectedPkg
	}
	switch kind {
	case "page":
		if pg := s.currentPage(); pg != nil {
			if pg.Group != "" {
				return pg.Group + "/" + pg.Name
			}
			return pg.Name
		}
	case "component":
		if comp := s.currentComponent(); comp != nil {
			return comp.Name
		}
	case "token":
		if len(s.detail.Tokens.Light) > 0 {
			return s.detail.Tokens.Light[0].Name
		}
	}
	return s.detail.Summary.Title
}

func (p workspaceSmallPenPanel) smallpenToggleResolve(s *workspaceSmallPenPanelState, id string, resolved bool) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.selectedPkg == "" || id == "" || s.saving {
		return
	}
	pkgRel := s.selectedPkg
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		_, err := smallpen.ResolveReview(root, pkgRel, id, resolved)
		digest, _ := smallpen.Digest(root)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			p.smallpenLoadDetail(s, root, pkgRel)
		})
	}()
}

func (p workspaceSmallPenPanel) smallpenDeleteReview(s *workspaceSmallPenPanelState, id string) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.selectedPkg == "" || id == "" || s.saving {
		return
	}
	pkgRel := s.selectedPkg
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		err := smallpen.DeleteReview(root, pkgRel, id)
		digest, _ := smallpen.Digest(root)
		p.host.Dispatch(func() {
			if s.writeGen != gen || s.root != root {
				return
			}
			s.saving = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if digest != "" {
				s.tracker.markSeen(digest)
			}
			p.smallpenLoadDetail(s, root, pkgRel)
		})
	}()
}

func (s *workspaceSmallPenPanelState) currentPage() *smallpen.PageInfo {
	if s.detail == nil {
		return nil
	}
	for i := range s.detail.Pages {
		if s.detail.Pages[i].RelPath == s.selectedPage {
			return &s.detail.Pages[i]
		}
	}
	return nil
}

func (s *workspaceSmallPenPanelState) currentComponent() *smallpen.ComponentInfo {
	if s.detail == nil {
		return nil
	}
	for i := range s.detail.Components {
		if s.detail.Components[i].Name == s.selectedComp {
			return &s.detail.Components[i]
		}
	}
	return nil
}

func (s *workspaceSmallPenPanelState) openReviewsForTarget(target string) []smallpen.ReviewNote {
	if s.detail == nil {
		return nil
	}
	var out []smallpen.ReviewNote
	for _, r := range s.detail.Reviews {
		if !r.Resolved && (r.Target == target || target == "") {
			out = append(out, r)
		}
	}
	return out
}

func (s *workspaceSmallPenPanelState) packageDisplayName() string {
	if s.detail != nil {
		if s.detail.Summary.Title != "" {
			return s.detail.Summary.Title
		}
		if s.detail.Summary.Name != "" {
			return s.detail.Summary.Name
		}
	}
	return s.selectedPkg
}

func (p workspaceSmallPenPanel) buildWorkspaceSmallPenPanel(c *ui.Context, s *workspaceSmallPenPanelState) {
	root := p.host.WorkspaceRoot()
	t := c.Theme()
	pl := theme.Of(c)

	ui.Column(c.Key("smallpen-panel")).Fill().Background(t.Background).Children(func() {
		if root == "" {
			ui.Column(c.Key("smallpen-no-root")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Padding(theme.Space4).Children(func() {
				kit.Icon(c, kiticon.Image, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "未关联工作区").FontSize(workspaceFontBody).TextColor(t.TextMuted)
			})
			return
		}
		if root != s.root && !s.loading {
			s.resetWorkspace(root)
			p.smallpenRefresh(s, root)
		}

		// Empty workspace state.
		if s.loaded && len(s.packages) == 0 {
			if s.problem != "" {
				ui.Row(c.Key("smallpen-empty-error")).FillWidth().Padding(theme.Space2, theme.Space3).Background(theme.UI(pl.DangerBg)).Children(func() {
					ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.Danger).FillWidth()
				})
			}
			ui.Column(c.Key("smallpen-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space3).Padding(theme.Space4).Children(func() {
				kit.Icon(c, kiticon.Image, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "未找到设计稿").FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
				kit.Button(c, "新建示例设计稿", kit.ButtonProps{
					Key:     "smallpen-init",
					Kind:    kit.Primary,
					Busy:    s.saving,
					OnClick: func() { p.smallpenInitStarter(s) },
				})
			})
			return
		}

		// Header: package selector + stats + refresh.
		ui.Row(c.Key("smallpen-header")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key("smallpen-title-col")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				if len(s.packages) > 1 {
					ui.Row(c.Key("smallpen-pkg-switch")).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
						for _, pkg := range s.packages {
							pkg := pkg
							active := pkg.RelPath == s.selectedPkg
							bg := theme.UI(pl.Subtle)
							fg := theme.UI(pl.Secondary)
							if active {
								bg = theme.UI(pl.AccentSoft)
								fg = theme.UI(pl.Accent)
							}
							label := pkg.Title
							if label == "" {
								label = pkg.Name
							}
							btn := ui.ButtonBase(c.Key("pkg:" + pkg.RelPath)).Label(label).Padding(3, 8).Radius(theme.RadiusSmall).Background(bg).Shrink(0)
							btn.OnClick(func() {
								if pkg.RelPath != s.selectedPkg {
									s.selectedPage = ""
									s.selectedComp = ""
									p.smallpenLoadDetail(s, root, pkg.RelPath)
								}
							})
							btn.Children(func() {
								ui.Text(c, label).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(fg).SingleLine()
							})
						}
					})
				} else {
					title := s.packageDisplayName()
					if title == "" {
						title = workspaceSmallPenPanelName
					}
					ui.Row(c.Key("smallpen-single-title")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
						ui.Text(c, title).FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Shrink(1)
						if s.detail != nil && s.detail.Summary.OpenReviewCount > 0 {
							workspacePluginChip(c, "open-reviews", fmt.Sprintf("%d 待处理", s.detail.Summary.OpenReviewCount), theme.UI(pl.WarningBg), theme.UI(pl.Warning))
						}
					})
				}
				if s.selectedPkg != "" {
					ui.Text(c, s.selectedPkg).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
				}
			})
			kit.IconButton(c, kiticon.Refresh, "刷新设计稿", kit.IconButtonProps{
				Key:  "smallpen-refresh",
				Busy: s.loading,
				OnClick: func() {
					p.smallpenRefresh(s, root)
				},
			})
		})

		// Tab bar.
		ui.Row(c.Key("smallpen-tab-bar")).FillWidth().Padding(0, theme.Space3, theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Segmented(c, &s.activeTab, []string{"页面", "组件", "令牌", "批注"}, kit.SegmentedProps{
				Key:   "smallpen-tabs",
				Label: "设计稿视图",
			})
		})
		ui.Row(c.Key("smallpen-header-divider")).FillWidth().Height(1).Background(t.Border)

		if s.problem != "" {
			ui.Row(c.Key("smallpen-error")).FillWidth().Padding(theme.Space2, theme.Space3).Background(theme.UI(pl.DangerBg)).Children(func() {
				ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.Danger).FillWidth()
			})
		}

		if s.detail == nil {
			label := "正在加载…"
			if !s.loading {
				label = "暂无数据"
			}
			ui.Column(c.Key("smallpen-loading")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(theme.Space4).Children(func() {
				ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
			})
			return
		}

		switch s.activeTab {
		case 0:
			p.buildWorkspaceSmallPenPagesTab(c, s)
		case 1:
			p.buildWorkspaceSmallPenComponentsTab(c, s)
		case 2:
			p.buildWorkspaceSmallPenTokensTab(c, s)
		default:
			p.buildWorkspaceSmallPenReviewsTab(c, s)
		}
	})
}

func (p workspaceSmallPenPanel) smallpenLoadPageHTML(s *workspaceSmallPenPanelState, root, pkgRel, pageRel string, dark bool) {
	if root == "" || pkgRel == "" || pageRel == "" {
		return
	}
	key := fmt.Sprintf("%s|%s|%t", pkgRel, pageRel, dark)
	if key == s.previewKey && (s.previewHTML != "" || s.previewLoading || s.previewErr != "") {
		return
	}
	if s.previewCancel != nil {
		s.previewCancel()
	}
	_, cancel := context.WithCancel(p.host.Context())
	s.previewCancel = cancel
	s.previewGen++
	gen := s.previewGen
	s.previewKey = key
	s.previewLoading = true
	s.previewErr = ""
	s.previewHTML = ""
	go func() {
		doc, err := smallpen.RenderPagePreviewHTML(root, pkgRel, pageRel, dark)
		p.host.Dispatch(func() {
			cancel()
			if s.previewGen != gen || s.root != root {
				return
			}
			s.previewCancel = nil
			s.previewLoading = false
			if err != nil {
				s.previewErr = err.Error()
				return
			}
			s.previewHTML = doc
		})
	}()
}

func (p workspaceSmallPenPanel) buildWorkspaceSmallPenPagesTab(c *ui.Context, s *workspaceSmallPenPanelState) {
	t := c.Theme()
	pl := theme.Of(c)

	ui.Row(c.Key("smallpen-page-filter-row")).FillWidth().Padding(theme.Space2, theme.Space3).AlignItems(ui.Center).Children(func() {
		kit.Input(c, &s.filter, kit.InputProps{
			Key:         "smallpen-page-filter",
			Label:       "筛选页面",
			Placeholder: "筛选页面…",
			Leading:     kiticon.Search,
			OnClear:     func() { s.filter = "" },
		})
	})

	q := strings.ToLower(strings.TrimSpace(s.filter))
	var filtered []smallpen.PageInfo
	for _, pg := range s.detail.Pages {
		if q == "" ||
			strings.Contains(strings.ToLower(pg.Name), q) ||
			strings.Contains(strings.ToLower(pg.Group), q) ||
			strings.Contains(strings.ToLower(pg.Title), q) ||
			strings.Contains(strings.ToLower(pg.Flow), q) {
			filtered = append(filtered, pg)
		}
	}

	// Upper grouped page list.
	ui.Column(c.Key("smallpen-page-list-wrap")).FillWidth().MaxHeight(200).MinHeight(72).Shrink(0).Children(func() {
		ui.Scroll(c.Key("smallpen-page-list-scroll")).Fill().Children(func() {
			ui.Column(c.Key("smallpen-page-list")).FillWidth().Padding(theme.Space1, theme.Space2).Gap(2).Children(func() {
				if len(filtered) == 0 {
					ui.Text(c, "无匹配页面").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Padding(theme.Space2)
					return
				}
				lastGroup := "\x00"
				for _, pg := range filtered {
					pg := pg
					if pg.Group != lastGroup {
						lastGroup = pg.Group
						if pg.Group != "" {
							ui.Text(c, pg.Group).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted).Padding(4, 8, 2)
						}
					}
					active := pg.RelPath == s.selectedPage
					bg := theme.UI(pl.Transparent)
					if active {
						bg = theme.UI(pl.Subtle)
					}
					row := ui.ButtonBase(c.Key("page:" + pg.RelPath)).Label(pg.Name).FillWidth().Padding(5, 8).Radius(theme.RadiusSmall).
						Background(bg).AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
					row.OnClick(func() {
						s.selectedPage = pg.RelPath
					})
					row.Children(func() {
						ui.Text(c, pg.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
							SingleLine().Grow(1).MinWidth(0)
						if pg.Flow != "" {
							workspacePluginChip(c, "flow:"+pg.RelPath, pg.Flow, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
						}
					})
				}
			})
		})
	})
	ui.Row(c.Key("smallpen-page-split")).FillWidth().Height(1).Background(t.Border)

	// Lower structured page inspector.
	pg := s.currentPage()
	ui.Column(c.Key("smallpen-page-inspector")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if pg == nil {
			ui.Column(c.Key("smallpen-page-none")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(theme.Space4).Children(func() {
				ui.Text(c, "选择一个页面").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
			})
			return
		}
		target := pg.Name
		if pg.Group != "" {
			target = pg.Group + "/" + pg.Name
		}
		ui.Scroll(c.Key("smallpen-page-detail-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("smallpen-page-detail")).FillWidth().Padding(theme.Space3).Gap(theme.Space3).Children(func() {
				// Title + metadata chips + 原生 / HTML toggle.
				ui.Column(c.Key("smallpen-page-head")).FillWidth().Gap(theme.Space1).Children(func() {
					title := pg.Name
					if pg.Title != "" && pg.Title != pg.Name {
						title = pg.Name + " · " + pg.Title
					}
					ui.Row(c.Key("smallpen-page-title-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
						ui.Text(c, title).FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
						if s.htmlPreview != nil {
							s.htmlPreview.buildModeToggle(c, "smallpen-html-mode", s.previewHTML)
						}
					})
					ui.Text(c, pg.RelPath).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
					ui.Row(c.Key("smallpen-page-meta")).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
						if pg.Canvas != "" {
							workspacePluginChip(c, "meta-canvas", pg.Canvas, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
						}
						if pg.Flow != "" {
							workspacePluginChip(c, "meta-flow", pg.Flow, theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
						}
						if pg.Viewport != "" {
							workspacePluginChip(c, "meta-vp", pg.Viewport, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
						}
					})
				})

				if s.htmlPreview != nil && s.htmlPreview.modeHTML {
					p.smallpenLoadPageHTML(s, s.root, s.selectedPkg, pg.RelPath, t.Dark)
					if s.previewLoading {
						ui.Text(c, "正在生成离线预览…").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
					} else if s.previewErr != "" {
						ui.Text(c, "HTML 预览不可用："+s.previewErr).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Danger).FillWidth()
					} else if s.previewHTML != "" {
						s.htmlPreview.buildBody(c, "smallpen-html-body", pg.Name, s.previewHTML)
					}
					return
				}

				// Referenced components (sp-use).
				if len(pg.Uses) > 0 {
					ui.Column(c.Key("smallpen-page-uses")).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Text(c, fmt.Sprintf("引用组件 (%d)", len(pg.Uses))).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
						ui.Row(c.Key("smallpen-page-uses-row")).FillWidth().Gap(theme.Space1).Wrap().Children(func() {
							for _, compName := range pg.Uses {
								compName := compName
								btn := ui.ButtonBase(c.Key("jump-comp:" + compName)).Label("组件 " + compName).Padding(2, 7).Radius(theme.RadiusSmall).
									Background(theme.UI(pl.Subtle)).Shrink(0)
								btn.OnClick(func() {
									s.selectedComp = compName
									s.activeTab = 1
								})
								btn.Children(func() {
									ui.Text(c, compName).FontSize(workspaceFontCaption).TextColor(t.Text).SingleLine()
								})
							}
						})
					})
				}

				// data-click links.
				if len(pg.Links) > 0 {
					ui.Column(c.Key("smallpen-page-links")).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Text(c, fmt.Sprintf("交互跳转 (%d)", len(pg.Links))).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
						for i, link := range pg.Links {
							ui.Row(c.Key(fmt.Sprintf("link:%d", i))).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
								kit.Icon(c, kiticon.Link, kit.IconProps{Small: true, Tone: kit.ToneSecondary})
								text := link.Target
								if link.From != "" {
									text = link.From + " → " + link.Target
								}
								ui.Text(c, text).FontSize(workspaceFontCaption).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
								if link.Overlay {
									workspacePluginChip(c, fmt.Sprintf("ov:%d", i), "弹层", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
								}
							})
						}
					})
				}

				// Structural node outline.
				if len(pg.Nodes) > 0 {
					buildSmallPenNodesOutline(c, "page-nodes", pg.Nodes)
				}
			})
		})

		// Quick feedback bar staging to Composer draft.
		ui.Row(c.Key("smallpen-page-feedback-divider")).FillWidth().Height(1).Background(t.Border)
		ui.Row(c.Key("smallpen-page-feedback")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Input(c, &s.feedbackDraft, kit.InputProps{
				Key:         "smallpen-feedback-input",
				Label:       "设计反馈",
				Placeholder: "输入修改意见…",
			})
			kit.Button(c, "发回给 Agent", kit.ButtonProps{
				Key:  "smallpen-page-send-feedback",
				Kind: kit.Secondary,
				OnClick: func() {
					msg := smallpen.FormatFeedback(s.packageDisplayName(), target, s.openReviewsForTarget(target), s.feedbackDraft)
					if p.host.StageDraft(msg) {
						s.feedbackDraft = ""
					}
				},
			})
		})
	})
}

func (p workspaceSmallPenPanel) buildWorkspaceSmallPenComponentsTab(c *ui.Context, s *workspaceSmallPenPanelState) {
	t := c.Theme()
	pl := theme.Of(c)

	ui.Row(c.Key("smallpen-comp-filter-row")).FillWidth().Padding(theme.Space2, theme.Space3).AlignItems(ui.Center).Children(func() {
		kit.Input(c, &s.filter, kit.InputProps{
			Key:         "smallpen-comp-filter",
			Label:       "筛选组件",
			Placeholder: "筛选组件…",
			Leading:     kiticon.Search,
			OnClear:     func() { s.filter = "" },
		})
	})

	q := strings.ToLower(strings.TrimSpace(s.filter))
	var filtered []smallpen.ComponentInfo
	for _, comp := range s.detail.Components {
		if q == "" || strings.Contains(strings.ToLower(comp.Name), q) {
			filtered = append(filtered, comp)
		}
	}

	// Upper component list.
	ui.Column(c.Key("smallpen-comp-list-wrap")).FillWidth().MaxHeight(200).MinHeight(72).Shrink(0).Children(func() {
		ui.Scroll(c.Key("smallpen-comp-list-scroll")).Fill().Children(func() {
			ui.Column(c.Key("smallpen-comp-list")).FillWidth().Padding(theme.Space1, theme.Space2).Gap(2).Children(func() {
				if len(filtered) == 0 {
					ui.Text(c, "无匹配组件").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Padding(theme.Space2)
					return
				}
				for _, comp := range filtered {
					comp := comp
					active := comp.Name == s.selectedComp
					bg := theme.UI(pl.Transparent)
					if active {
						bg = theme.UI(pl.Subtle)
					}
					row := ui.ButtonBase(c.Key("comp:" + comp.Name)).Label(comp.Name).FillWidth().Padding(5, 8).Radius(theme.RadiusSmall).
						Background(bg).AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
					row.OnClick(func() {
						s.selectedComp = comp.Name
					})
					row.Children(func() {
						ui.Text(c, comp.Name).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
							SingleLine().Grow(1).MinWidth(0)
						if len(comp.Variants) > 0 {
							workspacePluginChip(c, "vc:"+comp.Name, fmt.Sprintf("%d 变体", len(comp.Variants)), theme.UI(pl.Subtle), theme.UI(pl.Secondary))
						}
					})
				}
			})
		})
	})
	ui.Row(c.Key("smallpen-comp-split")).FillWidth().Height(1).Background(t.Border)

	// Lower component inspector.
	comp := s.currentComponent()
	ui.Column(c.Key("smallpen-comp-inspector")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if comp == nil {
			ui.Column(c.Key("smallpen-comp-none")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(theme.Space4).Children(func() {
				ui.Text(c, "选择一个组件").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
			})
			return
		}
		ui.Scroll(c.Key("smallpen-comp-detail-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("smallpen-comp-detail")).FillWidth().Padding(theme.Space3).Gap(theme.Space3).Children(func() {
				ui.Row(c.Key("smallpen-comp-head")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					ui.Column(c.Key("smallpen-comp-head-text")).Grow(1).MinWidth(0).Gap(2).Children(func() {
						ui.Text(c, comp.Name).FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
						ui.Text(c, comp.RelPath).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
					})
					kit.Button(c, "发回给 Agent", kit.ButtonProps{
						Key:  "smallpen-comp-send-feedback",
						Kind: kit.Secondary,
						OnClick: func() {
							msg := smallpen.FormatFeedback(s.packageDisplayName(), comp.Name, s.openReviewsForTarget(comp.Name), s.feedbackDraft)
							if p.host.StageDraft(msg) {
								s.feedbackDraft = ""
							}
						},
					})
				})

				if len(comp.Props) > 0 {
					ui.Column(c.Key("smallpen-comp-props")).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Text(c, fmt.Sprintf("属性 (%d)", len(comp.Props))).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
						for _, pr := range comp.Props {
							ui.Row(c.Key("prop:" + pr.Name)).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Wrap().Children(func() {
								kit.Text(c, pr.Name, kit.TextProps{Role: kit.RoleMono, SingleLine: true}).FontSize(workspaceFontCaption).TextColor(t.Text)
								for _, val := range pr.Values {
									workspacePluginChip(c, "pv:"+pr.Name+":"+val, val, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
								}
							})
						}
					})
				}

				if len(comp.Variants) > 0 {
					ui.Column(c.Key("smallpen-comp-variants")).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Text(c, fmt.Sprintf("变体 (%d)", len(comp.Variants))).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
						for i, v := range comp.Variants {
							kit.Text(c, v, kit.TextProps{Role: kit.RoleMono, Key: fmt.Sprintf("var:%d", i)}).FontSize(workspaceFontCaption).TextColor(t.Text).FillWidth()
						}
					})
				}

				if len(comp.Uses) > 0 {
					ui.Column(c.Key("smallpen-comp-uses")).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Text(c, "嵌套组件").FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
						ui.Row(c.Key("smallpen-comp-uses-row")).FillWidth().Gap(theme.Space1).Wrap().Children(func() {
							for _, u := range comp.Uses {
								u := u
								btn := ui.ButtonBase(c.Key("cuse:" + u)).Label("组件 " + u).Padding(2, 7).Radius(theme.RadiusSmall).
									Background(theme.UI(pl.Subtle)).Shrink(0)
								btn.OnClick(func() { s.selectedComp = u })
								btn.Children(func() {
									ui.Text(c, u).FontSize(workspaceFontCaption).TextColor(t.Text).SingleLine()
								})
							}
						})
					})
				}

				if len(comp.Nodes) > 0 {
					buildSmallPenNodesOutline(c, "comp-nodes", comp.Nodes)
				}
			})
		})
	})
}

func (p workspaceSmallPenPanel) buildWorkspaceSmallPenTokensTab(c *ui.Context, s *workspaceSmallPenPanelState) {
	t := c.Theme()
	pl := theme.Of(c)

	ui.Row(c.Key("smallpen-token-controls")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		kit.Segmented(c, &s.tokenAppearance, []string{"浅色", "深色"}, kit.SegmentedProps{
			Key:   "smallpen-appearance",
			Label: "令牌外观",
		})
		kit.Input(c, &s.filter, kit.InputProps{
			Key:         "smallpen-token-filter",
			Label:       "筛选令牌",
			Placeholder: "筛选令牌…",
			Leading:     kiticon.Search,
			OnClear:     func() { s.filter = "" },
		})
	})

	tokens := s.detail.Tokens.Light
	if s.tokenAppearance == 1 {
		tokens = s.detail.Tokens.Dark
	}
	q := strings.ToLower(strings.TrimSpace(s.filter))

	ui.Scroll(c.Key("smallpen-tokens-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("smallpen-tokens-list")).FillWidth().Padding(theme.Space1, theme.Space3, theme.Space3).Gap(4).Children(func() {
			shown := 0
			for _, tok := range tokens {
				if q != "" && !strings.Contains(strings.ToLower(tok.Name), q) && !strings.Contains(strings.ToLower(tok.Value), q) && !strings.Contains(strings.ToLower(tok.Category), q) {
					continue
				}
				shown++
				buildSmallPenTokenRow(c, "tok", tok, t, pl)
			}
			if shown == 0 {
				ui.Text(c, "无匹配令牌").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Padding(theme.Space2)
			}

			if len(s.detail.Tokens.ViewportOverrides) > 0 {
				keys := make([]string, 0, len(s.detail.Tokens.ViewportOverrides))
				for vp := range s.detail.Tokens.ViewportOverrides {
					keys = append(keys, vp)
				}
				sort.Strings(keys)
				for _, vp := range keys {
					vpTokens := s.detail.Tokens.ViewportOverrides[vp]
					var matched []smallpen.Token
					for _, tok := range vpTokens {
						if q == "" || strings.Contains(strings.ToLower(tok.Name), q) || strings.Contains(strings.ToLower(tok.Value), q) {
							matched = append(matched, tok)
						}
					}
					if len(matched) == 0 {
						continue
					}
					ui.Text(c, "视口覆盖 · "+vp).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted).Padding(theme.Space2, 0, 2)
					for _, tok := range matched {
						buildSmallPenTokenRow(c, "vp:"+vp, tok, t, pl)
					}
				}
			}
		})
	})
}

func buildSmallPenTokenRow(c *ui.Context, prefix string, tok smallpen.Token, t *ui.Theme, pl theme.Palette) {
	ui.Row(c.Key(prefix+":"+tok.Name)).FillWidth().Padding(5, 6).Radius(theme.RadiusSmall).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
		if r, g, b, a, ok := smallpen.ParseHexColor(tok.Value); ok {
			ui.Box(c.Key("swatch:" + prefix + ":" + tok.Name)).Size(18, 18).Radius(4).Shrink(0).
				Background(theme.UI(theme.Color{R: r, G: g, B: b, A: a})).Border(1, t.Border)
		} else {
			workspacePluginChip(c, "cat:"+prefix+":"+tok.Name, tok.Category, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
		}
		kit.Text(c, tok.Name, kit.TextProps{Role: kit.RoleMono, SingleLine: true}).FontSize(workspaceFontCaption).TextColor(t.Text).Grow(1).MinWidth(0)
		kit.Text(c, tok.Value, kit.TextProps{Role: kit.RoleMono, SingleLine: true}).FontSize(workspaceFontCaption).FontFeatures("tnum").TextColor(t.TextMuted).Shrink(0)
	})
}

func (p workspaceSmallPenPanel) buildWorkspaceSmallPenReviewsTab(c *ui.Context, s *workspaceSmallPenPanelState) {
	t := c.Theme()
	pl := theme.Of(c)

	// Add review form.
	ui.Column(c.Key("smallpen-review-form")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).Children(func() {
		kit.Segmented(c, &s.reviewTargetKind, []string{"按页面", "按组件", "按令牌", "整个包"}, kit.SegmentedProps{
			Key:   "smallpen-review-kind",
			Label: "批注对象类型",
		})
		kit.Input(c, &s.reviewTarget, kit.InputProps{
			Key:         "smallpen-review-target",
			Label:       "批注目标",
			Placeholder: s.defaultReviewTarget(smallpenReviewKindString(s.reviewTargetKind)),
		})
		ui.Row(c.Key("smallpen-review-input-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Input(c, &s.reviewDraft, kit.InputProps{
				Key:         "smallpen-review-body",
				Label:       "批注内容",
				Placeholder: "输入批注内容…",
			})
			kit.Button(c, "添加批注", kit.ButtonProps{
				Key:     "smallpen-review-add",
				Kind:    kit.Primary,
				Busy:    s.saving,
				OnClick: func() { p.smallpenAddReview(s) },
			})
		})
	})
	ui.Row(c.Key("smallpen-review-divider")).FillWidth().Height(1).Background(t.Border)

	// Review list.
	ui.Scroll(c.Key("smallpen-reviews-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("smallpen-reviews-list")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).Children(func() {
			if len(s.detail.Reviews) == 0 {
				ui.Text(c, "暂无批注").FontSize(workspaceFontCaption).TextColor(t.TextMuted).Padding(theme.Space2)
				return
			}
			for _, note := range s.detail.Reviews {
				note := note
				ui.Column(c.Key("rev:"+note.ID)).FillWidth().Padding(theme.Space2, theme.Space3).Radius(theme.RadiusSmall).
					Background(theme.UI(pl.Subtle)).Gap(theme.Space1).Children(func() {
					ui.Row(c.Key("rev-head:"+note.ID)).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
						if note.Resolved {
							workspacePluginChip(c, "st:"+note.ID, "已解决", theme.UI(pl.SuccessBg), theme.UI(pl.Success))
						} else {
							workspacePluginChip(c, "st:"+note.ID, "待处理", theme.UI(pl.WarningBg), theme.UI(pl.Warning))
						}
						targetLabel := smallpenReviewKindLabel(note.TargetKind) + " · " + note.Target
						ui.Text(c, targetLabel).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
							SingleLine().Grow(1).MinWidth(0)
					})
					ui.Text(c, note.Body).FontSize(workspaceFontBody).LineHeight(1.45).TextColor(t.Text).FillWidth()
					ui.Row(c.Key("rev-actions:"+note.ID)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Justify(ui.End).Children(func() {
						toggleLabel := "解决"
						if note.Resolved {
							toggleLabel = "重开"
						}
						kit.Button(c, toggleLabel, kit.ButtonProps{
							Key:      "resolve:" + note.ID,
							Kind:     kit.Ghost,
							Disabled: s.saving,
							OnClick: func() {
								p.smallpenToggleResolve(s, note.ID, !note.Resolved)
							},
						})
						kit.Button(c, "删除", kit.ButtonProps{
							Key:      "delete:" + note.ID,
							Kind:     kit.Danger,
							Disabled: s.saving,
							OnClick: func() {
								p.smallpenDeleteReview(s, note.ID)
							},
						})
						kit.Button(c, "发回给 Agent", kit.ButtonProps{
							Key:  "send:" + note.ID,
							Kind: kit.Secondary,
							OnClick: func() {
								msg := smallpen.FormatFeedback(s.packageDisplayName(), note.Target, nil, note.Body)
								p.host.StageDraft(msg)
							},
						})
					})
				})
			}
		})
	})
}

func buildSmallPenNodesOutline(c *ui.Context, key string, nodes []smallpen.NodeInfo) {
	t := c.Theme()
	ui.Column(c.Key(key)).FillWidth().Gap(2).Children(func() {
		ui.Text(c, fmt.Sprintf("结构大纲 (%d)", len(nodes))).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
		limit := len(nodes)
		if limit > 80 {
			limit = 80
		}
		for i := 0; i < limit; i++ {
			n := nodes[i]
			indent := float32(n.Depth * 10)
			if indent > 48 {
				indent = 48
			}
			label := n.Name
			if label == "" && n.Component != "" {
				label = "<" + n.Component + ">"
			}
			if label == "" {
				label = n.Tag
			}
			if n.Text != "" && n.Text != label {
				label += " — " + n.Text
			}
			ui.Row(c.Key(fmt.Sprintf("%s:%d", key, i))).FillWidth().Padding(1, 0, 1, indent).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
				kit.Text(c, n.Tag, kit.TextProps{Role: kit.RoleMono, SingleLine: true}).FontSize(11).TextColor(t.TextMuted).Shrink(0)
				ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
			})
		}
	})
}
