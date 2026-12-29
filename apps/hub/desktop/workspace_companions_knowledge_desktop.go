//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/egoist/mygo/ui"
)

type workspaceCompanionKnowledgeState struct {
	open         bool
	returnEditor string
	groupID      string

	loaded       bool
	loading      bool
	busy         bool
	statusFilter hub.CompanionGroupKnowledgeStatus
	search       string
	lastSearch   string
	items        []hub.CompanionGroupKnowledgeItem
	before       string
	hasMore      bool
	problem      string
	notice       string

	formMode        string // "" | "note" | "file" | "edit" | "refresh"
	noteTitle       string
	noteContent     string
	filePath        string
	fileTitle       string
	filePreview     *product.CompanionKnowledgeFilePreview
	editItem        hub.CompanionGroupKnowledgeItem
	editTitle       string
	editContent     string
	refreshItem     hub.CompanionGroupKnowledgeItem
	refreshPreview  *product.CompanionKnowledgeFilePreview
	deleteConfirmID string

	loadGen uint64
	actGen  uint64
}

func (k *workspaceCompanionKnowledgeState) reset() {
	k.open = false
	k.returnEditor = ""
	k.groupID = ""
	k.loaded = false
	k.loading = false
	k.busy = false
	k.statusFilter = ""
	k.search = ""
	k.lastSearch = ""
	k.items = nil
	k.before = ""
	k.hasMore = false
	k.problem = ""
	k.notice = ""
	k.clearForm()
	k.loadGen++
	k.actGen++
}

func (k *workspaceCompanionKnowledgeState) clearForm() {
	k.formMode = ""
	k.noteTitle = ""
	k.noteContent = ""
	k.filePath = ""
	k.fileTitle = ""
	k.filePreview = nil
	k.editItem = hub.CompanionGroupKnowledgeItem{}
	k.editTitle = ""
	k.editContent = ""
	k.refreshItem = hub.CompanionGroupKnowledgeItem{}
	k.refreshPreview = nil
	k.deleteConfirmID = ""
}

func (p *NativePage) openWorkspaceCompanionKnowledge(returnEditor string) {
	v := &p.companions
	if v.kind != "group" || v.group.ID == "" {
		return
	}
	k := &v.knowledge
	if k.groupID != v.group.ID {
		k.reset()
		k.groupID = v.group.ID
	}
	k.open = true
	k.returnEditor = returnEditor
	k.problem = ""
	k.notice = ""
	if returnEditor != "" {
		v.editor = ""
	}
	p.loadWorkspaceCompanionKnowledge(false)
}

func (p *NativePage) closeWorkspaceCompanionKnowledge() {
	v := &p.companions
	k := &v.knowledge
	ret := k.returnEditor
	k.open = false
	k.returnEditor = ""
	k.clearForm()
	k.problem = ""
	k.notice = ""
	if ret == "group" && !v.group.Deleted {
		p.editWorkspaceCompanionGroup()
	}
}

func (p *NativePage) loadWorkspaceCompanionKnowledge(more bool) {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || p.api().Companions() == nil {
		return
	}
	if more && (!k.hasMore || k.before == "") {
		return
	}
	groupID := v.group.ID
	k.groupID = groupID
	k.loading = true
	k.problem = ""
	k.loadGen++
	gen := k.loadGen
	q := hub.CompanionGroupKnowledgeQuery{
		Status: k.statusFilter,
		Search: strings.TrimSpace(k.search),
		Limit:  20,
	}
	if more {
		q.Before = k.before
	}
	k.lastSearch = q.Search
	go func() {
		page, err := p.api().Companions().KnowledgePage(p.ctx, hub.LocalCompanionOwner, groupID, q)
		p.dispatch(func() {
			if k.loadGen != gen || v.group.ID != groupID {
				return
			}
			k.loading = false
			k.loaded = true
			if err != nil {
				if errors.Is(err, engine.ErrUnsupported) {
					k.problem = "当前存储不支持群组知识库"
				} else {
					k.problem = err.Error()
				}
				return
			}
			if more {
				k.items = append(k.items, page.Items...)
			} else {
				k.items = page.Items
			}
			k.before = page.NextBefore
			k.hasMore = page.HasMore
		})
	}()
}

