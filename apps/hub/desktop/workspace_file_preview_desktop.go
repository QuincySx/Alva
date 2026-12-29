//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"io/fs"
	"path"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

func (p *NativePage) loadWorkspaceFilePanel(_ *hub.WorkspaceTab) {
	if tree := p.workspaceFileTreeTab(); tree != nil && !p.workspaceFileTree(tree).hidden {
		p.ensureWorkspaceFiles(tree)
	}
	p.pollWorkspaceFileChanges()
	p.loadWorkspaceFile(false, false, false)
}

func (p *NativePage) buildWorkspaceFilePanel(c *ui.Context, tab *hub.WorkspaceTab) {
	p.buildWorkspaceFilePreview(c, p.workspaceResourceSession(), tab, p.workspaceFileTreeTab())
}

func (p *NativePage) describeWorkspaceFileTab(tab *hub.WorkspaceTab) workspacePanelTab {
	appearance := workspacePanelTab{label: workspacePreviewPath(tab), icon: "file-text"}
	if tab.Kind == "file" && tab.File != nil && !workspaceFileMarkdown(tab.File.Path, product.WorkspaceResourceBody{}) {
		appearance.kitIcon = icon.Code
	}
	if tab.BranchID == p.detail.Session.ActiveBranchID {
		change := p.workspaceFileChange(appearance.label, false)
		if change.Badge != "" {
			appearance.suffix = func(c *ui.Context) {
				kit.Badge(c, change.Badge, kit.BadgeProps{Tone: change.Tone, Key: "git-status"}).AlignSelf(ui.Center).Tooltip(change.Label).Label(change.Label)
			}
		}
	}
	return appearance
}

func sameWorkspaceFileTab(a, b hub.WorkspaceTab) bool {
	if a.BranchID != b.BranchID {
		return false
	}
	if a.Kind == "git-file" && b.Kind == "file" && b.File != nil {
		return a.URI == b.File.Path
	}
	if b.Kind == "git-file" && a.Kind == "file" && a.File != nil {
		return b.URI == a.File.Path
	}
	return a.Kind == "file" && b.Kind == "file" && a.File != nil && b.File != nil &&
		a.URI == b.URI && a.TeamID == b.TeamID && a.WorkerID == b.WorkerID && a.TaskID == b.TaskID &&
		a.File.WorkspaceID == b.File.WorkspaceID && a.File.Path == b.File.Path
}

func reopenWorkspaceGitFileTab(open *hub.WorkspaceTab, next hub.WorkspaceTab) bool {
	if next.Kind != "file" || next.File == nil {
		return false
	}
	// The deleted file has returned to the workspace. Keep its tab position.
	open.Kind, open.URI, open.File = "file", "", next.File
	return true
}

func workspacePreviewPath(tab *hub.WorkspaceTab) string {
	if tab.File != nil {
		return tab.File.Path
	}
	if tab.Kind == "git-file" {
		return tab.URI
	}
	return tab.Title
}

func (p *NativePage) workspaceActiveFilePreview() *hub.WorkspaceTab {
	tab := p.workspaceActiveResource()
	if tab == nil {
		return nil
	}
	if tab.Kind == "file" || tab.Kind == "git-file" {
		return tab
	}
	if tab.Kind == "files" && (p.detail.Session.ID != p.selected || p.detail.Session.ActiveBranchID == tab.BranchID) {
		if tree := p.resources.files[tab.ID]; tree != nil {
			return tree.preview
		}
	}
	return nil
}

type workspaceFileRead struct {
	page         product.WorkspaceResourcePage
	source       *hub.WorkspaceFileSource
	binary       *workspaceBinaryPreview
	imageProblem string
	directBinary bool
}

var errWorkspaceFileScopeChanged = errors.New("文件的工作区或分支已变化。")

func (p *NativePage) readWorkspaceFilePreview(ctx context.Context, session string, location hub.WorkspaceTab, raw bool) (product.WorkspaceResourcePage, error) {
	if !raw {
		return p.api().WorkspaceResource(ctx, session, location)
	}
	body, err := p.api().ReadWorkspaceFileBytes(ctx, session, workspacePreviewSelection(location.File), location.Offset)
	return product.WorkspaceResourcePage{Body: body}, err
}

