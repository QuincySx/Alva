//go:build desktop

package knowledge

import (
	"context"
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/ailoom"
	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	ID   = "right.ailoom"
	Name = "知识库"
	Kind = "plugin:ailoom"
)

type panelState struct {
	tracker panels.Tracker

	root   string
	loaded bool
	layout ailoom.Layout
	notes  []ailoom.NoteSummary

	query           string
	lastSearchQuery string
	searchHits      []ailoom.SearchHit
	searching       bool
	searchGen       uint64

	selectedPath string
	selectedNote *ailoom.Note
	loadingList  bool
	loadingRead  bool
	saving       bool
	problem      string

	editing     bool
	editNew     bool
	editPath    string
	editTitle   string
	editContent string

	listGen    uint64
	readGen    uint64
	writeGen   uint64
	listCancel context.CancelFunc
	readCancel context.CancelFunc
}

func (s *panelState) cancelOps() {
	if s.listCancel != nil {
		s.listCancel()
		s.listCancel = nil
	}
	if s.readCancel != nil {
		s.readCancel()
		s.readCancel = nil
	}
	s.loadingList = false
	s.loadingRead = false
	s.searching = false
}

func (s *panelState) resetWorkspace(root string) {
	s.cancelOps()
	s.listGen++
	s.readGen++
	s.searchGen++
	s.writeGen++
	s.root = root
	s.loaded = false
	s.layout = ailoom.LayoutNone
	s.notes = nil
	s.query = ""
	s.lastSearchQuery = ""
	s.searchHits = nil
	s.selectedPath = ""
	s.selectedNote = nil
	s.saving = false
	s.problem = ""
	s.editing = false
	s.editNew = false
	s.editPath = ""
	s.editTitle = ""
	s.editContent = ""
}

type Host interface {
	panels.Host
	StageDraft(string) bool
}
type panel struct{ host Host }

func Bind(host Host) panels.Plugin {
	p := panel{host: host}
	state := &panelState{
		tracker: panels.NewTracker(Kind, Name),
	}
	return panels.Plugin{
		ID:   ID,
		Name: Name,
		Entries: []panels.Entry{
			{Kind: Kind, Title: Name, Icon: kiticon.Book},
		},
		Views: []panels.View{
			{
				Kind:   Kind,
				Icon:   "book-open",
				Reader: true,
				Load: func(*hub.WorkspaceTab) {
					p.ailoomEnsureLoaded(state)
				},
				Build: func(c *ui.Context, _ *hub.WorkspaceTab) {
					p.buildWorkspaceAiloomPanel(c, state)
				},
				Describe: func(*hub.WorkspaceTab) panels.TabAppearance {
					return panels.TabAppearance{Label: Name, Icon: "book-open", KitIcon: kiticon.Book}
				},
			},
		},
		Observe: func() {
			state.tracker.Observe(p.host, func(_ context.Context, root string) (string, error) {
				return ailoom.Digest(root)
			}, func(string) {
				if root := p.host.WorkspaceRoot(); root != "" && state.root == root {
					p.ailoomRefresh(state, root, false)
				}
			})
		},
		Stop: func() {
			state.tracker.Stop()
			state.cancelOps()
		},
		Reset: func(bool) {
			state.tracker.Reset("")
			state.resetWorkspace("")
		},
		Forget: func(string) {
			state.tracker.Forget()
		},
	}
}

func (p panel) ailoomEnsureLoaded(s *panelState) {
	root := p.host.WorkspaceRoot()
	if root != s.root {
		s.resetWorkspace(root)
	}
	if root != "" && !s.loaded && !s.loadingList {
		p.ailoomRefresh(s, root, true)
	}
}

