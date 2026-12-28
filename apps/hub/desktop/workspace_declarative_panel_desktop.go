//go:build desktop

package hubdesktop

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/panels"
	"github.com/QuincySx/Alva/apps/hub/desktopapi"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type declarativePanelActionEvent struct {
	ActionID     string
	ActionKind   string // stage_draft | submit_feedback | submit_and_send
	SessionID    string
	Workspace    string
	Operations   desktopapi.Operations
	DraftSummary string
	SelectedID   string
	Revision     string
	Choices      map[string]string
	TextAnswers  map[string]string
	Notes        map[string]string
	SummaryNote  string
}

// declarativeHostActionLabel enforces fixed host-owned button labels for
// consequential actions so untrusted plugin JSON cannot spoof send/submit text.
func declarativeHostActionLabel(kind string) (string, bool) {
	switch kind {
	case "stage_draft":
		return "写入草稿", true
	case "submit_feedback":
		return "提交反馈", true
	case "submit_and_send":
		return "提交并发送", true
	default:
		return "", false
	}
}

type declarativePanelConfig struct {
	PanelID    string
	ViewKind   string
	Title      string
	Icon       kiticon.Name
	IconName   string
	Load       func(ctx context.Context, root, selectedID string) (hub.DeclarativePanelView, string, error)
	OnAction   func(ctx context.Context, root string, ev declarativePanelActionEvent) (string, error)
	HTMLOpener htmlPreviewOpener
}

type workspaceDeclarativePanelState struct {
	cfg declarativePanelConfig

	root        string
	loaded      bool
	loading     bool
	acting      bool
	problem     string
	statusChip  string
	syncNotice  string
	view        hub.DeclarativePanelView
	viewHash    string
	htmlDoc     string
	selectedID  string
	htmlPreview *pluginHTMLPreview

	choices       map[string]string
	dirtyChoices  map[string]bool
	textInputs    map[string]*string
	baseTexts     map[string]string
	noteInputs    map[string]*string
	baseNotes     map[string]string
	activeNoteKey string
	summaryNote   string
	baseSummary   string

	loadGen    uint64
	actGen     uint64
	loadCancel context.CancelFunc
}

func newWorkspaceDeclarativePanelState(p *NativePage, cfg declarativePanelConfig) *workspaceDeclarativePanelState {
	if cfg.Icon == "" {
		cfg.Icon = kiticon.Sparkles
	}
	if cfg.IconName == "" {
		cfg.IconName = "sparkles"
	}
	s := &workspaceDeclarativePanelState{
		cfg:         cfg,
		htmlPreview: newPluginHTMLPreview(p, cfg.HTMLOpener),
	}
	s.resetDraft()
	return s
}

func (s *workspaceDeclarativePanelState) cancelOps() {
	if s.loadCancel != nil {
		s.loadCancel()
		s.loadCancel = nil
	}
	s.loading = false
}

func (s *workspaceDeclarativePanelState) resetDraft() {
	s.choices = make(map[string]string)
	s.dirtyChoices = make(map[string]bool)
	s.textInputs = make(map[string]*string)
	s.baseTexts = make(map[string]string)
	s.noteInputs = make(map[string]*string)
	s.baseNotes = make(map[string]string)
	s.activeNoteKey = ""
	s.summaryNote = ""
	s.baseSummary = ""
	s.statusChip = ""
	s.syncNotice = ""
}

func (s *workspaceDeclarativePanelState) resetWorkspace(root string) {
	s.cancelOps()
	if s.htmlPreview != nil {
		s.htmlPreview.stop()
	}
	s.loadGen++
	s.actGen++
	s.root = root
	s.loaded = false
	s.acting = false
	s.problem = ""
	s.view = hub.DeclarativePanelView{}
	s.viewHash = ""
	s.htmlDoc = ""
	s.selectedID = ""
	s.resetDraft()
}

func (s *workspaceDeclarativePanelState) textPtr(key string) *string {
	if s.textInputs == nil {
		s.textInputs = make(map[string]*string)
	}
	ptr, ok := s.textInputs[key]
	if !ok {
		v := ""
		ptr = &v
		s.textInputs[key] = ptr
	}
	return ptr
}

func (s *workspaceDeclarativePanelState) notePtr(key string) *string {
	if s.noteInputs == nil {
		s.noteInputs = make(map[string]*string)
	}
	ptr, ok := s.noteInputs[key]
	if !ok {
		v := ""
		ptr = &v
		s.noteInputs[key] = ptr
	}
	return ptr
}

func declarativeViewFingerprint(v hub.DeclarativePanelView, htmlDoc string) string {
	raw, err := json.Marshal(v)
	if err != nil {
		return ""
	}
	h := sha256.New()
	_, _ = h.Write(raw)
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(htmlDoc))
	return hex.EncodeToString(h.Sum(nil))
}

func declarativeBlockKey(b hub.DeclarativePanelBlock, index int) string {
	if strings.TrimSpace(b.ID) != "" {
		return b.ID
	}
	return fmt.Sprintf("sec-%d", index)
}

