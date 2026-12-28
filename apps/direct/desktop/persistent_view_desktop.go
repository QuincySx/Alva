//go:build desktop

package desktop

import (
	"fmt"

	"github.com/QuincySx/Alva/apps/internal/inspection"
	chat "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func (p *PersistentPage) Build(c *ui.Context) {
	if p.diagnosticFrame != nil {
		defer p.diagnosticFrame()
	}
	for range 8 {
		select {
		case update := <-p.updates:
			update()
		default:
			goto ready
		}
	}
ready:
	theme.Apply(c, theme.Options{})
	ui.Row(c).Fill().Padding(8).Gap(8).Background(c.Theme().Background).Children(func() {
		p.buildSessions(c)
		ui.Column(c).Grow(1).FillHeight().MinWidth(0).Padding(18, 24, 20, 24).Gap(16).
			Radius(theme.RadiusCard).Background(c.Theme().Surface).Children(func() {
			if p.problem != "" {
				ui.Text(c, "Problem: "+p.problem).Role(ui.RoleStatus).FontSize(13).TextColor(c.Theme().Danger)
			}
			if p.selected == "" {
				ui.Column(c).Fill().AlignItems(ui.Center).Justify(ui.Center).Children(func() {
					ui.Column(c).Width(360).Gap(16).Children(func() {
						ui.Text(c, "Start a conversation").Role(ui.RoleHeading).Level(2).FontSize(22).FontWeight(600).AlignSelf(ui.Center)
						p.buildNewSession(c)
					})
				})
				return
			}
			p.buildSessionHeader(c)
			p.buildDirectApprovals(c)
			if p.pane == "inspector" {
				p.buildDirectInspector(c)
				return
			}
			if p.model.Status != chat.Idle && p.model.Status != chat.Completed {
				ui.Text(c, p.model.StatusText()).Role(ui.RoleStatus).FontSize(12).TextColor(c.Theme().TextMuted)
			}
			if p.model.Error != "" {
				ui.Text(c, "Run error: "+p.model.Error).Role(ui.RoleStatus).FontSize(13).TextColor(c.Theme().Danger)
			}
			ui.Column(c).Grow(1).FillWidth().MinHeight(0).MaxWidth(780).AlignSelf(ui.Center).Children(func() {
				p.chat.BuildChat(c)
			})
		})
	})
}

func (p *PersistentPage) buildNewSession(c *ui.Context) {
	kit.Input(c, &p.title, kit.InputProps{Key: "direct-title", Label: "Session title", Placeholder: "Session title"})
	kind := kit.Secondary
	if p.selected == "" {
		kind = kit.Primary
	}
	kit.Button(c, "New session", kit.ButtonProps{Key: "new-session", Kind: kind, Icon: icon.Plus, Disabled: p.busy, OnClick: p.create}).FillWidth()
}