func (p panel) ailoomRefresh(s *panelState, root string, autoSelect bool) {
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
	s.loadingList = true
	s.problem = ""
	go func() {
		layout := ailoom.DetectLayout(root)
		items, err := ailoom.List(root)
		digest, _ := ailoom.Digest(root)
		p.host.Dispatch(func() {
			cancel()
			if s.listGen != gen || s.root != root {
				return
			}
			s.listCancel = nil
			s.loadingList = false
			s.loaded = true
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.layout = layout
			s.notes = items
			if digest != "" {
				s.tracker.MarkSeen(digest)
			}
			if strings.TrimSpace(s.query) != "" {
				p.ailoomStartSearch(s, root, s.query)
			}
			if len(items) == 0 {
				s.selectedPath = ""
				s.selectedNote = nil
				return
			}
			stillExists := false
			for _, item := range items {
				if item.Path == s.selectedPath {
					stillExists = true
					break
				}
			}
			if autoSelect && !stillExists {
				p.ailoomLoadNote(s, root, items[0].Path)
			} else if stillExists && s.selectedPath != "" && !s.editing {
				p.ailoomLoadNote(s, root, s.selectedPath)
			}
		})
	}()
}

func (p panel) ailoomLoadNote(s *panelState, root, relPath string) {
	if root == "" || relPath == "" {
		return
	}
	if s.readCancel != nil {
		s.readCancel()
	}
	_, cancel := context.WithCancel(p.host.Context())
	s.readCancel = cancel
	s.readGen++
	gen := s.readGen
	s.selectedPath = relPath
	s.loadingRead = true
	s.problem = ""
	go func() {
		note, err := ailoom.Read(root, relPath)
		p.host.Dispatch(func() {
			cancel()
			if s.readGen != gen || s.root != root {
				return
			}
			s.readCancel = nil
			s.loadingRead = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.selectedNote = &note
		})
	}()
}

func (p panel) ailoomStartSearch(s *panelState, root, rawQuery string) {
	trimmed := strings.TrimSpace(rawQuery)
	s.lastSearchQuery = trimmed
	s.searchGen++
	gen := s.searchGen
	if trimmed == "" {
		s.searching = false
		s.searchHits = nil
		return
	}
	s.searching = true
	go func() {
		hits, err := ailoom.Search(root, trimmed)
		p.host.Dispatch(func() {
			if s.searchGen != gen || s.root != root {
				return
			}
			s.searching = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			s.searchHits = hits
		})
	}()
}

func (p panel) ailoomInit(s *panelState) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.saving {
		return
	}
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		note, err := ailoom.Init(root)
		digest, _ := ailoom.Digest(root)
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
				s.tracker.MarkSeen(digest)
			}
			s.selectedPath = note.Path
			s.selectedNote = &note
			s.editing = false
			p.ailoomRefresh(s, root, true)
		})
	}()
}

func (p panel) ailoomSave(s *panelState) {
	root := p.host.WorkspaceRoot()
	if root == "" || s.saving {
		return
	}
	relPath := strings.TrimSpace(s.editPath)
	if relPath == "" {
		s.problem = "请填写笔记路径"
		return
	}
	title := strings.TrimSpace(s.editTitle)
	content := s.editContent
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		note, err := ailoom.Write(root, relPath, title, content)
		digest, _ := ailoom.Digest(root)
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
				s.tracker.MarkSeen(digest)
			}
			s.selectedPath = note.Path
			s.selectedNote = &note
			s.editing = false
			s.editNew = false
			p.ailoomRefresh(s, root, false)
		})
	}()
}

func (p panel) ailoomTogglePin(s *panelState, relPath string, pinned bool) {
	root := p.host.WorkspaceRoot()
	if root == "" || relPath == "" || s.saving {
		return
	}
	s.writeGen++
	gen := s.writeGen
	s.saving = true
	s.problem = ""
	go func() {
		err := ailoom.SetPinned(root, relPath, pinned)
		digest, _ := ailoom.Digest(root)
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
				s.tracker.MarkSeen(digest)
			}
			if s.selectedNote != nil && s.selectedNote.Path == relPath {
				s.selectedNote.Pinned = pinned
			}
			p.ailoomRefresh(s, root, false)
		})
	}()
}

func ailoomLayoutChipLabel(layout string) string {
	switch layout {
	case "wiki":
		return "wiki"
	case "index":
		return "索引"
	default:
		return "笔记"
	}
}