func declarativeCheckKey(ch hub.DeclarativePanelCheck, index int) string {
	if strings.TrimSpace(ch.ID) != "" {
		return ch.ID
	}
	if strings.TrimSpace(ch.Name) != "" {
		return ch.Name
	}
	if strings.TrimSpace(ch.Label) != "" {
		return ch.Label
	}
	return fmt.Sprintf("check-%d", index)
}

func declarativeCheckTitle(ch hub.DeclarativePanelCheck) string {
	if strings.TrimSpace(ch.Name) != "" {
		return ch.Name
	}
	if strings.TrimSpace(ch.Label) != "" {
		return ch.Label
	}
	return ch.ID
}

func (s *workspaceDeclarativePanelState) applyView(v hub.DeclarativePanelView, htmlDoc string, preserveDraft bool) {
	hash := declarativeViewFingerprint(v, htmlDoc)
	prevSelected := s.selectedID
	nextSelected := v.SelectedID
	if nextSelected == "" && len(v.Items) > 0 {
		nextSelected = v.Items[0].ID
	}
	sameSelection := preserveDraft && s.loaded && prevSelected == nextSelected
	changed := sameSelection && s.viewHash != "" && hash != s.viewHash

	validChoiceOpts := map[string]map[string]bool{}
	defaultChoices := map[string]string{}
	validTextIDs := map[string]bool{}
	validNoteIDs := map[string]bool{}

	for i, blk := range v.Sections {
		key := declarativeBlockKey(blk, i)
		switch blk.Kind {
		case "option_group", "question", "question_form":
			opts := make(map[string]bool, len(blk.Options))
			for _, o := range blk.Options {
				opts[o.ID] = true
				if o.Selected {
					defaultChoices[key] = o.ID
				}
			}
			validChoiceOpts[key] = opts
			if blk.AllowText {
				validTextIDs[key] = true
			}
		case "node_board":
			for _, n := range blk.Nodes {
				validNoteIDs[n.ID] = true
			}
		case "check_list":
			for j, ch := range blk.Checks {
				validNoteIDs[declarativeCheckKey(ch, j)] = true
			}
		}
	}

	if !sameSelection {
		s.resetDraft()
		for k, val := range defaultChoices {
			s.choices[k] = val
		}
	} else {
		nextChoices := make(map[string]string)
		nextDirtyChoices := make(map[string]bool)
		for key, opts := range validChoiceOpts {
			if s.dirtyChoices[key] {
				if chosen := s.choices[key]; chosen != "" && opts[chosen] {
					nextChoices[key] = chosen
					nextDirtyChoices[key] = true
					continue
				}
			}
			if chosen := defaultChoices[key]; chosen != "" && opts[chosen] {
				nextChoices[key] = chosen
			}
		}
		s.choices = nextChoices
		s.dirtyChoices = nextDirtyChoices

		nextTexts := make(map[string]*string)
		nextBaseTexts := make(map[string]string)
		for key := range validTextIDs {
			nextBaseTexts[key] = ""
			if ptr, ok := s.textInputs[key]; ok && ptr != nil {
				if *ptr != s.baseTexts[key] {
					nextTexts[key] = ptr
					continue
				}
				*ptr = ""
				nextTexts[key] = ptr
			}
		}
		s.textInputs = nextTexts
		s.baseTexts = nextBaseTexts

		nextNotes := make(map[string]*string)
		nextBaseNotes := make(map[string]string)
		for key := range validNoteIDs {
			nextBaseNotes[key] = ""
			if ptr, ok := s.noteInputs[key]; ok && ptr != nil {
				if *ptr != s.baseNotes[key] {
					nextNotes[key] = ptr
					continue
				}
				*ptr = ""
				nextNotes[key] = ptr
			}
		}
		s.noteInputs = nextNotes
		s.baseNotes = nextBaseNotes
		if s.activeNoteKey != "" && !validNoteIDs[s.activeNoteKey] {
			s.activeNoteKey = ""
		}
	}

	s.view = v
	s.viewHash = hash
	s.htmlDoc = htmlDoc
	s.selectedID = nextSelected
	s.loaded = true
	if changed {
		s.syncNotice = "已同步新版本"
	}
	if htmlDoc == "" && s.htmlPreview != nil && s.htmlPreview.modeHTML {
		s.htmlPreview.setMode(false, "")
	}
}