func (p *NativePage) addWorkspaceCompanionKnowledgeNote() {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	title := strings.TrimSpace(k.noteTitle)
	content := strings.TrimSpace(k.noteContent)
	if title == "" {
		k.problem = "请输入笔记标题"
		return
	}
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().AddKnowledgeNote(p.ctx, hub.LocalCompanionOwner, groupID, title, content, groupRev)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.clearForm()
			k.notice = "已添加笔记"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func (p *NativePage) previewWorkspaceCompanionKnowledgeFile() {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID := v.group.ID
	relPath := strings.TrimSpace(k.filePath)
	if relPath == "" {
		k.problem = "请输入工作区相对路径"
		return
	}
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.filePreview = nil
	k.actGen++
	gen := k.actGen
	go func() {
		preview, err := p.api().Companions().PreviewKnowledgeFile(p.ctx, hub.LocalCompanionOwner, groupID, relPath)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			cp := preview
			k.filePreview = &cp
			if strings.TrimSpace(k.fileTitle) == "" {
				k.fileTitle = preview.Path
			}
		})
	}()
}

func (p *NativePage) pinWorkspaceCompanionKnowledgeFile() {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || k.filePreview == nil || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	preview := *k.filePreview
	title := strings.TrimSpace(k.fileTitle)
	if title == "" {
		title = preview.Path
	}
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().PinKnowledgeFile(p.ctx, hub.LocalCompanionOwner, groupID, title, preview.Path, preview.SHA256, groupRev)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.clearForm()
			k.notice = "已引用文件"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func (p *NativePage) proposeWorkspaceCompanionKnowledgeMessage(m hub.CompanionMessage) {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID, groupRev, scopeRev := v.group.ID, v.group.Revision, v.scope
	if m.GroupRevision > 0 {
		scopeRev = m.GroupRevision
	}
	title := strings.TrimSpace(m.Author)
	if title == "" {
		title = "群聊结论"
	}
	firstLine := strings.TrimSpace(strings.Split(strings.TrimSpace(m.Text), "\n")[0])
	if r := []rune(firstLine); len(r) > 0 {
		if len(r) > 36 {
			firstLine = string(r[:36])
		}
		title = firstLine
	}
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().ProposeKnowledgeMessage(p.ctx, hub.LocalCompanionOwner, groupID, scopeRev, m.ID, title, groupRev)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				v.problem = err.Error()
				return
			}
			k.notice = "已保存为候选知识"
			if k.open {
				p.loadWorkspaceCompanionKnowledge(false)
			}
		})
	}()
}

func (p *NativePage) confirmWorkspaceCompanionKnowledge(item hub.CompanionGroupKnowledgeItem) {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().ConfirmKnowledge(p.ctx, hub.LocalCompanionOwner, groupID, item.ID, groupRev, item.Revision)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.notice = "已确认知识条目"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func (p *NativePage) saveEditedWorkspaceCompanionKnowledge() {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || k.editItem.ID == "" || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	item := k.editItem
	title := strings.TrimSpace(k.editTitle)
	content := strings.TrimSpace(k.editContent)
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().EditKnowledge(p.ctx, hub.LocalCompanionOwner, groupID, item.ID, title, content, groupRev, item.Revision)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.clearForm()
			k.notice = "已保存修改"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func (p *NativePage) startRefreshWorkspaceCompanionKnowledgeFile(item hub.CompanionGroupKnowledgeItem) {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID := v.group.ID
	k.clearForm()
	k.formMode = "refresh"
	k.refreshItem = item
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		preview, err := p.api().Companions().PreviewKnowledgeFile(p.ctx, hub.LocalCompanionOwner, groupID, item.Source.Path)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			cp := preview
			k.refreshPreview = &cp
		})
	}()
}