func (p *PersistentPage) buildSessions(c *ui.Context) {
	ui.Column(c).Width(224).FillHeight().Gap(10).Padding(16, 12).
		Radius(theme.RadiusCard).Background(theme.UI(theme.Of(c).Sidebar)).Children(func() {
		ui.Text(c, "ALVA · Direct").Role(ui.RoleHeading).Level(1).FontWeight(600).FontSize(17).Padding(0, 6)
		if p.selected != "" {
			p.buildNewSession(c)
		}
		ui.Row(c).FillWidth().AlignItems(ui.Center).PaddingStart(6).Margin(6, 0, 0).Children(func() {
			ui.Text(c, "Sessions").FontSize(12).FontWeight(600).TextColor(c.Theme().TextMuted).Grow(1)
			kit.IconButton(c, icon.Refresh, "Refresh sessions", kit.IconButtonProps{Key: "refresh-sessions", Disabled: p.listBusy}).OnClick(func() { p.sessionBack = nil; p.refreshSessions("") })
		})
		ui.Scroll(c).FillWidth().Grow(1).MinHeight(0).Gap(4).Children(func() {
			for _, row := range p.rows.Sessions {
				label := row.Title
				if row.ActiveRunID != "" {
					label = "Running · " + label
				}
				kit.NavItem(c, label, kit.NavItemProps{Key: row.ID, Icon: icon.Chat, Selected: row.ID == p.selected, Disabled: p.busy || !row.MetadataAvailable, OnClick: func() { p.selectSession(row.ID) }}).Tooltip(label)
			}
		})
		if len(p.sessionBack) > 0 || p.rows.HasMore {
			ui.Row(c).Gap(6).Children(func() {
				kit.IconButton(c, icon.ChevronLeft, "Previous sessions", kit.IconButtonProps{Key: "previous-sessions", Disabled: p.listBusy || len(p.sessionBack) == 0}).OnClick(func() {
					last := len(p.sessionBack) - 1
					after := p.sessionBack[last]
					p.sessionBack = p.sessionBack[:last]
					p.refreshSessions(after)
				})
				kit.IconButton(c, icon.ChevronRight, "More sessions", kit.IconButtonProps{Key: "next-sessions", Disabled: p.listBusy || !p.rows.HasMore || len(p.sessionBack) >= 64}).OnClick(func() { p.sessionBack = append(p.sessionBack, p.sessionAfter); p.refreshSessions(p.rows.Next) })
			})
		}
		mode := "LIVE · " + p.Service.RouteLabel()
		if p.Service.Demo() {
			mode = "DEMO · local fixture"
		}
		ui.Text(c, mode).FontSize(12).TextColor(c.Theme().TextMuted).Padding(0, 6).SingleLine().Tooltip(mode)
	})
}

func (p *PersistentPage) buildSessionHeader(c *ui.Context) {
	ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
		ui.Column(c).MinWidth(0).Grow(1).Gap(2).Children(func() {
			ui.Text(c, p.meta.Title).Role(ui.RoleHeading).Level(2).FontSize(18).FontWeight(600).SingleLine().Tooltip(p.meta.Title)
			id := "Native session " + p.selected
			subtitle, details := id, id
			if p.meta.Workspace != "" {
				subtitle = "Saved project: " + p.meta.Workspace
				details = subtitle + "\n" + id
			}
			ui.Text(c, subtitle).FontSize(12).TextColor(c.Theme().TextMuted).SingleLine().TruncateMiddle().Focusable().Tooltip(details)
		})
		if p.pane != "inspector" {
			if p.reviewing {
				ui.Text(c, "Earlier records").Role(ui.RoleStatus).FontSize(12).TextColor(c.Theme().TextMuted)
			}
			kit.IconButton(c, icon.ChevronUp, "Earlier records", kit.IconButtonProps{Key: "earlier-records", Disabled: p.busy || !p.history.HasEarlier}).OnClick(func() { p.loadHistory(p.history.After + 1) })
			kit.IconButton(c, icon.ChevronDown, "Latest records", kit.IconButtonProps{Key: "latest-records", Disabled: p.busy}).OnClick(func() { p.loadHistory(0) })
		}
		directTabs(c, func() {
			directTab(c, "Chat", p.pane != "inspector", false, func() { p.changed(); p.pane = "" })
			directTab(c, "Inspector", p.pane == "inspector", p.inspectorBusy, func() { p.inspectAfter = nil; p.loadInspector(0, 0) })
		})
	})
}

// Each tab dispatches its own action: reselecting Inspector refreshes it.
func directTabs(c *ui.Context, content func()) {
	ui.Row(c).AlignSelf(ui.Center).Shrink(0).Gap(2).Padding(3).Radius(10).Background(c.Theme().SurfaceHover).Children(content)
}

func directTab(c *ui.Context, label string, selected, disabled bool, action func()) ui.Element {
	button := kit.Button(c, label, kit.ButtonProps{Key: label, Kind: kit.Ghost, Disabled: disabled, OnClick: action}).
		Selected(selected).Padding(0, 10).Height(28)
	if selected {
		button.Background(c.Theme().Surface).TextColor(c.Theme().Text)
	}
	return button
}

func (p *PersistentPage) buildAttachmentAction(c *ui.Context) {
	kit.IconButton(c, icon.Paperclip, "Attach files", kit.IconButtonProps{Key: "attach-files", Disabled: p.busy || p.model.ActiveRunID != "" || p.window == nil}).OnClick(p.upload)
}