func workspacePreviewSelection(f *hub.WorkspaceFileSource) product.WorkspaceReferenceSelection {
	return product.WorkspaceReferenceSelection{ID: f.ID, BranchID: f.BranchID, WorkspaceID: f.WorkspaceID, Path: f.Path, Name: f.Name, Kind: f.Kind, Revision: f.Revision, Bytes: f.Bytes}
}

func (p *NativePage) pinWorkspaceFilePreview(ctx context.Context, session string, location hub.WorkspaceTab) (hub.WorkspaceTab, error) {
	pinned, err := p.api().WorkspaceFileTab(ctx, session, workspacePreviewPath(&location))
	if err != nil {
		return hub.WorkspaceTab{}, err
	}
	if pinned.BranchID != location.BranchID || location.File != nil && pinned.File.WorkspaceID != location.File.WorkspaceID {
		return hub.WorkspaceTab{}, errWorkspaceFileScopeChanged
	}
	location.Kind, location.Title, location.File = "file", pinned.Title, pinned.File
	return location, nil
}

func appendWorkspaceFilePreview(previous, next product.WorkspaceResourcePage) product.WorkspaceResourcePage {
	next.Body.Data = append(previous.Body.Data[:len(previous.Body.Data):len(previous.Body.Data)], next.Body.Data...)
	next.Body.Offset, next.Body.Binary, next.Body.MediaType = 0, previous.Body.Binary, previous.Body.MediaType
	return next
}

func (p *NativePage) workspaceFileReadProblem(err error, recoverable bool) {
	r := &p.resources
	r.fileMedia.reset()
	r.problem = workspaceResourceProblem(err, "无法读取这个文件：")
	if errors.Is(err, product.ErrWorkspaceReferenceChanged) {
		r.problem = "文件已变化或已移除。"
	} else if errors.Is(err, errWorkspaceFileScopeChanged) {
		r.problem = err.Error()
	}
	r.fileRefresh.recovering = recoverable && (errors.Is(err, product.ErrWorkspaceReferenceChanged) || errors.Is(err, fs.ErrNotExist))
}

func (p *NativePage) acceptWorkspaceFileRead(current, location *hub.WorkspaceTab, read workspaceFileRead, picture workspaceFileImage) {
	r := &p.resources
	if current.Kind == "file" {
		current.File = location.File
	}
	if r.filePages == nil {
		r.filePages = make(map[string]workspaceFileRead)
	}
	read.source = location.File
	r.page, r.filePages[current.ID] = read.page, read
	if picture.bitmap != nil {
		r.fileImage = picture
		r.recentImages.remember(picture)
	}
	r.problem, r.fileRefresh.recovering = "", false
	p.syncWorkspaceFileMedia()
}