func (s *workspaceDeclarativePanelState) collectActionEvent(action hub.DeclarativePanelAction) declarativePanelActionEvent {
	ev := declarativePanelActionEvent{
		ActionID:    action.ID,
		ActionKind:  action.Kind,
		SelectedID:  s.selectedID,
		Revision:    s.view.Revision,
		SummaryNote: strings.TrimSpace(s.summaryNote),
	}
	if len(s.choices) > 0 {
		ev.Choices = make(map[string]string, len(s.choices))
		for k, v := range s.choices {
			if tv := strings.TrimSpace(v); tv != "" {
				ev.Choices[k] = tv
			}
		}
		if len(ev.Choices) == 0 {
			ev.Choices = nil
		}
	}
	if len(s.textInputs) > 0 {
		ev.TextAnswers = make(map[string]string, len(s.textInputs))
		for k, ptr := range s.textInputs {
			if ptr != nil {
				if tv := strings.TrimSpace(*ptr); tv != "" {
					ev.TextAnswers[k] = tv
				}
			}
		}
		if len(ev.TextAnswers) == 0 {
			ev.TextAnswers = nil
		}
	}
	if len(s.noteInputs) > 0 {
		ev.Notes = make(map[string]string, len(s.noteInputs))
		for k, ptr := range s.noteInputs {
			if ptr != nil {
				if tv := strings.TrimSpace(*ptr); tv != "" {
					ev.Notes[k] = tv
				}
			}
		}
		if len(ev.Notes) == 0 {
			ev.Notes = nil
		}
	}
	return ev
}

func formatDeclarativeDraftSummary(v hub.DeclarativePanelView, ev declarativePanelActionEvent) string {
	title := strings.TrimSpace(v.Title)
	for _, it := range v.Items {
		if it.ID == ev.SelectedID && strings.TrimSpace(it.Title) != "" {
			title = it.Title
			break
		}
	}
	if title == "" {
		title = ev.SelectedID
	}
	var parts []string
	choiceKeys := make([]string, 0, len(ev.Choices))
	for k := range ev.Choices {
		choiceKeys = append(choiceKeys, k)
	}
	slices.Sort(choiceKeys)
	for _, k := range choiceKeys {
		parts = append(parts, fmt.Sprintf("%s → %s", k, ev.Choices[k]))
	}
	textKeys := make([]string, 0, len(ev.TextAnswers))
	for k := range ev.TextAnswers {
		textKeys = append(textKeys, k)
	}
	slices.Sort(textKeys)
	for _, k := range textKeys {
		parts = append(parts, fmt.Sprintf("%s：%s", k, ev.TextAnswers[k]))
	}
	noteKeys := make([]string, 0, len(ev.Notes))
	for k := range ev.Notes {
		noteKeys = append(noteKeys, k)
	}
	slices.Sort(noteKeys)
	for _, k := range noteKeys {
		parts = append(parts, fmt.Sprintf("%s：%s", k, ev.Notes[k]))
	}
	body := strings.Join(parts, "；")
	switch {
	case body != "" && ev.SummaryNote != "":
		return fmt.Sprintf("插件反馈（%s）：%s（批注：%s）", title, body, ev.SummaryNote)
	case body != "":
		return fmt.Sprintf("插件反馈（%s）：%s", title, body)
	case ev.SummaryNote != "":
		return fmt.Sprintf("插件反馈（%s）：%s", title, ev.SummaryNote)
	default:
		return fmt.Sprintf("插件反馈（%s）：已确认", title)
	}
}

func (p *NativePage) bindWorkspaceDeclarativePanel(cfg declarativePanelConfig) workspacePanel {
	state := newWorkspaceDeclarativePanelState(p, cfg)
	return workspacePanel{
		id:   cfg.PanelID,
		name: cfg.Title,
		entries: []workspacePanelEntry{
			{kind: cfg.ViewKind, title: cfg.Title, icon: state.cfg.Icon},
		},
		views: []workspacePanelView{
			{
				kind:   cfg.ViewKind,
				icon:   state.cfg.IconName,
				reader: false,
				match:  sameWorkspacePanelKind,
				load: func(*hub.WorkspaceTab) {
					p.declarativePanelEnsureLoaded(state)
				},
				build: func(c *ui.Context, _ *hub.WorkspaceTab) {
					p.buildWorkspaceDeclarativePanel(c, state)
				},
				describe: func(*hub.WorkspaceTab) workspacePanelTab {
					return workspacePanelTab{label: cfg.Title, icon: state.cfg.IconName, kitIcon: state.cfg.Icon}
				},
			},
		},
		stop: func() {
			state.cancelOps()
			if state.htmlPreview != nil {
				state.htmlPreview.stop()
			}
		},
		reset: func(bool) {
			state.resetWorkspace("")
		},
	}
}

func (p *NativePage) declarativePanelEnsureLoaded(s *workspaceDeclarativePanelState) {
	root := p.workspacePluginRoot()
	if root != s.root {
		s.resetWorkspace(root)
	}
	if root != "" && !s.loaded && !s.loading {
		p.declarativePanelRefresh(s, root, s.selectedID, false)
	}
}

func (p *NativePage) declarativePanelRefresh(s *workspaceDeclarativePanelState, root, selectedID string, preserveDraft bool) {
	if root == "" || s.cfg.Load == nil {
		return
	}
	if s.loadCancel != nil {
		s.loadCancel()
	}
	ctx, cancel := context.WithCancel(p.ctx)
	s.loadCancel = cancel
	s.loadGen++
	gen := s.loadGen
	s.loading = true
	s.problem = ""
	go func() {
		v, htmlDoc, err := s.cfg.Load(ctx, root, selectedID)
		if err == nil {
			err = v.Validate()
			if htmlDoc == "" {
				htmlDoc = v.HTML
			}
		}
		p.dispatch(func() {
			cancel()
			if s.loadGen != gen || s.root != root {
				return
			}
			s.loadCancel = nil
			s.loading = false
			if err != nil {
				s.loaded = true
				s.problem = err.Error()
				return
			}
			s.applyView(v, htmlDoc, preserveDraft)
		})
	}()
}

