// INPUT: Actual direct native session/page/composer/approval/Inspector state and MyGo controls; shared chat presentation
// OUTPUT: PersistentPage.Build with scrollable approval details, pinned decisions and bounded history/typed-record views and explicit user actions
// POS: [L6 application] Native persistent direct presentation never becomes the conversation fact authority.
//go:build desktop

package desktop

import (
	"fmt"

	"github.com/QuincySx/Alva/apps/internal/inspection"
	chat "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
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
	ui.Row(c).Fill().Padding(12).Gap(12).Children(func() {
		ui.Column(c).Width(250).FillHeight().Gap(8).Children(func() {
			ui.Text(c, "ALVA · Direct").Role(ui.RoleHeading).Level(1).Bold().FontSize(21)
			ui.TextInput(c.Key("direct-title"), &p.title).Label("Session title").Placeholder("Session title")
			ui.Button(c, "New session").Disabled(p.busy).OnClick(p.create)
			kit.IconButton(c, icon.Refresh, "Refresh sessions", kit.IconButtonProps{Key: "refresh-sessions", Disabled: p.listBusy}).OnClick(func() { p.sessionBack = nil; p.refreshSessions("") })
			ui.Scroll(c).Grow(1).MinHeight(0).Gap(6).Children(func() {
				for _, row := range p.rows.Sessions {
					row := row
					label := row.Title
					if row.ActiveRunID != "" {
						label = "Running · " + label
					}
					ui.Button(c.Key(row.ID), label).Disabled(p.busy || !row.MetadataAvailable).OnClick(func() { p.selectSession(row.ID) })
				}
			})
			ui.Row(c).Gap(6).Children(func() {
				kit.IconButton(c, icon.ChevronLeft, "Previous sessions", kit.IconButtonProps{Key: "previous-sessions", Disabled: p.listBusy || len(p.sessionBack) == 0}).OnClick(func() {
					last := len(p.sessionBack) - 1
					after := p.sessionBack[last]
					p.sessionBack = p.sessionBack[:last]
					p.refreshSessions(after)
				})
				kit.IconButton(c, icon.ChevronRight, "More sessions", kit.IconButtonProps{Key: "next-sessions", Disabled: p.listBusy || !p.rows.HasMore || len(p.sessionBack) >= 64}).OnClick(func() { p.sessionBack = append(p.sessionBack, p.sessionAfter); p.refreshSessions(p.rows.Next) })
			})
		})
		ui.Column(c).Grow(1).FillHeight().MinWidth(0).Gap(8).Children(func() {
			mode := "LIVE · " + p.Service.RouteLabel()
			if p.Service.Demo() {
				mode = "DEMO · local fixture"
			}
			ui.Text(c, mode).FontSize(12)
			if p.problem != "" {
				ui.Text(c, "Problem: "+p.problem).FontSize(12)
			}
			if p.selected == "" {
				return
			}
			ui.Text(c, p.meta.Title).Role(ui.RoleHeading).Level(2).Bold().FontSize(18)
			ui.Text(c, "Native session "+p.selected).FontSize(11)
			if p.meta.Workspace != "" {
				ui.Text(c, "Saved project: "+p.meta.Workspace).FontSize(11)
			}
			p.buildDirectApprovals(c)
			ui.Row(c).Gap(8).Children(func() {
				ui.Button(c, "Chat").OnClick(func() { p.changed(); p.pane = "" })
				ui.Button(c, "Inspector").Disabled(p.inspectorBusy).OnClick(func() { p.inspectAfter = nil; p.loadInspector(0, 0) })
			})
			if p.pane == "inspector" {
				p.buildDirectInspector(c)
				return
			}
			ui.Row(c).Gap(8).Children(func() {
				kit.IconButton(c, icon.ChevronUp, "Earlier records", kit.IconButtonProps{Key: "earlier-records", Disabled: p.busy || !p.history.HasEarlier}).OnClick(func() { p.loadHistory(p.history.After + 1) })
				kit.IconButton(c, icon.ChevronDown, "Latest records", kit.IconButtonProps{Key: "latest-records", Disabled: p.busy}).OnClick(func() { p.loadHistory(0) })
				kit.IconButton(c, icon.Paperclip, "Attach files", kit.IconButtonProps{Key: "attach-files", Disabled: p.busy || p.model.ActiveRunID != "" || p.window == nil}).OnClick(p.upload)
				if p.reviewing {
					ui.Text(c, "Earlier records").Role(ui.RoleStatus).FontSize(11).TextColor(c.Theme().TextMuted)
				}
			})
			for _, artifact := range p.attachments {
				artifact := artifact
				ui.Row(c).Gap(8).Children(func() {
					ui.Text(c, fmt.Sprintf("%s · %d bytes", artifact.Name, artifact.Bytes)).FontSize(11).Grow(1)
					kit.IconButton(c, icon.Close, "Remove draft reference", kit.IconButtonProps{Key: artifact.ID, Tooltip: "Remove the draft reference. The original stays saved.", Disabled: p.busy || p.model.ActiveRunID != ""}).OnClick(func() { p.changed(); p.removeAttachment(artifact.ID) })
				})
			}
			if p.model.Status != chat.Idle {
				ui.Text(c, p.model.StatusText()).Role(ui.RoleStatus).FontSize(12)
			}
			if p.model.Error != "" {
				ui.Text(c, "Run error: "+p.model.Error).FontSize(12)
			}
			p.chat.BuildChat(c)
		})
	})
}
func (p *PersistentPage) buildDirectApprovals(c *ui.Context) {
	if len(p.approvals) == 0 {
		return
	}
	request := p.approvals[0]
	_, height := c.Size()
	ui.Column(c.Key("direct-approval-" + request.ID)).FillWidth().Shrink(0).Gap(8).Children(func() {
		title := "Permission required: " + request.ToolName + " · " + string(request.Effect.Kind)
		if n := len(request.Effect.Resources); n > 1 {
			title += fmt.Sprintf(" · %d resources", n)
		}
		ui.Text(c, title).Bold()
		ui.Scroll(c.Key("details")).Label("Permission request details").FillWidth().MaxHeight(min(200, height/3)).KeepScrollbars(true).Shrink(0).Gap(4).Children(func() {
			ui.Text(c, request.Effect.Description).FontSize(12)
			for _, resource := range request.Effect.Resources {
				ui.Text(c, string(resource.Access)+": "+resource.Resource).FontSize(12)
			}
			summary := request.InputSummary
			ui.TextArea(c.Key("input"), &summary).Label("Requested input — review before allowing").ReadOnly(true).Height(90).Shrink(0)
			ui.Text(c, "Session "+request.SessionID+" · Call "+request.CallID).FontSize(11).TextColor(c.Theme().TextMuted)
		})
		ui.Row(c).Gap(8).AlignItems(ui.Center).Shrink(0).Children(func() {
			kit.Button(c, "Allow once", kit.ButtonProps{Key: "allow", Kind: kit.Primary, Disabled: p.approvalBusy, OnClick: func() { p.respond(request.ID, true) }})
			kit.Button(c, "Deny once", kit.ButtonProps{Key: "deny", Kind: kit.Secondary, Disabled: p.approvalBusy, OnClick: func() { p.respond(request.ID, false) }})
			if len(p.approvals) > 1 {
				ui.Text(c, fmt.Sprintf("%d permissions pending", len(p.approvals))).Role(ui.RoleStatus).FontSize(12)
			}
		})
	})
}
func (p *PersistentPage) buildDirectInspector(c *ui.Context) {
	ui.Scroll(c).Label("Inspector workspace").Grow(1).MinHeight(0).Gap(8).Children(func() {
		ui.Text(c, fmt.Sprintf("Native typed records · fixed high-water %d", p.inspector.HighWater)).Bold()
		ui.Row(c).Gap(6).Children(func() {
			for _, group := range []string{"All", "LLM", "Tools", "Middleware", "Other"} {
				group := group
				ui.Button(c, "Records: "+group).Tooltip("Filter the current record page.").Disabled(p.inspectorBusy).OnClick(func() { p.changed(); p.inspectGroup = group })
			}
		})
		if p.inspectLoadedQuery != "" {
			ui.Text(c, "Results for literal query: "+p.inspectLoadedQuery).FontSize(11)
		}
		ui.TextInput(c.Key("direct-inspector-search"), &p.inspectQuery).Label("Literal record search").Placeholder("Literal search in this session").Disabled(p.inspectorBusy)
		ui.Button(c, "Search / reset Inspector").Disabled(p.inspectorBusy).OnClick(func() { p.inspectAfter = nil; p.loadInspector(0, 0) })
		ui.Scroll(c).Label("Record metadata page").Height(220).Gap(6).Children(func() {
			for _, entry := range p.inspector.Entries {
				if !inspection.Visible(entry, p.inspectGroup) {
					continue
				}
				entry := entry
				ui.Column(c).Gap(4).Children(func() {
					ui.Text(c, fmt.Sprintf("#%d · %s · %s/%s", entry.Sequence, entry.Kind, entry.Namespace, entry.Type)).Bold().FontSize(12)
					ui.Text(c, entry.Summary).FontSize(11)
					ui.Button(c.Key("read-"+entry.ID), "Read original 2 KiB").Disabled(p.inspectorBusy).OnClick(func() { p.readInspector(entry.Value.URI, 0) })
				})
			}
		})
		ui.Button(c, "Export all records at this snapshot").Tooltip("Save every record category to a private JSONL file. Exported attachments are references.").
			Disabled(p.inspectorBusy || p.inspector.HighWater == 0).OnClick(p.exportInspector)
		if p.inspectExportPath != "" {
			ui.TextArea(c.Key("direct-export-path"), &p.inspectExportPath).Label("Private Inspector export").ReadOnly(true).Height(64)
		}
		if p.inspectURI != "" {
			body := p.inspectText.Text
			ui.TextArea(c.Key("direct-record-body"), &body).Label("Original record range").ReadOnly(true).Height(140)
			ui.Button(c, "Next original range").Disabled(p.inspectorBusy || !p.inspectText.Truncated).OnClick(func() { p.readInspector(p.inspectURI, p.inspectText.NextOffset) })
		}
		ui.Row(c).Gap(8).Children(func() {
			ui.Button(c, "Previous record page").Disabled(p.inspectorBusy || len(p.inspectAfter) == 0).OnClick(func() {
				last := len(p.inspectAfter) - 1
				after := p.inspectAfter[last]
				p.inspectAfter = p.inspectAfter[:last]
				p.loadInspector(after, p.inspector.HighWater)
			})
			ui.Button(c, "Next record page").Disabled(p.inspectorBusy || !p.inspector.HasMore || len(p.inspectAfter) >= 256).OnClick(func() {
				p.inspectAfter = append(p.inspectAfter, p.inspectCursor)
				p.loadInspector(p.inspector.Next, p.inspector.HighWater)
			})
		})
	})
}