// loadWorkspaceFile restores an already read tab, or explicitly reads its
// first/next range. Each read checks the pinned revision before appending.
func (p *NativePage) loadWorkspaceFile(reread, appendRange, raw bool) {
	tab := p.workspaceActiveFilePreview()
	if tab == nil || p.resources.loading {
		return
	}
	temporary := p.workspaceActiveResource().Kind == "files"
	r := &p.resources
	read, cached := r.filePages[tab.ID]
	previous := read.page
	binaryAccess := raw && previous.Body.Binary
	reusePage := !reread && !appendRange && !raw && cached
	imageEnabled := !p.disabled["preview.image"]
	pictureCache := r.fileImage
	recent := r.recentImages
	if reusePage {
		r.page = previous
		r.raw = read.directBinary
		if !imageEnabled || !workspaceFileIsImage(previous.Body) || pictureCache.matches(read.source) || read.imageProblem != "" {
			p.syncWorkspaceFileMedia()
			return
		}
	}
	if reread {
		pictureCache = workspaceFileImage{}
	}
	if appendRange && (!cached || !previous.Body.HasMore || previous.Body.Limited) {
		return
	}
	if tab.Kind == "git-file" && !reread && !cached && p.workspaceFileChange(workspacePreviewPath(tab), false).Missing {
		p.workspaceFileReadProblem(fs.ErrNotExist, true)
		return
	}
	p.observeWorkspaceResources()
	find, query, metadata := r.find, r.findQuery, r.metadata
	mode, line := r.fileMode, r.codeLine
	p.closeWorkspaceResourcePage()
	if appendRange {
		r.codeLine = line
	}
	r.find, r.findQuery, r.metadata = find, query, metadata
	r.fileMode = mode
	r.raw = raw
	r.page = previous
	r.loading = true
	ctx, cancel := context.WithCancel(p.ctx)
	r.cancel = cancel
	epoch, session, location := r.epoch, p.selected, *tab
	id, branch, relative := tab.ID, tab.BranchID, workspacePreviewPath(tab)
	if location.Kind == "git-file" && read.source != nil {
		location.Kind, location.File = "file", read.source
	}
	location.Offset = 0
	if appendRange {
		location.Offset = previous.Body.NextOffset
	}
	go func() {
		defer cancel()
		var next workspaceFileRead
		var err error
		if reread || location.File == nil {
			location, err = p.pinWorkspaceFilePreview(ctx, session, location)
		}
		mediaType := previous.Body.MediaType
		if reusePage {
			next = read
		} else if err == nil && (!binaryAccess || reread) {
			next.page, err = p.readWorkspaceFilePreview(ctx, session, location, false)
			body := next.page.Body
			next.directBinary = !appendRange && !workspaceFileIsImage(body) && projectfiles.IsCompiledBinary(body.Title, body.Data)
			binaryAccess = binaryAccess && next.page.Body.Binary
			binaryAccess = binaryAccess || next.directBinary
			mediaType = next.page.Body.MediaType
		}
		if err == nil && binaryAccess {
			next.page, err = p.readWorkspaceFilePreview(ctx, session, location, true)
			// Later ranges can contain entirely printable bytes. Keep the
			// first range's classification for the whole binary preview.
			next.page.Body.Binary, next.page.Body.MediaType = true, mediaType
			if !reread {
				next.imageProblem = read.imageProblem
				next.directBinary = next.directBinary || read.directBinary
			}
		}
		if err == nil && appendRange {
			next.page = appendWorkspaceFilePreview(previous, next.page)
		}
		var inspection projectfiles.BinaryInspection
		if err == nil && binaryAccess && !appendRange {
			inspection = projectfiles.InspectBinary(next.page.Body.Data)
		}
		var picture workspaceFileImage
		if err == nil && imageEnabled && !binaryAccess && workspaceFileIsImage(next.page.Body) {
			if !reread && !pictureCache.matches(location.File) {
				pictureCache = recent.lookup(location.File)
			}
			picture, next.imageProblem, err = p.readWorkspaceFilePicture(ctx, session, location, pictureCache)
		}
		p.dispatch(func() {
			if r.epoch != epoch || p.selected != session || r.session != session {
				return
			}
			r.loading, r.cancel = false, nil
			current := p.workspaceActiveFilePreview()
			if current == nil || current.ID != id || current.BranchID != branch || workspacePreviewPath(current) != relative {
				return
			}
			if err != nil {
				p.workspaceFileReadProblem(err, current.File != nil || current.Kind == "git-file" || location.File != nil)
				return
			}
			if binaryAccess {
				r.raw = true
				next.binary = read.binary
				if !appendRange || next.binary == nil {
					next.binary = &workspaceBinaryPreview{inspection: inspection, selectedHexRow: -1, selectedOffset: -1, jumpOffset: -1}
				} else {
					next.binary.jumpOffset, next.binary.jumpAlign = previous.Body.NextOffset, ui.Start
				}
			}
			if !binaryAccess && (next.page.Body.Binary || previous.Body.Binary) {
				r.raw, r.fileMode = false, 0
			}
			p.acceptWorkspaceFileRead(current, &location, next, picture)
			if temporary {
				current.Title = location.Title
			}
			if reread {
				p.workspaceResourceSession().scroll[current.ID] = &ui.ScrollState{}
			}
			// The buffer always begins at byte zero; only its scroll position
			// belongs in the durable view. Never reopen a suffix as line one.
			if !temporary && (current.Offset != 0 || reread && current.Kind == "file") {
				current.Offset = 0
				p.changedWorkspaceResources()
			}
		})
	}()
}

func (p *NativePage) showWorkspaceFileRaw() {
	tab := p.workspaceActiveFilePreview()
	r := &p.resources
	if tab == nil || r.loading || r.workspaceFileBinaryLabel(tab) == "" {
		return
	}
	if !r.raw && r.filePages[tab.ID].binary == nil {
		p.loadWorkspaceFile(false, false, true)
		return
	}
	r.fileRefresh.stop()
	r.epoch++
	r.raw = !r.raw
	p.syncWorkspaceFileMedia()
	if !r.raw && workspaceFileIsImage(r.page.Body) {
		p.loadWorkspaceFile(false, false, false)
	}
}