func (p *NativePage) declarativePanelInvokeAction(s *workspaceDeclarativePanelState, action hub.DeclarativePanelAction) {
	if s.acting {
		return
	}
	if _, ok := declarativeHostActionLabel(action.Kind); !ok {
		s.problem = fmt.Sprintf("不支持的操作类型：%s", action.Kind)
		return
	}
	// Capture all UI-thread state (session, workspace, operations, draft summary)
	// before launching any goroutine to eliminate data races and cross-session sends.
	sessionID := p.selected
	root := p.workspacePluginRoot()
	ops := p.api().Operations
	ev := s.collectActionEvent(action)
	ev.SessionID = sessionID
	ev.Workspace = root
	ev.Operations = ops
	ev.DraftSummary = formatDeclarativeDraftSummary(s.view, ev)

	s.syncNotice = ""
	s.problem = ""
	if action.Kind == "stage_draft" && s.cfg.OnAction == nil {
		if !p.workspacePluginStageDraft(ev.DraftSummary) {
			s.problem = "无法写入输入框草稿"
			return
		}
		s.statusChip = "已写入草稿"
		return
	}
	if s.cfg.OnAction == nil {
		s.problem = "操作未配置处理器"
		return
	}
	if root == "" {
		s.problem = "未关联工作区"
		return
	}
	if action.Kind == "stage_draft" {
		if !p.workspacePluginStageDraft(ev.DraftSummary) {
			s.problem = "无法写入输入框草稿"
			return
		}
		s.statusChip = "已写入草稿"
	}
	s.actGen++
	gen := s.actGen
	s.acting = true
	if action.Kind != "stage_draft" {
		s.statusChip = ""
	}
	go func() {
		status, err := s.cfg.OnAction(p.ctx, root, ev)
		p.dispatch(func() {
			if s.actGen != gen || s.root != root {
				return
			}
			s.acting = false
			if err != nil {
				s.problem = err.Error()
				return
			}
			if action.Kind != "stage_draft" {
				for k, v := range ev.Choices {
					if s.choices[k] == v {
						delete(s.dirtyChoices, k)
					}
				}
				for k, v := range ev.TextAnswers {
					s.baseTexts[k] = v
				}
				for k, v := range ev.Notes {
					s.baseNotes[k] = v
				}
				s.baseSummary = ev.SummaryNote
			}
			if status == "" {
				switch action.Kind {
				case "stage_draft":
					status = "已写入草稿"
				case "submit_and_send":
					status = "已发送"
				default:
					status = "已提交"
				}
			}
			s.statusChip = status
		})
	}()
}

func declarativeItemStatusChip(pl theme.Palette, status string) (string, ui.Color, ui.Color) {
	switch status {
	case "submitted":
		return "已提交", theme.UI(pl.SuccessBg), theme.UI(pl.Success)
	case "delivered":
		return "已送达", theme.UI(pl.AccentSoft), theme.UI(pl.Accent)
	case "applied":
		return "已应用", theme.UI(pl.SuccessBg), theme.UI(pl.Success)
	case "pending", "":
		return "待确认", theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	default:
		return status, theme.UI(pl.Subtle), theme.UI(pl.Secondary)
	}
}