func (p panel) buildWorkspaceAiloomPanel(c *ui.Context, s *panelState) {
	root := p.host.WorkspaceRoot()
	t := c.Theme()
	pl := theme.Of(c)

	ui.Column(c.Key("ailoom-panel")).Fill().Background(t.Background).Children(func() {
		if root == "" {
			ui.Column(c.Key("ailoom-no-root")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Padding(theme.Space4).Children(func() {
				kit.Icon(c, kiticon.Book, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "未关联工作区").FontSize(theme.FontSizeBody).TextColor(t.TextMuted)
			})
			return
		}
		if root != s.root && !s.loadingList {
			s.resetWorkspace(root)
			p.ailoomRefresh(s, root, true)
		}
		if trimmed := strings.TrimSpace(s.query); trimmed != s.lastSearchQuery {
			p.ailoomStartSearch(s, root, s.query)
		}

		// Toolbar.
		ui.Row(c.Key("ailoom-toolbar")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			kit.Input(c, &s.query, kit.InputProps{
				Key:         "ailoom-search",
				Label:       "搜索知识库",
				Placeholder: "搜索笔记…",
				Leading:     kiticon.Search,
				OnClear: func() {
					p.ailoomStartSearch(s, root, "")
				},
			})
			kit.IconButton(c, kiticon.Plus, "新建笔记", kit.IconButtonProps{
				Key:      "ailoom-new",
				Disabled: s.saving,
				OnClick: func() {
					s.editing = true
					s.editNew = true
					s.editPath = ".ailoom/notes/"
					s.editTitle = ""
					s.editContent = ""
					s.problem = ""
				},
			})
			kit.IconButton(c, kiticon.Refresh, "刷新知识库", kit.IconButtonProps{
				Key:  "ailoom-refresh",
				Busy: s.loadingList,
				OnClick: func() {
					p.ailoomRefresh(s, root, true)
				},
			})
		})
		ui.Row(c.Key("ailoom-toolbar-divider")).FillWidth().Height(1).Background(t.Border)

		if s.problem != "" {
			ui.Row(c.Key("ailoom-error")).FillWidth().Padding(theme.Space2, theme.Space3).Background(theme.UI(pl.DangerBg)).Children(func() {
				ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(theme.FontSizeCaption).LineHeight(1.4).TextColor(t.Danger).FillWidth()
			})
		}

		if s.editing {
			p.buildWorkspaceAiloomEditor(c, s)
			return
		}

		if s.loaded && len(s.notes) == 0 && s.layout == ailoom.LayoutNone {
			ui.Column(c.Key("ailoom-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space3).Padding(theme.Space4).Children(func() {
				kit.Icon(c, kiticon.Book, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "暂无知识库").FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
				kit.Button(c, "初始化知识库", kit.ButtonProps{
					Key:     "ailoom-init",
					Kind:    kit.Primary,
					Busy:    s.saving,
					OnClick: func() { p.ailoomInit(s) },
				})
			})
			return
		}

		// Upper note/search list.
		ui.Column(c.Key("ailoom-list-wrap")).FillWidth().MaxHeight(220).MinHeight(80).Shrink(0).Children(func() {
			ui.Scroll(c.Key("ailoom-list-scroll")).Fill().Children(func() {
				ui.Column(c.Key("ailoom-list")).FillWidth().Padding(theme.Space1, theme.Space2).Gap(2).Children(func() {
					if strings.TrimSpace(s.query) != "" {
						p.buildWorkspaceAiloomSearchHits(c, s, root)
						return
					}
					if len(s.notes) == 0 {
						label := "暂无笔记"
						if s.loadingList {
							label = "正在加载…"
						}
						ui.Text(c, label).FontSize(theme.FontSizeCaption).TextColor(t.TextMuted).Padding(theme.Space2)
						return
					}
					for _, item := range s.notes {
						item := item
						active := item.Path == s.selectedPath
						bg := theme.UI(pl.Transparent)
						if active {
							bg = theme.UI(pl.Subtle)
						}
						row := ui.ButtonBase(c.Key("note:"+item.Path)).Label(item.Title).FillWidth().Padding(6, 8).Radius(theme.RadiusSmall).
							Background(bg).AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
						row.OnClick(func() {
							p.ailoomLoadNote(s, root, item.Path)
						})
						row.Children(func() {
							if item.Pinned {
								kit.Icon(c, kiticon.Star, kit.IconProps{Small: true, Tone: kit.ToneAccent})
							}
							ui.Text(c, item.Title).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
								SingleLine().Grow(1).MinWidth(0)
							panels.Chip(c, "chip:"+item.Path, ailoomLayoutChipLabel(item.Layout), theme.UI(pl.Subtle), theme.UI(pl.Secondary))
						})
					}
				})
			})
		})
		ui.Row(c.Key("ailoom-split-divider")).FillWidth().Height(1).Background(t.Border)

		// Lower note reader.
		p.buildWorkspaceAiloomReader(c, s)
	})
}