func (r *workspaceResourcesState) closeFileFind() {
	r.find, r.findFocus, r.findQuery = false, false, ""
	r.findIndex, r.findTotal, r.findJumpPending = 0, 0, false
}

func (p *NativePage) openWorkspaceFileFind() {
	r := &p.resources
	if r.problem != "" || len(r.page.Body.Data) == 0 || r.page.Body.Binary {
		return
	}
	if r.code != nil {
		if sel := strings.TrimSpace(r.code.SelectedText()); sel != "" && len(sel) <= 120 && !strings.ContainsAny(sel, "\r\n") {
			r.findQuery = sel
			r.findIndex = 0
		}
	}
	r.find, r.findFocus, r.findJumpPending = true, true, true
}

func (p *NativePage) triggerWorkspaceFileDecode() {
	r := &p.resources
	var src string
	if r.code != nil {
		src = strings.TrimSpace(r.code.SelectedText())
	}
	if src == "" && len(r.page.Body.Data) > 0 && !r.page.Body.Binary {
		src = workspaceResourceText(r.page.Body.Data, r.page.Body.Offset)
	}
	r.decodeResults = decodeTextPayload(src)
	r.decodeSelected = 0
	r.decodeOpen = true
}

func (p *NativePage) buildWorkspaceFilePreviewMenu(c *ui.Context, m *ui.Menu, tab *hub.WorkspaceTab, name string, diffOpen, missing bool) {
	r := &p.resources
	// Temporary previews share one tab ID. The path and read epoch keep a
	// selection scoped even if a preview changes away and then back.
	key := p.workspaceResourceReadingMenuKey(tab) + name + "\x00" + strconv.FormatUint(r.epoch, 10) + "\x00"
	if !diffOpen {
		body := r.page.Body
		if r.problem == "" && len(body.Data) > 0 && !body.Binary {
			if m.Item("在文件中查找…").ID(key + "file-find").Chosen() {
				p.openWorkspaceFileFind()
			}
			if m.Item("跳转到行…").ID(key + "file-goto").Chosen() {
				r.gotoOpen, r.gotoFocus = true, true
			}
			fmtLabel := "格式化代码"
			if r.codeFormatted {
				fmtLabel = "恢复原始格式"
			}
			if m.Item(fmtLabel).ID(key + "file-format").Chosen() {
				r.codeFormatted = !r.codeFormatted
				r.code = nil
			}
			if m.Item("解码内容 / 选中文本").ID(key + "file-decode").Chosen() {
				p.triggerWorkspaceFileDecode()
			}
			wrapLabel := "开启自动换行"
			if r.codeWrap {
				wrapLabel = "关闭自动换行"
			}
			if m.Item(wrapLabel).ID(key + "file-wrap").Chosen() {
				r.codeWrap = !r.codeWrap
			}
			if m.Item("复制全文").ID(key + "file-copy-all").Chosen() {
				text := workspaceResourceText(body.Data, body.Offset)
				if r.codeFormatted {
					if formatted, _, changed := formatCodeText(name, text); changed {
						text = formatted
					}
				}
				c.WriteClipboard(text)
				c.Toast("已复制全文")
			}
			m.Separator()
		}
		if m.Item("刷新当前资料").ID(key + "refresh").Disabled(r.loading).Chosen() {
			p.loadWorkspaceFile(true, false, r.raw)
		}
		if label := r.workspaceFileBinaryLabel(tab); label != "" {
			if m.Item(label).ID(key + label).Disabled(r.loading).Chosen() {
				p.showWorkspaceFileRaw()
			}
		}
		if m.Item("查看校验信息").ID(key + "metadata").Chosen() {
			r.metadata = !r.metadata
		}
		m.Separator()
	}
	session := p.detail.Session
	relative := filepath.FromSlash(name)
	validPath := session.ID == p.selected && session.ActiveBranchID == tab.BranchID && filepath.IsAbs(session.Workspace) &&
		relative != "." && hub.ValidGitReviewPath(relative)
	absolute := filepath.Join(session.Workspace, relative)
	if m.Item("复制路径").ID(key + "copy-path").Disabled(!validPath).Chosen() {
		c.WriteClipboard(absolute)
	}
	if m.Item("复制相对路径").ID(key + "copy-relative").Disabled(!validPath).Chosen() {
		c.WriteClipboard(name)
	}
	if validPath && !missing && tab.File != nil && r.problem == "" && (p.window != nil || p.data.showItem != nil) &&
		m.Item("在 Finder 中显示").ID(key+"reveal").Chosen() {
		if err := p.dataShowItem(absolute); err != nil {
			c.Toast(workspaceResourceProblem(err, "无法显示文件位置："))
		}
	}
}