func (p *NativePage) buildWorkspaceDeclarativePanel(c *ui.Context, s *workspaceDeclarativePanelState) {
	root := p.workspacePluginRoot()
	t := c.Theme()
	pl := theme.Of(c)

	ui.Column(c.Key("decl-panel:" + s.cfg.PanelID)).Fill().Background(t.Background).Children(func() {
		if root == "" {
			ui.Column(c.Key("decl-no-root")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Padding(theme.Space4).Children(func() {
				kit.Icon(c, s.cfg.Icon, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, "未关联工作区").FontSize(workspaceFontBody).TextColor(t.TextMuted)
			})
			return
		}
		if root != s.root && !s.loading {
			s.resetWorkspace(root)
			p.declarativePanelRefresh(s, root, "", false)
		}

		headerTitle := s.cfg.Title
		if strings.TrimSpace(s.view.Title) != "" {
			headerTitle = s.view.Title
		}

		// Header bar with optional 原生 / HTML toggle (when htmlDoc != "") and Refresh button.
		ui.Row(c.Key("decl-header")).FillWidth().Height(40).Padding(0, theme.Space3).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
			ui.Text(c, headerTitle).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).SingleLine()
			if len(s.view.Items) > 0 {
				workspacePluginChip(c, "decl-count", strconv.Itoa(len(s.view.Items)), theme.UI(pl.Subtle), theme.UI(pl.Secondary))
			}
			ui.Box(c.Key("decl-header-spacer")).Grow(1)
			if s.htmlDoc != "" && s.htmlPreview != nil {
				s.htmlPreview.buildModeToggle(c, "decl-html-mode", s.htmlDoc)
			}
			kit.IconButton(c, kiticon.Refresh, "刷新"+headerTitle, kit.IconButtonProps{
				Key:  "decl-refresh",
				Busy: s.loading,
				OnClick: func() {
					p.declarativePanelRefresh(s, root, s.selectedID, true)
				},
			})
		})
		ui.Row(c.Key("decl-header-divider")).FillWidth().Height(1).Background(t.Border)

		if s.problem != "" {
			ui.Row(c.Key("decl-error")).FillWidth().Padding(theme.Space2, theme.Space3).Background(theme.UI(pl.DangerBg)).Children(func() {
				ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.Danger).FillWidth()
			})
		}

		if s.loaded && len(s.view.Items) == 0 && len(s.view.Sections) == 0 && s.htmlDoc == "" {
			emptyTitle := strings.TrimSpace(s.view.EmptyTitle)
			if emptyTitle == "" {
				emptyTitle = "暂无内容"
			}
			ui.Column(c.Key("decl-empty")).Fill().AlignItems(ui.Center).Justify(ui.Center).Gap(theme.Space2).Padding(theme.Space4).Children(func() {
				kit.Icon(c, s.cfg.Icon, kit.IconProps{Tone: kit.ToneSecondary})
				ui.Text(c, emptyTitle).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
			})
			return
		}

		// Optional item switcher list.
		if len(s.view.Items) > 0 {
			ui.Column(c.Key("decl-list-wrap")).FillWidth().MaxHeight(132).MinHeight(48).Shrink(0).Children(func() {
				ui.Scroll(c.Key("decl-list-scroll")).Fill().Children(func() {
					ui.Column(c.Key("decl-list")).FillWidth().Padding(theme.Space1, theme.Space2).Gap(2).Children(func() {
						for _, item := range s.view.Items {
							item := item
							active := item.ID == s.selectedID
							bg := theme.UI(pl.Transparent)
							if active {
								bg = theme.UI(pl.Subtle)
							}
							row := ui.ButtonBase(c.Key("decl-item:"+item.ID)).Label(item.Title).FillWidth().Padding(6, 8).Radius(theme.RadiusSmall).
								Background(bg).AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
							row.OnClick(func() {
								s.selectedID = item.ID
								p.declarativePanelRefresh(s, root, item.ID, false)
							})
							row.Children(func() {
								if strings.TrimSpace(item.Badge) != "" {
									workspacePluginChip(c, "decl-badge:"+item.ID, item.Badge, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
								}
								ui.Text(c, item.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).
									SingleLine().Grow(1).MinWidth(0)
								if strings.TrimSpace(item.Status) != "" {
									lbl, sbg, sfg := declarativeItemStatusChip(pl, item.Status)
									workspacePluginChip(c, "decl-st:"+item.ID, lbl, sbg, sfg)
								}
							})
						}
					})
				})
			})
			ui.Row(c.Key("decl-list-divider")).FillWidth().Height(1).Background(t.Border)
		}

		// Main body: either isolated HTML preview or pure MyGo declarative blocks.
		ui.Column(c.Key("decl-body-wrap")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			ui.Scroll(c.Key("decl-body-scroll")).Fill().Children(func() {
				ui.Column(c.Key("decl-body")).FillWidth().Padding(theme.Space3).Gap(theme.Space3).Children(func() {
					if s.syncNotice != "" || strings.TrimSpace(s.view.Subtitle) != "" {
						ui.Row(c.Key("decl-meta-row")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							if strings.TrimSpace(s.view.Subtitle) != "" {
								ui.Text(c, s.view.Subtitle).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).Grow(1).MinWidth(0)
							} else {
								ui.Box(c.Key("decl-meta-spacer")).Grow(1)
							}
							if s.syncNotice != "" {
								workspacePluginChip(c, "decl-sync", s.syncNotice, theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
							}
						})
					}

					if s.htmlDoc != "" && s.htmlPreview != nil && s.htmlPreview.modeHTML {
						s.htmlPreview.buildBody(c, "decl-html-view", headerTitle, s.htmlDoc)
						return
					}

					for i, blk := range s.view.Sections {
						p.buildDeclarativeBlock(c, s, blk, i, pl)
					}
				})
			})
		})

		// Host-owned action footer strictly OUTSIDE any WebView.
		actions := s.view.Actions
		if len(actions) == 0 && (len(s.view.Sections) > 0 || s.htmlDoc != "") {
			actions = []hub.DeclarativePanelAction{
				{ID: "stage_draft", Kind: "stage_draft", Label: "写入草稿"},
				{ID: "submit_feedback", Kind: "submit_feedback", Label: "提交反馈"},
			}
		}
		if len(actions) > 0 {
			ui.Row(c.Key("decl-footer-divider")).FillWidth().Height(1).Background(t.Border)
			ui.Column(c.Key("decl-footer")).FillWidth().Padding(theme.Space2, theme.Space3).Gap(theme.Space2).Children(func() {
				kit.Input(c, &s.summaryNote, kit.InputProps{
					Key:         "decl-summary-note",
					Label:       "补充说明",
					Placeholder: "补充说明…",
				})
				ui.Row(c.Key("decl-footer-actions")).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					if s.statusChip != "" {
						workspacePluginChip(c, "decl-status-chip", s.statusChip, theme.UI(pl.SuccessBg), theme.UI(pl.Success))
					}
					ui.Box(c.Key("decl-footer-spacer")).Grow(1)
					for _, act := range actions {
						act := act
						hostLabel, ok := declarativeHostActionLabel(act.Kind)
						if !ok {
							continue
						}
						kind := kit.Secondary
						if act.Kind == "submit_and_send" || (act.Kind == "submit_feedback" && !declarativeHasSendAction(actions)) {
							kind = kit.Primary
						}
						kit.Button(c, hostLabel, kit.ButtonProps{
							Key:      "decl-act:" + act.ID,
							Kind:     kind,
							Busy:     s.acting && act.Kind != "stage_draft",
							Disabled: s.acting && act.Kind == "stage_draft",
							OnClick: func() {
								p.declarativePanelInvokeAction(s, act)
							},
						})
					}
				})
			})
		}
	})
}