func (p panel) buildWorkspaceAiloomSearchHits(c *ui.Context, s *panelState, root string) {
	t := c.Theme()
	pl := theme.Of(c)
	if s.searching {
		ui.Text(c, "正在搜索…").FontSize(theme.FontSizeCaption).TextColor(t.TextMuted).Padding(theme.Space2)
		return
	}
	if len(s.searchHits) == 0 {
		ui.Text(c, "无匹配结果").FontSize(theme.FontSizeCaption).TextColor(t.TextMuted).Padding(theme.Space2)
		return
	}
	for _, hit := range s.searchHits {
		hit := hit
		active := hit.Path == s.selectedPath
		bg := theme.UI(pl.Transparent)
		if active {
			bg = theme.UI(pl.Subtle)
		}
		row := ui.ButtonBase(c.Key(fmt.Sprintf("hit:%s:%d", hit.Path, hit.Line))).Label(hit.Title).FillWidth().Padding(6, 8).Radius(theme.RadiusSmall).
			Background(bg).AlignItems(ui.Start).Justify(ui.Start)
		row.OnClick(func() {
			p.ailoomLoadNote(s, root, hit.Path)
		})
		row.Children(func() {
			ui.Column(c.Key("hit-body")).FillWidth().Gap(2).Children(func() {
				ui.Row(c.Key("hit-head")).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
					if hit.Pinned {
						kit.Icon(c, kiticon.Star, kit.IconProps{Small: true, Tone: kit.ToneAccent})
					}
					ui.Text(c, hit.Title).FontSize(theme.FontSizeBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
						SingleLine().Grow(1).MinWidth(0)
					ui.Text(c, fmt.Sprintf("%s:%d", hit.Path, hit.Line)).FontSize(theme.FontSizeCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle().Shrink(1)
				})
				if hit.Snippet != "" {
					ui.Text(c, hit.Snippet).FontSize(theme.FontSizeCaption).TextColor(t.TextMuted).SingleLine().FillWidth()
				}
			})
		})
	}
}