func buildWorkspaceFileBreadcrumb(c *ui.Context, name, format string) {
	parent, basename := path.Split(name)
	hint := name
	if format != "" {
		hint += " · " + format
	}
	ui.Row(c.Key("file-path")).Label("Resource path").Description(hint).Tooltip(hint).
		Grow(1).MinWidth(0).AlignItems(ui.Center).Clip().Children(func() {
		if parent != "" {
			parents := strings.ReplaceAll(strings.TrimSuffix(parent, "/"), "/", " / ") + " /\u00a0"
			kit.Text(c, parents, kit.TextProps{Tone: kit.ToneSecondary, SingleLine: true, Key: "parents"}).MinWidth(0).Shrink(1).TruncateStart()
		}
		kit.Text(c, basename, kit.TextProps{Strong: true, SingleLine: true, Key: "filename"}).MinWidth(0).MaxWidthPercent(100).Shrink(0).TruncateMiddle()
	})
}

func workspaceFileIconButton(c *ui.Context, glyph icon.Name, label string, props kit.IconButtonProps) ui.Element {
	button := kit.IconButton(c, glyph, label, props).AlignSelf(ui.Center)
	colors := theme.Of(c)
	switch {
	case props.Selected:
		button.Background(theme.UI(colors.Border)).TextColor(theme.UI(colors.Text))
	case !button.IsDisabled() && (button.Hovered() || button.Pressed()):
		button.Background(theme.UI(colors.Hover)).TextColor(theme.UI(colors.Text))
	}
	return button
}