func (p *PersistentPage) buildDraftReferences(c *ui.Context) {
	if len(p.attachments) == 0 {
		return
	}
	ui.Scroll(c.Key("draft-references")).FillWidth().MaxHeight(96).Children(func() {
		for _, artifact := range p.attachments {
			ui.Row(c.Key(artifact.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, fmt.Sprintf("%s · %d bytes", artifact.Name, artifact.Bytes)).FontSize(12).Grow(1).MinWidth(0).SingleLine().Tooltip(artifact.Name)
				kit.IconButton(c, icon.Close, "Remove draft reference", kit.IconButtonProps{Key: artifact.ID, Tooltip: "Remove the draft reference. The original stays saved.", Disabled: p.busy || p.model.ActiveRunID != ""}).OnClick(func() { p.changed(); p.removeAttachment(artifact.ID) })
			})
		}
	})
}

func (p *PersistentPage) buildDirectApprovals(c *ui.Context) {
	if len(p.approvals) == 0 {
		return
	}
	request := p.approvals[0]
	_, height := c.Size()
	ui.Column(c.Key("direct-approval-"+request.ID)).FillWidth().Shrink(0).Padding(14, 18).Radius(theme.RadiusCard).Border(1, c.Theme().Border).Gap(10).Children(func() {
		title := "Permission required: " + request.ToolName + " · " + string(request.Effect.Kind)
		if n := len(request.Effect.Resources); n > 1 {
			title += fmt.Sprintf(" · %d resources", n)
		}
		ui.Text(c, title).FontSize(15).FontWeight(600).TextColor(c.Theme().Accent)
		ui.Scroll(c.Key("details")).Label("Permission request details").FillWidth().MaxHeight(min(200, height/3)).KeepScrollbars(true).Shrink(0).Gap(4).Children(func() {
			ui.Text(c, request.Effect.Description).FontSize(12)
			for _, resource := range request.Effect.Resources {
				ui.Text(c, string(resource.Access)+": "+resource.Resource).FontSize(12)
			}
			summary := request.InputSummary
			kit.TextArea(c, &summary, kit.TextAreaProps{Key: "input", Label: "Requested input — review before allowing", ReadOnly: true}).Font(theme.FontMono).Height(90).Shrink(0)
			ui.Text(c, "Session "+request.SessionID+" · Call "+request.CallID).FontSize(11).TextColor(c.Theme().TextMuted)
		})
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			if len(p.approvals) > 1 {
				ui.Text(c, fmt.Sprintf("%d permissions pending", len(p.approvals))).Role(ui.RoleStatus).FontSize(12)
			}
			ui.Spacer(c)
			kit.Button(c, "Deny once", kit.ButtonProps{Key: "deny", Kind: kit.Ghost, Disabled: p.approvalBusy, OnClick: func() { p.respond(request.ID, false) }})
			kit.Button(c, "Allow once", kit.ButtonProps{Key: "allow", Kind: kit.Primary, Disabled: p.approvalBusy, OnClick: func() { p.respond(request.ID, true) }})
		})
	})
}