func (p panel) buildWorkspaceAiloomReader(c *ui.Context, s *panelState) {
	t := c.Theme()
	pl := theme.Of(c)
	ui.Column(c.Key("ailoom-reader")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		if s.selectedNote == nil {
			msg := "选择一条笔记"
			if s.loadingRead {
				msg = "正在读取…"
			}
			ui.Column(c.Key("ailoom-reader-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Padding(theme.Space4).Children(func() {
				ui.Text(c, msg).FontSize(theme.FontSizeCaption).TextColor(t.TextMuted)
			})
			return
		}
		note := *s.selectedNote
		ui.Row(c.Key("ailoom-reader-header")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			ui.Column(c.Key("ailoom-reader-title-col")).Grow(1).MinWidth(0).Gap(2).Children(func() {
				ui.Row(c.Key("ailoom-reader-title-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					ui.Text(c, note.Title).FontSize(theme.FontSizeSubtitle).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine().Shrink(1)
					panels.Chip(c, "reader-chip", ailoomLayoutChipLabel(note.Layout), theme.UI(pl.Subtle), theme.UI(pl.Secondary))
					if note.Truncated {
						panels.Chip(c, "reader-trunc", "已截断", theme.UI(pl.Subtle), theme.UI(pl.Secondary))
					}
				})
				ui.Text(c, note.Path).FontSize(theme.FontSizeCaption).TextColor(t.TextMuted).SingleLine().TruncateMiddle()
			})
			pinLabel := "置顶"
			if note.Pinned {
				pinLabel = "取消置顶"
			}
			kit.IconButton(c, kiticon.Star, pinLabel, kit.IconButtonProps{
				Key:      "ailoom-pin",
				Selected: note.Pinned,
				Disabled: s.saving,
				OnClick: func() {
					p.ailoomTogglePin(s, note.Path, !note.Pinned)
				},
			})
			kit.IconButton(c, kiticon.Edit, "编辑笔记", kit.IconButtonProps{
				Key:      "ailoom-edit",
				Disabled: s.saving || note.Truncated,
				OnClick: func() {
					s.editing = true
					s.editNew = false
					s.editPath = note.Path
					s.editTitle = ""
					s.editContent = note.Content
					s.problem = ""
				},
			})
			kit.Button(c, "引用到对话", kit.ButtonProps{
				Key:  "ailoom-cite",
				Kind: kit.Secondary,
				OnClick: func() {
					p.host.StageDraft("参考知识库：" + note.Path + " — " + note.Title)
				},
			})
		})
		ui.Row(c.Key("ailoom-reader-divider")).FillWidth().Height(1).Background(t.Border)
		ui.Scroll(c.Key("ailoom-reader-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
			ui.Column(c.Key("ailoom-reader-body")).FillWidth().Padding(theme.Space3).Children(func() {
				ui.Text(c, note.Content).FontSize(theme.FontSizeBody).LineHeight(1.55).TextColor(t.Text).FillWidth()
			})
		})
	})
}

func (p panel) buildWorkspaceAiloomEditor(c *ui.Context, s *panelState) {
	t := c.Theme()
	ui.Scroll(c.Key("ailoom-editor-scroll")).Grow(1).MinHeight(0).FillWidth().Children(func() {
		ui.Column(c.Key("ailoom-editor")).FillWidth().Padding(theme.Space3).Gap(theme.Space3).Children(func() {
			ui.Column(c.Key("ailoom-edit-path-col")).FillWidth().Gap(theme.Space1).Children(func() {
				ui.Text(c, "路径").FontSize(theme.FontSizeCaption).TextColor(t.TextMuted)
				kit.Input(c, &s.editPath, kit.InputProps{
					Key:         "ailoom-edit-path",
					Label:       "笔记路径",
					Placeholder: ".ailoom/notes/topic.md",
					ReadOnly:    !s.editNew,
				})
			})
			ui.Column(c.Key("ailoom-edit-title-col")).FillWidth().Gap(theme.Space1).Children(func() {
				ui.Text(c, "标题").FontSize(theme.FontSizeCaption).TextColor(t.TextMuted)
				kit.Input(c, &s.editTitle, kit.InputProps{
					Key:         "ailoom-edit-title",
					Label:       "笔记标题",
					Placeholder: "可选标题",
				})
			})
			ui.Column(c.Key("ailoom-edit-content-col")).FillWidth().Gap(theme.Space1).Children(func() {
				ui.Text(c, "内容").FontSize(theme.FontSizeCaption).TextColor(t.TextMuted)
				kit.TextArea(c, &s.editContent, kit.TextAreaProps{
					Key:         "ailoom-edit-content",
					Label:       "笔记内容",
					Placeholder: "Markdown 正文…",
					MinLines:    8,
					MaxLines:    20,
				})
			})
			ui.Row(c.Key("ailoom-edit-actions")).FillWidth().Gap(theme.Space2).Justify(ui.End).Children(func() {
				kit.Button(c, "取消", kit.ButtonProps{
					Key:      "ailoom-edit-cancel",
					Kind:     kit.Secondary,
					Disabled: s.saving,
					OnClick: func() {
						s.editing = false
						s.editNew = false
						s.problem = ""
					},
				})
				kit.Button(c, "保存", kit.ButtonProps{
					Key:     "ailoom-edit-save",
					Kind:    kit.Primary,
					Busy:    s.saving,
					OnClick: func() { p.ailoomSave(s) },
				})
			})
		})
	})
}