func (p *NativePage) buildWorkspaceFilePreview(c *ui.Context, s *workspaceResourceSession, tab, treeTab *hub.WorkspaceTab) {
	r := &p.resources
	name, binaryFormat := "", ""
	var change workspaceFileChange
	var binary *workspaceBinaryPreview
	diffOpen, markdownFile := false, false
	if tab != nil {
		name = workspacePreviewPath(tab)
		if p.detail.Session.ID == p.selected && p.detail.Session.ActiveBranchID == tab.BranchID {
			change = p.workspaceFileChange(name, false)
			diffOpen = p.workspaceFileDiffOpen()
		}
		x := p.previewContext(tab)
		x.Raw = false
		first := p.firstPreview(x)
		markdownFile = !r.page.Body.Binary && (workspaceFileMarkdown(name, r.page.Body) || first != "" && first != "preview.code")
		if !diffOpen && r.raw && r.page.Body.Binary && r.problem == "" {
			binary = r.filePages[tab.ID].binary
			if binary != nil {
				binaryFormat = binary.inspection.Format
				if binaryFormat == "" {
					binaryFormat = "未知二进制格式"
				}
			}
		}
	}
	if diffOpen {
		r.closeFileFind()
	}
	var tree *workspaceFileTree
	if treeTab != nil {
		tree = p.workspaceFileTree(treeTab)
	}
	headerBorder := c.Theme().Border.Alpha(.65)
	ui.Row(c.Key("file-header")).Label("Resource path and find").FillWidth().Height(40).Shrink(0).
		Padding(0, theme.Space3).Gap(theme.Space1).AlignItems(ui.Center).Background(c.Theme().Surface).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, headerBorder, 0)
		}).Children(func() {
		if tab == nil {
			ui.Spacer(c).Grow(1)
		} else {
			buildWorkspaceFileBreadcrumb(c, name, binaryFormat)
		}
		ui.Row(c.Key("file-header-actions")).Label("Resource file actions").Shrink(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			if tab != nil {
				if diffOpen {
					diff := &r.fileChanges.diff
					if diff.loaded && diff.problem == "" {
						p.buildGitExcerptButton(c, diff.request, diff.view)
					}
				} else if binary == nil && !change.Missing {
					p.buildCodeExcerptButton(c, tab)
				}
				if diffOpen || change.CanDiff {
					label := "查看改动"
					if diffOpen {
						label = "返回文件"
					}
					workspaceFileIconButton(c, icon.FileDiff, label, kit.IconButtonProps{Key: "file-diff-toggle", Selected: diffOpen, OnClick: p.toggleWorkspaceFileDiff}).
						Description(change.Label)
				}
				if !diffOpen {
					if label := r.workspaceFileBinaryLabel(tab); label != "" {
						workspaceFileIconButton(c, icon.Binary, label, kit.IconButtonProps{Key: "file-binary-mode", Busy: r.loading, Selected: r.raw, OnClick: p.showWorkspaceFileRaw})
					}
				}
				if binary != nil && len(binary.inspection.Fields) > 0 {
					label := "查看文件结构"
					if binary.showStructure {
						label = "返回十六进制"
					}
					workspaceFileIconButton(c, icon.TableProperties, label, kit.IconButtonProps{Key: "file-binary-structure", Selected: binary.showStructure, Disabled: r.loading, OnClick: func() { binary.showStructure = !binary.showStructure }})
				}
				if !diffOpen && markdownFile && !change.Missing && r.problem == "" && r.page.Body.Title != "" {
					label := "查看源码"
					if r.fileMode == 1 {
						label = "查看预览"
					}
					workspaceFileIconButton(c, icon.FileSearchCorner, label, kit.IconButtonProps{Key: "file-markdown-mode", Selected: r.fileMode == 1, OnClick: func() {
						r.fileMode = 1 - r.fileMode
						r.raw, r.code = r.fileMode == 1, nil
						if !r.raw {
							r.closeFileFind()
						}
					}})
				}
			}
			if tree != nil {
				tooltip := "隐藏项目文件树"
				if tree.hidden {
					tooltip = "显示项目文件树"
				}
				workspaceFileIconButton(c, icon.List, "项目文件树", kit.IconButtonProps{Key: "preview-tree", Selected: !tree.hidden, Tooltip: tooltip,
					OnClick: func() { p.toggleWorkspaceFileTree(treeTab, tree) }}).Expanded(!tree.hidden)
			} else if tab != nil && p.detail.Session.ID == p.selected && p.detail.Session.ActiveBranchID == tab.BranchID {
				workspaceFileIconButton(c, icon.List, "项目文件树", kit.IconButtonProps{Key: "preview-tree", Tooltip: "打开项目文件树", OnClick: p.showWorkspaceFileTree}).Expanded(false)
			}
			if tab != nil {
				workspaceFileIconButton(c, icon.More, "文件操作", kit.IconButtonProps{Key: "resource-reading-options", Tooltip: "更多文件操作"}).Menu(func(m *ui.Menu) {
					p.buildWorkspaceFilePreviewMenu(c, m, tab, name, diffOpen, change.Missing)
				})
			}
		})
	})
	ui.Row(c.Key("file-preview-split")).Label("Project file reading surface").FillWidth().Grow(1).MinHeight(0).
		Gap(0).AlignItems(ui.Stretch).Background(c.Theme().Surface).Children(func() {
		if tree != nil && !tree.hidden {
			workspaceBrowserTreeCard(c, "preview-tree-panel", "File preview project tree", func(panel ui.Element) ui.Element {
				return panel.Description("项目文件树。按 F5 刷新。").
					ContextMenu(func(m *ui.Menu) { p.buildWorkspaceFileTreeMenu(m, treeTab, tree) }).
					OnShortcut(0, ui.KeyF5, func() { p.refreshWorkspaceFileTree(treeTab, tree) })
			}, func() { p.buildWorkspaceFilesBrowser(c, treeTab, tree) })
		}
		ui.Column(c.Key("file-preview-content")).Label("Project file preview").Grow(1).MinWidth(0).MinHeight(0).Clip().
			OnShortcut(ui.Cmd, ui.KeyF, p.openWorkspaceFileFind).
			OnShortcut(ui.Ctrl, ui.KeyF, p.openWorkspaceFileFind).
			OnShortcut(ui.Cmd, ui.KeyG, func() {
				if r.problem == "" && len(r.page.Body.Data) > 0 && !r.page.Body.Binary {
					r.gotoOpen, r.gotoFocus = true, true
				}
			}).
			OnShortcut(ui.Ctrl, ui.KeyG, func() {
				if r.problem == "" && len(r.page.Body.Data) > 0 && !r.page.Body.Binary {
					r.gotoOpen, r.gotoFocus = true, true
				}
			}).
			OnShortcut(ui.Cmd|ui.Shift, ui.KeyD, p.triggerWorkspaceFileDecode).
			OnShortcut(ui.Ctrl|ui.Shift, ui.KeyD, p.triggerWorkspaceFileDecode).
			Children(func() {
			if tab == nil {
				kit.EmptyState(c, kit.EmptyStateProps{Icon: icon.File, Title: "选择文件以预览", Key: "file-unselected"}).Grow(1)
				return
			}
			if diffOpen {
				p.buildWorkspaceFileDiff(c)
				p.buildFileSelectionPopover(c, tab, true)
				return
			}
			p.buildWorkspaceFilePreviewContent(c, s, tab, name)
			p.buildFileSelectionPopover(c, tab, false)
		})
	})
}