func (p *NativePage) commitRefreshWorkspaceCompanionKnowledgeFile() {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || k.refreshPreview == nil || k.refreshItem.ID == "" || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	item := k.refreshItem
	sha := k.refreshPreview.SHA256
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().RefreshKnowledgeFile(p.ctx, hub.LocalCompanionOwner, groupID, item.ID, sha, groupRev, item.Revision)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.clearForm()
			k.notice = "已复核更新"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func (p *NativePage) archiveWorkspaceCompanionKnowledge(item hub.CompanionGroupKnowledgeItem) {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		_, err := p.api().Companions().ArchiveKnowledge(p.ctx, hub.LocalCompanionOwner, groupID, item.ID, groupRev, item.Revision)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.notice = "已归档"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func (p *NativePage) deleteWorkspaceCompanionKnowledge(item hub.CompanionGroupKnowledgeItem) {
	v := &p.companions
	k := &v.knowledge
	if v.group.ID == "" || v.group.Deleted || k.busy || p.api().Companions() == nil {
		return
	}
	groupID, groupRev := v.group.ID, v.group.Revision
	k.busy = true
	k.problem = ""
	k.notice = ""
	k.actGen++
	gen := k.actGen
	go func() {
		err := p.api().Companions().DeleteKnowledge(p.ctx, hub.LocalCompanionOwner, groupID, item.ID, groupRev, item.Revision)
		p.dispatch(func() {
			if k.actGen != gen || v.group.ID != groupID {
				return
			}
			k.busy = false
			if err != nil {
				k.problem = err.Error()
				return
			}
			k.deleteConfirmID = ""
			k.notice = "已删除知识条目"
			p.loadWorkspaceCompanionKnowledge(false)
		})
	}()
}

func companionKnowledgeStatusChip(pl theme.Palette, status hub.CompanionGroupKnowledgeStatus) (string, ui.Color, ui.Color) {
	switch status {
	case hub.CompanionKnowledgeCandidate:
		return "候选", theme.UI(pl.WarningBg), theme.UI(pl.Warning)
	case hub.CompanionKnowledgeConfirmed:
		return "已确认", theme.UI(pl.SuccessBg), theme.UI(pl.Success)
	case hub.CompanionKnowledgeStale:
		return "待复核", theme.UI(pl.DangerBg), theme.UI(pl.Danger)
	case hub.CompanionKnowledgeArchived:
		return "已归档", theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	default:
		return string(status), theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	}
}

func companionKnowledgeSourceLabel(kind hub.CompanionGroupKnowledgeSourceKind) string {
	switch kind {
	case hub.CompanionKnowledgeSourceFile:
		return "文件"
	case hub.CompanionKnowledgeSourceMessage:
		return "消息"
	default:
		return "笔记"
	}
}

func companionKnowledgeStaleLabel(reason string) string {
	switch reason {
	case hub.CompanionKnowledgeStaleSourceChanged:
		return "文件已变更"
	case hub.CompanionKnowledgeStaleSourceMissing:
		return "文件缺失"
	case hub.CompanionKnowledgeStaleSourceDenied:
		return "无权读取"
	case hub.CompanionKnowledgeStaleWorkspaceChanged:
		return "工作区已切换"
	default:
		return reason
	}
}

func companionRoundKnowledgeTooltip(r hub.CompanionRound) string {
	var titles []string
	for _, c := range r.KnowledgeCitations {
		if strings.TrimSpace(c.Title) != "" {
			titles = append(titles, c.Title)
		}
	}
	header := fmt.Sprintf("已引用 %d 条群组知识 · %d 次投递回执", len(r.KnowledgeCitations), len(r.KnowledgeDeliveries))
	if len(titles) == 0 {
		return header
	}
	return header + "\n" + strings.Join(titles, "、")
}

func (p *NativePage) buildWorkspaceCompanionKnowledge(c *ui.Context) {
	v := &p.companions
	k := &v.knowledge
	t := c.Theme()
	pl := theme.Of(c)
	readOnly := v.group.Deleted || p.workspaceCompanionGroupRunning()

	if trimmed := strings.TrimSpace(k.search); k.loaded && !k.loading && trimmed != k.lastSearch {
		p.loadWorkspaceCompanionKnowledge(false)
	}

	editing := !v.group.Deleted && k.formMode != ""
	ui.Row(c.Key("knowledge-header")).FillWidth().Height(workspaceBotHeaderHeight).Padding(0, 24).Gap(12).AlignItems(ui.Center).Children(func() {
		kit.NavBackButton(c, kit.NavBackProps{
			Key:      "knowledge-back",
			Label:    "Back from group knowledge",
			Tooltip:  "返回 (Esc)",
			IconOnly: true,
			Disabled: k.busy,
			OnClick: func() {
				if k.formMode != "" {
					k.formMode = ""
					k.problem = ""
					return
				}
				p.closeWorkspaceCompanionKnowledge()
			},
		})
		ui.Text(c, "群组知识库").FontSize(theme.FontSizeHeading).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
		ui.Text(c, v.group.Name).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
		if v.group.Deleted {
			workspacePluginChip(c, "knowledge-ro", "只读", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
		}
		kit.IconButton(c, kiticon.Refresh, "Refresh group knowledge", kit.IconButtonProps{
			Key:     "knowledge-refresh",
			Tooltip: "刷新知识库",
			Busy:    k.loading,
			OnClick: func() { p.loadWorkspaceCompanionKnowledge(false) },
		}).AlignSelf(ui.Center)
	})

	ui.Scroll(c.Key("knowledge-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("knowledge-viewport")).FillWidth().AlignItems(ui.Center).Padding(theme.Space2, theme.Space6, theme.Space6).Children(func() {
			ui.Column(c.Key("knowledge-body")).FillWidth().MaxWidth(680).Gap(16).Children(func() {
				if !editing {
					p.buildGroupSharedSpecsMount(c, v.group.ID)
					// Toolbar: status filter chips + add actions.
					ui.Row(c.Key("knowledge-toolbar")).FillWidth().Gap(8).AlignItems(ui.Center).Wrap().Children(func() {
						filters := []struct {
							label  string
							status hub.CompanionGroupKnowledgeStatus
						}{
							{"全部", ""},
							{"候选", hub.CompanionKnowledgeCandidate},
							{"已确认", hub.CompanionKnowledgeConfirmed},
							{"待复核", hub.CompanionKnowledgeStale},
							{"已归档", hub.CompanionKnowledgeArchived},
						}
						for _, f := range filters {
							f := f
							active := k.statusFilter == f.status
							bg := theme.UI(pl.Transparent)
							fg := theme.UI(pl.Secondary)
							if active {
								bg = theme.UI(pl.AccentSoft)
								fg = theme.UI(pl.Accent)
							}
							btn := ui.ButtonBase(c.Key("kfilter-"+string(f.status))).Label("Filter knowledge "+f.label).
								Height(theme.ControlHeight).Padding(0, theme.Space2).Radius(theme.RadiusCtrl).AlignItems(ui.Center).Selected(active).Background(bg)
							if !active && btn.Hovered() {
								btn.Background(t.SurfaceHover)
							}
							btn.OnClick(func() {
								if k.statusFilter != f.status {
									k.statusFilter = f.status
									p.loadWorkspaceCompanionKnowledge(false)
								}
							})
							btn.Children(func() {
								ui.Text(c, f.label).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(fg).SingleLine()
							})
						}
						ui.Box(c.Key("kfilter-spacer")).Grow(1)
						if !v.group.Deleted {
							kit.Button(c, "新建笔记", kit.ButtonProps{
								Key:      "knowledge-new-note",
								Kind:     kit.Primary,
								Icon:     kiticon.Plus,
								Disabled: k.busy || readOnly,
								OnClick: func() {
									k.clearForm()
									k.formMode = "note"
									k.notice = ""
									k.problem = ""
								},
							}).Label("New group knowledge note").AlignSelf(ui.Center)
							kit.Button(c, "引用文件", kit.ButtonProps{
								Key:      "knowledge-pin-file",
								Kind:     kit.Secondary,
								Icon:     kiticon.Book,
								Disabled: k.busy || readOnly,
								OnClick: func() {
									k.clearForm()
									k.formMode = "file"
									k.notice = ""
									k.problem = ""
								},
							}).Label("Pin group knowledge file").AlignSelf(ui.Center)
						}
					})

					// Search box.
					kit.Input(c, &k.search, kit.InputProps{
						Key:         "knowledge-search",
						Label:       "Search group knowledge",
						Placeholder: "搜索知识条目…",
						Leading:     kiticon.Search,
						OnClear: func() {
							k.search = ""
							p.loadWorkspaceCompanionKnowledge(false)
						},
					})

				}
				if k.problem != "" {
					kit.Text(c, k.problem, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneDanger, Key: "knowledge-problem"}).Role(ui.RoleStatus).Wrap().FillWidth()
				} else if k.notice != "" && !editing {
					kit.Text(c, k.notice, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "knowledge-notice"}).Role(ui.RoleStatus)
				}
				if editing {
					switch k.formMode {
					case "note":
						ui.Column(c.Key("knowledge-note-form")).FillWidth().MaxWidth(560).AlignSelf(ui.Center).Gap(theme.Space4).Children(func() {
							ui.Text(c, "新建笔记").FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
							kit.Field(c, kit.FieldProps{Title: "标题", Key: "knote-title-field"}, func() {
								workspaceControlInput(c, "knote-title", &k.noteTitle).Label("Knowledge note title").FillWidth().Disabled(k.busy)
							})
							kit.Field(c, kit.FieldProps{Title: "内容", Key: "knote-content-field"}, func() {
								workspaceControlTextArea(c, "knote-content", &k.noteContent).Label("Knowledge note content").Placeholder("Markdown 内容…").Height(148).FillWidth().Disabled(k.busy)
							})
							ui.Row(c.Key("knote-actions")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
								kit.Button(c, "取消", kit.ButtonProps{Key: "knote-cancel", Kind: kit.Ghost, Disabled: k.busy, OnClick: k.clearForm})
								kit.Button(c, "保存笔记", kit.ButtonProps{
									Key:      "knote-save",
									Kind:     kit.Primary,
									Busy:     k.busy,
									Disabled: strings.TrimSpace(k.noteTitle) == "",
									OnClick:  p.addWorkspaceCompanionKnowledgeNote,
								}).Label("Save group knowledge note")
							})
						})

					case "file":
						ui.Column(c.Key("knowledge-file-form")).FillWidth().MaxWidth(560).AlignSelf(ui.Center).Gap(theme.Space4).Children(func() {
							ui.Text(c, "引用文件").FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
							ui.Row(c.Key("kfile-path-row")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
								ui.Box(c.Key("kfile-path-wrap")).Grow(1).MinWidth(0).Children(func() {
									workspaceControlInput(c, "kfile-path", &k.filePath).Label("Knowledge file path").Placeholder("群聊文件夹内相对路径（.md / .txt）").FillWidth().Disabled(k.busy)
								})
								kit.Button(c, "预览文件", kit.ButtonProps{
									Key:      "kfile-preview-btn",
									Kind:     kit.Secondary,
									Busy:     k.busy,
									Disabled: strings.TrimSpace(k.filePath) == "",
									OnClick:  p.previewWorkspaceCompanionKnowledgeFile,
								}).Label("Preview group knowledge file")
							})
							if prev := k.filePreview; prev != nil {
								ui.Column(c.Key("kfile-preview-box")).FillWidth().Padding(10).Gap(6).
									Radius(theme.RadiusSmall).Background(theme.UI(pl.Subtle)).Children(func() {
									ui.Row(c.Key("kfile-preview-meta")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
										ui.Text(c, prev.Path).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
										ui.Text(c, "SHA-256 "+pluginShortDigest(prev.SHA256)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Tooltip(prev.SHA256)
										ui.Text(c, fmt.Sprintf("%d B", prev.Bytes)).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
									})
									excerpt := prev.Content
									if r := []rune(excerpt); len(r) > 240 {
										excerpt = string(r[:240]) + "…"
									}
									ui.Text(c, excerpt).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).Wrap().FillWidth()
									kit.Field(c, kit.FieldProps{Title: "条目标题", Key: "kfile-title-field"}, func() {
										workspaceControlInput(c, "kfile-title", &k.fileTitle).Label("Knowledge file title").FillWidth().Disabled(k.busy)
									})
								})
							}
							ui.Row(c.Key("kfile-actions")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
								kit.Button(c, "取消", kit.ButtonProps{Key: "kfile-cancel", Kind: kit.Ghost, Disabled: k.busy, OnClick: k.clearForm})
								kit.Button(c, "确认引用", kit.ButtonProps{
									Key:      "kfile-pin-btn",
									Kind:     kit.Primary,
									Busy:     k.busy,
									Disabled: k.filePreview == nil,
									OnClick:  p.pinWorkspaceCompanionKnowledgeFile,
								}).Label("Confirm pin group knowledge file")
							})
						})

					case "edit":
						ui.Column(c.Key("knowledge-edit-form")).FillWidth().MaxWidth(560).AlignSelf(ui.Center).Gap(theme.Space4).Children(func() {
							ui.Text(c, "编辑条目").FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
							kit.Field(c, kit.FieldProps{Title: "标题", Key: "kedit-title-field"}, func() {
								workspaceControlInput(c, "kedit-title", &k.editTitle).Label("Edit knowledge title").FillWidth().Disabled(k.busy)
							})
							kit.Field(c, kit.FieldProps{Title: "内容", Key: "kedit-content-field"}, func() {
								workspaceControlTextArea(c, "kedit-content", &k.editContent).Label("Edit knowledge content").Height(148).FillWidth().Disabled(k.busy)
							})
							ui.Row(c.Key("kedit-actions")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
								kit.Button(c, "取消", kit.ButtonProps{Key: "kedit-cancel", Kind: kit.Ghost, Disabled: k.busy, OnClick: k.clearForm})
								kit.Button(c, "保存修改", kit.ButtonProps{
									Key:      "kedit-save",
									Kind:     kit.Primary,
									Busy:     k.busy,
									Disabled: strings.TrimSpace(k.editTitle) == "",
									OnClick:  p.saveEditedWorkspaceCompanionKnowledge,
								}).Label("Save edited group knowledge")
							})
						})

					case "refresh":
						ui.Column(c.Key("knowledge-refresh-form")).FillWidth().MaxWidth(560).AlignSelf(ui.Center).Gap(theme.Space4).Children(func() {
							ui.Text(c, "刷新复核 · "+k.refreshItem.Title).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
							if prev := k.refreshPreview; prev != nil {
								ui.Row(c.Key("kref-meta")).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c, prev.Path).FontSize(workspaceFontCaption).TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
									ui.Text(c, "SHA-256 "+pluginShortDigest(prev.SHA256)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Tooltip(prev.SHA256)
								})
								excerpt := prev.Content
								if r := []rune(excerpt); len(r) > 240 {
									excerpt = string(r[:240]) + "…"
								}
								ui.Text(c, excerpt).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).Wrap().FillWidth()
							} else if k.busy {
								ui.Text(c, "正在读取最新文件…").FontSize(workspaceFontCaption).TextColor(t.TextMuted)
							}
							ui.Row(c.Key("kref-actions")).FillWidth().Justify(ui.End).Gap(8).Children(func() {
								kit.Button(c, "取消", kit.ButtonProps{Key: "kref-cancel", Kind: kit.Ghost, Disabled: k.busy, OnClick: k.clearForm})
								kit.Button(c, "确认更新", kit.ButtonProps{
									Key:      "kref-commit",
									Kind:     kit.Primary,
									Busy:     k.busy,
									Disabled: k.refreshPreview == nil,
									OnClick:  p.commitRefreshWorkspaceCompanionKnowledgeFile,
								}).Label("Confirm refresh group knowledge")
							})
						})
					}
					return
				}

				// Items list.
				if len(k.items) == 0 {
					label := "暂无群组知识"
					if k.loading {
						label = "正在加载…"
					}
					ui.Column(c.Key("knowledge-empty")).FillWidth().Padding(24).AlignItems(ui.Center).Children(func() {
						ui.Text(c, label).FontSize(workspaceFontCaption).TextColor(t.TextMuted)
					})
				} else {
					for i, item := range k.items {
						if i > 0 {
							kit.Divider(c, false)
						}
						stLabel, stBg, stFg := companionKnowledgeStatusChip(pl, item.Status)
						ui.Column(c.Key("kitem-" + item.ID)).FillWidth().Gap(theme.Space2).Children(func() {
							ui.Row(c.Key("kitem-head-" + item.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
								ui.Text(c, item.Title).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
								workspacePluginChip(c, "kst-"+item.ID, stLabel, stBg, stFg)
								kit.Text(c, companionKnowledgeSourceLabel(item.Source.Kind), kit.TextProps{Key: "ksrc-" + item.ID, Role: kit.RoleCaption, Tone: kit.ToneSecondary})
								if item.StaleReason != "" {
									workspacePluginChip(c, "kstale-"+item.ID, companionKnowledgeStaleLabel(item.StaleReason), theme.UI(pl.DangerBg), theme.UI(pl.Danger))
								}
							})
							if item.Source.Kind == hub.CompanionKnowledgeSourceFile && item.Source.Path != "" {
								ui.Row(c.Key("kitem-src-" + item.ID)).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
									ui.Text(c, item.Source.Path).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Grow(1).MinWidth(0)
									ui.Text(c, pluginShortDigest(item.Source.SHA256)).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Tooltip(item.Source.SHA256)
								})
							}
							if strings.TrimSpace(item.Content) != "" {
								preview := item.Content
								if r := []rune(preview); len(r) > 220 {
									preview = string(r[:220]) + "…"
								}
								ui.Text(c, preview).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Text).Wrap().FillWidth()
							}
							if !v.group.Deleted {
								ui.Row(c.Key("kitem-acts-" + item.ID)).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
									if item.Status == hub.CompanionKnowledgeCandidate {
										kit.Button(c, "确认", kit.ButtonProps{
											Key:      "kconfirm-" + item.ID,
											Kind:     kit.Secondary,
											Disabled: k.busy || readOnly,
											OnClick:  func() { p.confirmWorkspaceCompanionKnowledge(item) },
										}).Label("Confirm knowledge " + item.Title)
									}
									if item.Status == hub.CompanionKnowledgeStale && item.Source.Kind == hub.CompanionKnowledgeSourceFile {
										kit.Button(c, "刷新复核", kit.ButtonProps{
											Key:      "krefresh-" + item.ID,
											Kind:     kit.Secondary,
											Disabled: k.busy || readOnly,
											OnClick:  func() { p.startRefreshWorkspaceCompanionKnowledgeFile(item) },
										}).Label("Refresh knowledge " + item.Title)
									}
									if item.Status != hub.CompanionKnowledgeArchived {
										kit.Button(c, "编辑", kit.ButtonProps{
											Key:      "kedit-" + item.ID,
											Kind:     kit.Ghost,
											Disabled: k.busy || readOnly,
											OnClick: func() {
												k.clearForm()
												k.formMode = "edit"
												k.editItem = item
												k.editTitle = item.Title
												k.editContent = item.Content
												k.problem = ""
											},
										}).Label("Edit knowledge " + item.Title)
										kit.Button(c, "归档", kit.ButtonProps{
											Key:      "karchive-" + item.ID,
											Kind:     kit.Ghost,
											Disabled: k.busy || readOnly,
											OnClick:  func() { p.archiveWorkspaceCompanionKnowledge(item) },
										}).Label("Archive knowledge " + item.Title)
									}
									ui.Box(c.Key("kitem-act-spacer-" + item.ID)).Grow(1)
									if k.deleteConfirmID == item.ID {
										kit.Button(c, "确认删除", kit.ButtonProps{
											Key:      "kdel-yes-" + item.ID,
											Kind:     kit.Danger,
											Disabled: k.busy || readOnly,
											OnClick:  func() { p.deleteWorkspaceCompanionKnowledge(item) },
										}).Label("Confirm delete knowledge " + item.Title)
										kit.Button(c, "取消", kit.ButtonProps{
											Key:      "kdel-no-" + item.ID,
											Kind:     kit.Ghost,
											Disabled: k.busy,
											OnClick:  func() { k.deleteConfirmID = "" },
										})
									} else {
										kit.Button(c, "删除", kit.ButtonProps{
											Key:      "kdel-" + item.ID,
											Kind:     kit.Ghost,
											Disabled: k.busy || readOnly,
											OnClick:  func() { k.deleteConfirmID = item.ID },
										}).Label("Delete knowledge " + item.Title)
									}
								})
							}
						})
					}
					if k.hasMore {
						ui.Row(c.Key("knowledge-more-row")).FillWidth().Justify(ui.Center).Children(func() {
							kit.Button(c, "加载更多", kit.ButtonProps{
								Key:     "knowledge-more",
								Kind:    kit.Secondary,
								Busy:    k.loading,
								OnClick: func() { p.loadWorkspaceCompanionKnowledge(true) },
							}).Label("Load more group knowledge")
						})
					}
				}
			})
		})
	})
}
