//go:build desktop

package hubdesktop

import (
	"context"
	"fmt"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceAutomationIndexState struct {
	items   []hub.Automation
	loading bool
	problem string
	epoch   uint64
	cancel  context.CancelFunc
	list    ui.ListState
}

func (v *workspaceAutomationIndexState) empty() bool {
	return !v.loading && v.problem == "" && len(v.items) == 0
}

func (p *NativePage) openWorkspaceAutomations() {
	if p.busy || p.paneBusy {
		return
	}
	p.setPane("automation-index")
	p.refreshWorkspaceAutomationIndex()
}

func (p *NativePage) refreshWorkspaceAutomationIndex() {
	v := &p.workspaceAutomationIndex
	if v.cancel != nil {
		v.cancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	v.cancel, v.loading, v.problem = cancel, true, ""
	v.epoch++
	epoch := v.epoch
	go func() {
		defer cancel()
		items, err := p.api().BrowseAutomations(ctx)
		p.dispatch(func() {
			if p.workspaceAutomationIndex.epoch != epoch {
				return
			}
			v.cancel, v.loading = nil, false
			if err != nil {
				v.problem = err.Error()
				return
			}
			v.items = items
		})
	}()
}

func (p *NativePage) buildWorkspaceAutomationIndex(c *ui.Context) bool {
	if p.pane != "automation-index" {
		return false
	}
	v := &p.workspaceAutomationIndex
	divider := c.Theme().Border.Alpha(.55)
	ui.Column(c.Key("workspace-automation-index")).Label("Automation workspace").FillWidth().Grow(1).MinHeight(0).Gap(0).Children(func() {
		empty := v.empty()
		newPlan := func() {
			workspaceControlAction(c, "automation-index-new", "新建自动化", "plus", "primary", false, func() {
				p.openWorkspaceSessionChooser("automation")
			}, p.api().Automations() == nil || p.busy || p.paneBusy).Label("Choose task for new automation").AlignSelf(ui.Center)
		}
		ui.Row(c.Key("automation-index-header")).FillWidth().Height(workspaceBotHeaderHeight).Shrink(0).
			Padding(0, theme.Space6).Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
			ui.Row(c.Key("automation-title-group")).Gap(theme.Space2).AlignItems(ui.Center).Grow(1).MinWidth(0).Children(func() {
				kit.Text(c, "自动化", kit.TextProps{Role: kit.RoleHeading, Strong: true, SingleLine: true, Key: "title"}).Shrink(0)
				if !v.loading && v.problem == "" {
					kit.Text(c, fmt.Sprintf("%d", len(v.items)), kit.TextProps{Role: kit.RoleMono, Tone: kit.ToneSecondary, SingleLine: true, Key: "count"})
				}
			})
			ui.Row(c.Key("automation-actions")).Gap(theme.Space2).AlignItems(ui.Center).Shrink(0).Children(func() {
				workspaceIconAction(c, "automation-index-refresh", "刷新", "refresh-cw").
					Label("Refresh automation index").Tooltip("刷新").Disabled(v.loading).OnClick(p.refreshWorkspaceAutomationIndex)
				if !empty {
					newPlan()
				}
			})
		})

		ui.Column(c.Key("automation-index-viewport")).FillWidth().Grow(1).MinHeight(0).AlignItems(ui.Center).Padding(theme.Space2, theme.Space6, theme.Space6).Children(func() {
			ui.Column(c.Key("automation-index-body")).FillWidth().Grow(1).MinHeight(0).MaxWidth(680).Gap(theme.Space4).Children(func() {
				if v.loading {
					p.workspaceLoadingIcon(c, 16, c.Theme().TextMuted)
					return
				}
				if v.problem != "" {
					ui.Text(c, v.problem).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(c.Theme().Danger)
					return
				}
				if empty {
					kit.EmptyState(c, kit.EmptyStateProps{
						Icon:  kiticon.Calendar,
						Title: "还没有自动化",
						Key:   "automation-empty", Action: newPlan,
					}).Grow(1).Label("还没有自动化").Role(ui.RoleStatus)
					return
				}
				v.list.Key = func(i int) any { return v.items[i].ID }
				v.list.Label = func(i int) string { return v.items[i].Title }
				ui.List(c.Key("automation-index-list"), &v.list, len(v.items)).Label("Saved automations").FillWidth().Grow(1).MinHeight(0).Gap(0).Rows(func(row ui.ListRow) {
					item := v.items[row.Index]
					button := ui.ButtonBase(row.Context.Key(item.ID)).Label("Manage automation "+item.ID).FillWidth().
						Padding(theme.Space3, theme.Space1).Gap(theme.Space3).
						AlignItems(ui.Center).TextColor(c.Theme().Text).
						Disabled(p.busy || p.paneBusy).
						DrawOver(func(pt *ui.Painter, r ui.Rect) {
							pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, divider, 0)
						}).OnClick(func() { p.openWorkspaceSessionChooserForSession("automation", item.SessionID) })
					if button.Hovered() {
						button.Background(workspacePalette(c).subtle.Alpha(.55))
					}
					button.Children(func() {
						ui.Column(row.Context.Key("summary")).Grow(1).MinWidth(0).Gap(theme.Space1).Children(func() {
							kit.Text(row.Context, item.Title, kit.TextProps{Strong: true, SingleLine: true, Key: "name"})
							kit.Text(row.Context, automationTiming(item), kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "timing"})
						})
						status, tone := automationStatus(item)
						kit.Badge(row.Context, status, kit.BadgeProps{Tone: tone, Key: "status"})
						ui.Icon(row.Context, workspaceIcon("chevron-right")).Size(16, 16).TextColor(c.Theme().TextMuted)
					})
				})
			})
		})
	})
	return true
}