func (p *NativePage) buildWorkspaceFilePreviewContent(c *ui.Context, s *workspaceResourceSession, tab *hub.WorkspaceTab, name string) {
	r := &p.resources
	if r.problem != "" || r.page.Body.Binary {
		r.closeFileFind()
		r.gotoOpen = false
	}
	if r.find {
		buildCodeFindBar(c, codeFindBarProps{
			Key:           "file-find",
			InputLabel:    "Find in currently loaded content",
			Placeholder:   "查找当前载入内容",
			CloseLabel:    "Close resource find",
			Query:         &r.findQuery,
			Focus:         &r.findFocus,
			CaseSensitive: &r.findCaseSensitive,
			Index:         r.findIndex,
			Total:         r.findTotal,
			OnChange: func() {
				r.findIndex = 0
				r.findJumpPending = true
			},
			OnStep: func(delta int) {
				if r.findTotal <= 0 {
					return
				}
				r.findIndex = (r.findIndex + delta + r.findTotal) % r.findTotal
				r.findJumpPending = true
			},
			OnClose: r.closeFileFind,
		})
	}
	if r.gotoOpen {
		maxLine := 0
		if r.code != nil && r.code.Buffer != nil {
			maxLine = r.code.Buffer.LineCount()
		}
		buildCodeGotoLineBar(c, "file-goto", &r.gotoQuery, &r.gotoFocus, maxLine, func(line int) {
			r.codeLine = line
			if r.code != nil {
				r.code.ScrollTo(line - 1)
			}
		}, func() {
			r.gotoOpen, r.gotoFocus, r.gotoQuery = false, false, ""
		})
	}
	if r.problem != "" {
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyError, Title: "无法读取这个文件", Description: r.problem, Key: "file-read-error", Action: func() {
			kit.Button(c, "重新读取", kit.ButtonProps{Key: "file-reread", Icon: icon.Refresh, OnClick: func() { p.loadWorkspaceFile(true, false, r.raw) }})
		}}).Label("File read error")
		ui.Spacer(c).Grow(1)
		return
	}
	if r.page.Body.Title == "" {
		kit.EmptyState(c, kit.EmptyStateProps{Kind: kit.EmptyLoading, Title: "正在读取文件…", Key: "file-loading"})
		ui.Spacer(c).Grow(1)
		return
	}
	if !p.renderFilePreview(c, p.previewContext(tab)) {
		return
	}
	if r.decodeOpen {
		p.buildCodeDecodeDrawer(c, "file-decode-drawer", r.decodeResults, &r.decodeSelected, &r.decodeEditor, &r.decodeEditorText, func() {
			r.decodeOpen = false
		})
	}
	if r.page.Body.HasMore {
		body := r.page.Body
		border := c.Theme().Border
		ui.Row(c.Key("file-progress")).Label("File read progress").FillWidth().Shrink(0).
			Padding(theme.Space2, theme.Space4).Gap(theme.Space2).AlignItems(ui.Center).DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
			painter.Fill(ui.Rect{X: bounds.X + 1, Y: bounds.Y, W: bounds.W - 2, H: 1}, border, 0)
		}).Children(func() {
			if body.Limited {
				kit.Icon(c, icon.Info, kit.IconProps{Small: true, Tone: kit.ToneSecondary, Key: "preview-limit"})
				kit.Text(c, "已达预览上限", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "progress"}).Grow(1).MinWidth(0)
			} else {
				ui.Spacer(c).Grow(1)
				kit.Button(c, "继续读取", kit.ButtonProps{Kind: kit.Secondary, Key: "file-continue", Busy: r.loading, OnClick: func() { p.loadWorkspaceFile(false, true, r.raw) }}).Shrink(0)
			}
		})
	}
}