func declarativeHasSendAction(actions []hub.DeclarativePanelAction) bool {
	for _, a := range actions {
		if a.Kind == "submit_and_send" {
			return true
		}
	}
	return false
}

func (p *NativePage) buildDeclarativeBlock(c *ui.Context, s *workspaceDeclarativePanelState, blk hub.DeclarativePanelBlock, index int, pl theme.Palette) {
	key := declarativeBlockKey(blk, index)
	t := c.Theme()

	switch blk.Kind {
	case "option_group":
		ui.Column(c.Key("blk-og:" + key)).FillWidth().Gap(theme.Space2).Children(func() {
			if strings.TrimSpace(blk.Title) != "" || strings.TrimSpace(blk.Body) != "" || strings.TrimSpace(blk.Prompt) != "" {
				ui.Row(c.Key("blk-og-head:" + key)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
					if strings.TrimSpace(blk.Title) != "" {
						ui.Text(c, blk.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
					}
					sub := strings.TrimSpace(blk.Prompt)
					if sub == "" {
						sub = strings.TrimSpace(blk.Body)
					}
					if sub != "" {
						ui.Text(c, sub).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine().Grow(1).MinWidth(0)
					}
				})
			}
			for _, opt := range blk.Options {
				opt := opt
				selected := s.choices[key] == opt.ID
				bg := theme.UI(pl.Surface)
				border := theme.UI(pl.Border)
				if selected {
					bg = theme.UI(pl.AccentSoft)
					border = theme.UI(pl.Accent)
				}
				card := ui.ButtonBase(c.Key("blk-opt:"+key+":"+opt.ID)).Label(opt.Label).FillWidth().
					Padding(theme.Space2, theme.Space3).Radius(theme.RadiusCtrl).
					Background(bg).Border(1, border).AlignItems(ui.Stretch).Justify(ui.Start)
				card.OnClick(func() {
					s.choices[key] = opt.ID
					s.dirtyChoices[key] = true
					s.statusChip = ""
					s.syncNotice = ""
				})
				card.Children(func() {
					ui.Column(c.Key("blk-opt-col:" + key + ":" + opt.ID)).FillWidth().Gap(theme.Space1).Children(func() {
						ui.Row(c.Key("blk-opt-top:" + key + ":" + opt.ID)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							if dot, ok := panels.ParseHexColor(opt.Accent); ok {
								ui.Box(c.Key("blk-dot:"+key+":"+opt.ID)).Size(10, 10).Radius(theme.RadiusPill).Background(dot).Shrink(0)
							}
							ui.Text(c, opt.Label).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
							if opt.Recommended {
								workspacePluginChip(c, "blk-rec:"+key+":"+opt.ID, "推荐", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
							}
							if selected {
								kit.Icon(c, kiticon.Check, kit.IconProps{Small: true, Tone: kit.ToneAccent})
							}
						})
						desc := strings.TrimSpace(opt.Subtitle)
						if desc == "" {
							desc = strings.TrimSpace(opt.Description)
						}
						if desc != "" {
							ui.Text(c, desc).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).FillWidth()
						}
						if len(opt.Tags) > 0 {
							ui.Row(c.Key("blk-tags:" + key + ":" + opt.ID)).FillWidth().Gap(theme.Space1).Children(func() {
								for j, tag := range opt.Tags {
									workspacePluginChip(c, "blk-tag:"+key+":"+opt.ID+":"+strconv.Itoa(j), tag, theme.UI(pl.Subtle), theme.UI(pl.Secondary))
								}
							})
						}
					})
				})
			}
		})

	case "question", "question_form":
		prompt := strings.TrimSpace(blk.Prompt)
		if prompt == "" {
			prompt = strings.TrimSpace(blk.Title)
		}
		ui.Column(c.Key("blk-q:"+key)).FillWidth().Padding(theme.Space2, theme.Space3).
			Radius(theme.RadiusCtrl).Background(theme.UI(pl.Surface)).Border(1, theme.UI(pl.Border)).Gap(theme.Space2).Children(func() {
			if prompt != "" {
				ui.Text(c, prompt).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).FillWidth()
			}
			for _, opt := range blk.Options {
				opt := opt
				selected := s.choices[key] == opt.ID
				bg := theme.UI(pl.Subtle)
				border := theme.UI(pl.Border)
				if selected {
					bg = theme.UI(pl.AccentSoft)
					border = theme.UI(pl.Accent)
				}
				btn := ui.ButtonBase(c.Key("blk-qopt:"+key+":"+opt.ID)).Label(opt.Label).FillWidth().
					Padding(theme.Space2, theme.Space2).Radius(theme.RadiusSmall).
					Background(bg).Border(1, border).AlignItems(ui.Stretch).Justify(ui.Start)
				btn.OnClick(func() {
					s.choices[key] = opt.ID
					s.dirtyChoices[key] = true
					s.statusChip = ""
					s.syncNotice = ""
				})
				btn.Children(func() {
					ui.Column(c.Key("blk-qopt-col:" + key + ":" + opt.ID)).FillWidth().Gap(2).Children(func() {
						ui.Row(c.Key("blk-qopt-top:" + key + ":" + opt.ID)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							ui.Text(c, opt.Label).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
							if opt.Recommended {
								workspacePluginChip(c, "blk-qrec:"+key+":"+opt.ID, "推荐", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
							}
							if selected {
								kit.Icon(c, kiticon.Check, kit.IconProps{Small: true, Tone: kit.ToneAccent})
							}
						})
						if strings.TrimSpace(opt.Description) != "" {
							ui.Text(c, opt.Description).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(t.TextMuted).FillWidth()
						}
					})
				})
			}
			if blk.AllowText {
				kit.Input(c, s.textPtr(key), kit.InputProps{
					Key:         "blk-qtext:" + key,
					Label:       prompt + "补充回复",
					Placeholder: "补充回复…",
				})
			}
		})

	case "metric_grid":
		ui.Column(c.Key("blk-mg:" + key)).FillWidth().Gap(theme.Space2).Children(func() {
			if strings.TrimSpace(blk.Title) != "" {
				ui.Text(c, blk.Title).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
			}
			ui.Row(c.Key("blk-mg-row:" + key)).FillWidth().Gap(theme.Space2).Children(func() {
				for j, m := range blk.Metrics {
					ui.Column(c.Key("blk-m:" + key + ":" + strconv.Itoa(j))).Grow(1).MinWidth(0).Padding(theme.Space2).
						Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Gap(2).Children(func() {
						ui.Text(c, m.Label).FontSize(workspaceFontCaption).TextColor(t.TextMuted).SingleLine()
						ui.Text(c, m.Value).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(panels.ToneColor(pl, m.Tone)).SingleLine()
					})
				}
			})
		})

	case "check_list":
		ui.Column(c.Key("blk-cl:" + key)).FillWidth().Gap(theme.Space2).Children(func() {
			if strings.TrimSpace(blk.Title) != "" {
				ui.Text(c, blk.Title).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
			}
			for j, ch := range blk.Checks {
				ch := ch
				chKey := declarativeCheckKey(ch, j)
				chTitle := declarativeCheckTitle(ch)
				notePtr := s.notePtr(chKey)
				expanded := s.activeNoteKey == chKey
				hasNote := strings.TrimSpace(*notePtr) != ""
				border := theme.UI(pl.Border)
				if expanded || hasNote {
					border = theme.UI(pl.Accent)
				}
				label, sbg, sfg := panels.CheckStatusChip(pl, ch.Status)
				ui.Column(c.Key("blk-ch:"+key+":"+chKey)).FillWidth().Padding(theme.Space2, theme.Space3).
					Radius(theme.RadiusCtrl).Background(theme.UI(pl.Surface)).Border(1, border).Gap(theme.Space1).Children(func() {
					row := ui.ButtonBase(c.Key("blk-ch-btn:" + key + ":" + chKey)).Label(chTitle).FillWidth().
						AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
					row.OnClick(func() {
						if s.activeNoteKey == chKey {
							s.activeNoteKey = ""
						} else {
							s.activeNoteKey = chKey
						}
					})
					row.Children(func() {
						workspacePluginChip(c, "blk-ch-st:"+chKey, label, sbg, sfg)
						ui.Text(c, chTitle).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
						if hasNote {
							workspacePluginChip(c, "blk-ch-noted:"+chKey, "已批注", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
						}
					})
					if strings.TrimSpace(ch.Detail) != "" {
						ui.Text(c, ch.Detail).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).FillWidth()
					}
					if expanded {
						kit.Input(c, notePtr, kit.InputProps{
							Key:         "blk-ch-note:" + chKey,
							Label:       chTitle + "批注",
							Placeholder: "输入跟进意见…",
						})
					} else if hasNote {
						ui.Text(c, *notePtr).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(theme.UI(pl.Accent)).FillWidth()
					}
				})
			}
		})

	case "node_board":
		ui.Column(c.Key("blk-nb:" + key)).FillWidth().Gap(theme.Space2).Children(func() {
			var groupOrder []string
			grouped := map[string][]hub.DeclarativePanelNode{}
			nodeLabels := make(map[string]string, len(blk.Nodes))
			for _, n := range blk.Nodes {
				nodeLabels[n.ID] = n.Label
				g := strings.TrimSpace(n.Group)
				if g == "" {
					g = "节点"
				}
				if _, ok := grouped[g]; !ok {
					groupOrder = append(groupOrder, g)
				}
				grouped[g] = append(grouped[g], n)
			}
			for _, gName := range groupOrder {
				gName := gName
				ui.Column(c.Key("blk-nb-g:" + key + ":" + gName)).FillWidth().Gap(theme.Space1).Children(func() {
					ui.Text(c, gName).FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
					for _, n := range grouped[gName] {
						n := n
						notePtr := s.notePtr(n.ID)
						expanded := s.activeNoteKey == n.ID
						hasNote := strings.TrimSpace(*notePtr) != ""
						border := theme.UI(pl.Border)
						if expanded || hasNote {
							border = theme.UI(pl.Accent)
						}
						ui.Column(c.Key("blk-nb-n:"+key+":"+n.ID)).FillWidth().Padding(theme.Space2, theme.Space3).
							Radius(theme.RadiusCtrl).Background(theme.UI(pl.Surface)).Border(1, border).Gap(theme.Space1).Children(func() {
							row := ui.ButtonBase(c.Key("blk-nb-btn:" + key + ":" + n.ID)).Label(n.Label).FillWidth().
								AlignItems(ui.Center).Gap(theme.Space2).Justify(ui.Start)
							row.OnClick(func() {
								if s.activeNoteKey == n.ID {
									s.activeNoteKey = ""
								} else {
									s.activeNoteKey = n.ID
								}
							})
							row.Children(func() {
								ui.Box(c.Key("blk-nb-dot:"+n.ID)).Size(8, 8).Radius(theme.RadiusPill).Background(panels.ToneColor(pl, n.Tone)).Shrink(0)
								ui.Text(c, n.Label).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
								if hasNote {
									workspacePluginChip(c, "blk-nb-noted:"+n.ID, "已批注", theme.UI(pl.AccentSoft), theme.UI(pl.Accent))
								}
							})
							if strings.TrimSpace(n.Note) != "" {
								ui.Text(c, n.Note).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(t.TextMuted).FillWidth()
							}
							if expanded {
								kit.Input(c, notePtr, kit.InputProps{
									Key:         "blk-nb-note:" + n.ID,
									Label:       n.Label + "批注",
									Placeholder: "输入节点批注…",
								})
							} else if hasNote {
								ui.Text(c, *notePtr).FontSize(workspaceFontCaption).LineHeight(1.35).TextColor(theme.UI(pl.Accent)).FillWidth()
							}
						})
					}
				})
			}
			if len(blk.Edges) > 0 {
				ui.Column(c.Key("blk-nb-edges:" + key)).FillWidth().Gap(theme.Space1).Children(func() {
					ui.Text(c, "连接关系").FontSize(workspaceFontCaption).FontWeight(theme.FontWeightStrong).TextColor(t.TextMuted)
					for j, e := range blk.Edges {
						from := nodeLabels[e.From]
						if from == "" {
							from = e.From
						}
						to := nodeLabels[e.To]
						if to == "" {
							to = e.To
						}
						ui.Row(c.Key("blk-nb-e:"+key+":"+strconv.Itoa(j))).FillWidth().Padding(theme.Space1, theme.Space2).
							Radius(theme.RadiusSmall).Background(theme.UI(pl.Subtle)).Gap(theme.Space2).AlignItems(ui.Center).Children(func() {
							ui.Text(c, from+" → "+to).FontSize(workspaceFontCaption).TextColor(t.Text).Grow(1).MinWidth(0)
							if strings.TrimSpace(e.Label) != "" {
								workspacePluginChip(c, "blk-nb-el:"+strconv.Itoa(j), e.Label, theme.UI(pl.Surface), theme.UI(pl.Secondary))
							}
						})
					}
				})
			}
		})

	default: // "markdown", "section", or unknown textual block
		ui.Column(c.Key("blk-md:"+key)).FillWidth().Padding(theme.Space2, theme.Space3).
			Radius(theme.RadiusCtrl).Background(theme.UI(pl.Subtle)).Gap(theme.Space1).Children(func() {
			if strings.TrimSpace(blk.Title) != "" {
				ui.Text(c, blk.Title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text)
			}
			if strings.TrimSpace(blk.Body) != "" {
				ui.Text(c, blk.Body).FontSize(workspaceFontCaption).LineHeight(1.45).TextColor(t.Text).FillWidth()
			}
			for j, b := range blk.Bullets {
				ui.Text(c, "• "+b).Key("b-" + strconv.Itoa(j)).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(theme.UI(pl.Secondary)).FillWidth()
			}
		})
	}
}