func (p *PersistentPage) buildDirectInspector(c *ui.Context) {
	ui.Scroll(c).Label("Inspector workspace").FillWidth().Grow(1).MinHeight(0).Gap(12).Children(func() {
		ui.Row(c).FillWidth().Gap(10).AlignItems(ui.Center).Children(func() {
			ui.Box(c).Grow(1).MinWidth(0).Children(func() {
				kit.Input(c, &p.inspectQuery, kit.InputProps{Key: "direct-inspector-search", Label: "Literal record search", Placeholder: "Literal search in this session", Leading: icon.Search, Disabled: p.inspectorBusy})
			})
			kit.Button(c, "Search", kit.ButtonProps{Key: "search", Kind: kit.Primary, Disabled: p.inspectorBusy, OnClick: func() { p.inspectAfter = nil; p.loadInspector(0, 0) }}).Label("Search / reset Inspector").Tooltip("Search / reset Inspector")
		})
		ui.Row(c).FillWidth().AlignItems(ui.Center).Gap(8).Children(func() {
			directTabs(c, func() {
				for _, group := range []string{"All", "LLM", "Tools", "Middleware", "Other"} {
					selected := p.inspectGroup == group || p.inspectGroup == "" && group == "All"
					directTab(c, group, selected, p.inspectorBusy, func() { p.changed(); p.inspectGroup = group }).Label("Records: " + group).Tooltip("Filter the current record page.")
				}
			})
			ui.Spacer(c)
			ui.Text(c, fmt.Sprintf("Snapshot %d", p.inspector.HighWater)).TextColor(c.Theme().TextMuted).FontSize(12)
		})
		if p.inspectLoadedQuery != "" {
			ui.Text(c, "Results for literal query: "+p.inspectLoadedQuery).FontSize(11)
		}
		ui.Scroll(c).Label("Record metadata page").FillWidth().MaxHeight(260).Gap(4).Children(func() {
			shown := false
			for _, entry := range p.inspector.Entries {
				if !inspection.Visible(entry, p.inspectGroup) {
					continue
				}
				shown = true
				ui.Row(c.Key(entry.ID)).FillWidth().AlignItems(ui.Center).Gap(12).Padding(8, 10).Radius(8).Background(c.Theme().SurfaceHover).Children(func() {
					ui.Column(c).MinWidth(0).Grow(1).Gap(4).Children(func() {
						ui.Text(c, fmt.Sprintf("#%d · %s · %s/%s", entry.Sequence, entry.Kind, entry.Namespace, entry.Type)).FontWeight(600).FontSize(13).SingleLine()
						ui.Text(c, entry.Summary).FontSize(12).TextColor(c.Theme().TextMuted).MaxLines(3).Tooltip(entry.Summary)
					})
					kit.Button(c, "Read original 2 KiB", kit.ButtonProps{Key: "read", Kind: kit.Ghost, Disabled: p.inspectorBusy, OnClick: func() { p.readInspector(entry.Value.URI, 0) }})
				})
			}
			if !shown {
				title := "No matching records"
				if p.inspectorBusy {
					title = "Loading records…"
				}
				kit.EmptyState(c, kit.EmptyStateProps{Title: title, Icon: icon.List, Key: "empty-records"})
			}
		})
		kit.Button(c, "Export snapshot", kit.ButtonProps{Key: "export", Icon: icon.Download, Kind: kit.Secondary, Disabled: p.inspectorBusy || p.inspector.HighWater == 0, OnClick: p.exportInspector}).
			Label("Export all records at this snapshot").Tooltip("Save every record category to a private JSONL file. Exported attachments are references.").AlignSelf(ui.Start)
		if p.inspectExportPath != "" {
			kit.TextArea(c, &p.inspectExportPath, kit.TextAreaProps{Key: "direct-export-path", Label: "Private Inspector export", ReadOnly: true}).Font(theme.FontMono).Height(64)
		}
		if p.inspectURI != "" {
			body := p.inspectText.Text
			kit.TextArea(c, &body, kit.TextAreaProps{Key: "direct-record-body", Label: "Original record range", ReadOnly: true}).Font(theme.FontMono).Height(140)
			kit.Button(c, "Next original range", kit.ButtonProps{Key: "more", Kind: kit.Ghost, Disabled: p.inspectorBusy || !p.inspectText.Truncated}).OnClick(func() { p.readInspector(p.inspectURI, p.inspectText.NextOffset) })
		}
		if len(p.inspectAfter) == 0 && !p.inspector.HasMore {
			return
		}
		ui.Row(c).Gap(8).Children(func() {
			kit.Button(c, "Previous record page", kit.ButtonProps{Key: "prev", Kind: kit.Ghost, Disabled: p.inspectorBusy || len(p.inspectAfter) == 0}).OnClick(func() {
				last := len(p.inspectAfter) - 1
				after := p.inspectAfter[last]
				p.inspectAfter = p.inspectAfter[:last]
				p.loadInspector(after, p.inspector.HighWater)
			})
			kit.Button(c, "Next record page", kit.ButtonProps{Key: "next", Kind: kit.Ghost, Disabled: p.inspectorBusy || !p.inspector.HasMore || len(p.inspectAfter) >= 256}).OnClick(func() {
				p.inspectAfter = append(p.inspectAfter, p.inspectCursor)
				p.loadInspector(p.inspector.Next, p.inspector.HighWater)
			})
		})
	})
}
