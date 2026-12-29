//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// workspaceModesState holds the desktop state for open ModeProfile switching,
// custom mode creation, unified Inbox projection, per-session image filtering,
// and Rex-style status strip indicators.
type workspaceModesState struct {
	service          *product.ModeService
	inbox            *product.InboxStateMachine
	images           *product.ImageContextFilter
	showAllHistory   bool
	kanbanOpen       bool
	creatorOpen      bool
	creatorTemplate  string
	creatorName      string
	creatorID        string
	creatorSidebar   string
	creatorPacks     map[string]bool
	creatorProblem   string
	caffeinateActive bool
	activePortCount  int
	remoteDevices    int
	remoteDesktopOn  bool
}

func (p *NativePage) ensureModes() *workspaceModesState {
	if p.modes.service == nil {
		svc, err := product.NewModeService("")
		if err == nil {
			p.modes.service = svc
		}
	}
	if p.modes.inbox == nil {
		p.modes.inbox = product.NewInboxStateMachine()
	}
	if p.modes.images == nil {
		p.modes.images = product.NewImageContextFilter()
	}
	if p.modes.creatorPacks == nil {
		p.modes.creatorPacks = map[string]bool{
			hub.CapabilityPackWeb:           true,
			hub.CapabilityPackFilesReadOnly: true,
			hub.CapabilityPackInteraction:   true,
		}
	}
	return &p.modes
}

func (p *NativePage) activeMode() hub.ModeProfile {
	m := p.ensureModes()
	if m.service == nil {
		return hub.BuiltinModeProfiles()[0]
	}
	return m.service.ActiveMode()
}

func (p *NativePage) switchWorkspaceMode(modeID string) {
	m := p.ensureModes()
	if m.service == nil {
		return
	}
	profile, err := m.service.SetActiveMode(modeID)
	if err != nil {
		return
	}
	// Close transient mode-specific views cleanly without stopping any running session.
	if profile.ID != hub.ModeIDCoding {
		m.kanbanOpen = false
	}
	switch profile.ID {
	case hub.ModeIDTeam:
		if p.api().Teams() != nil || p.api().Companions() != nil {
			p.openWorkspaceBotUnified()
		}
	case hub.ModeIDAutomation:
		if p.api().Automations() != nil {
			p.openWorkspaceAutomations()
		}
	default:
		if p.pane == "bot" || p.pane == "companions" || p.pane == "automation-index" || p.pane == "automations" {
			p.setPane("")
		}
	}
}

func (p *NativePage) workspaceInboxProjection() product.InboxProjection {
	m := p.ensureModes()
	signals := make([]product.InboxSignal, 0, len(p.sessions))
	for _, sess := range p.sessions {
		att := p.sessionAttention(sess)
		var ts time.Time
		switch {
		case sess.UpdatedAt >= 1_000_000_000_000:
			ts = time.UnixMilli(sess.UpdatedAt).UTC()
		case sess.UpdatedAt > 0:
			ts = time.Unix(sess.UpdatedAt, 0).UTC()
		default:
			ts = time.Now().UTC()
		}
		signals = append(signals, product.InboxSignal{
			SessionID:       sess.ID,
			Title:           sess.Title,
			ModeID:          m.service.SessionModeID(sess.ID),
			WaitingForUser:  att.Approval || att.Question,
			Running:         att.Running,
			HasUnreadResult: att.Unread,
			Pinned:          sess.Pinned,
			LastActivityAt:  ts,
		})
	}
	return m.inbox.Project(signals, time.Now().UTC())
}

// buildWorkspaceModeBar renders the Rex-inspired crisp segmented mode switcher
// at the top of the sidebar (Cmd+1..Cmd+4 shortcuts + instant-apply switching +
// 10-second "+" custom mode creator).
func (p *NativePage) buildWorkspaceModeBar(c *ui.Context) {
	m := p.ensureModes()
	if m.service == nil {
		return
	}
	modes := m.service.List(false)
	active := m.service.ActiveMode()
	t := c.Theme()

	// Keyboard shortcuts Cmd+1 .. Cmd+4 for instant mode switching.
	keys := []ui.Key{ui.Key1, ui.Key2, ui.Key3, ui.Key4}
	for i := 0; i < len(modes) && i < len(keys); i++ {
		id := modes[i].ID
		c.OnWindowShortcut(ui.Cmd, keys[i], func() {
			p.switchWorkspaceMode(id)
		})
	}

	barBg := t.SurfaceHover.Alpha(0.75)
	ui.Row(c.Key("workspace-mode-bar")).Label("Workspace mode switcher").FillWidth().MinWidth(0).
		Padding(2, 2).Gap(2).Radius(8).Background(barBg).AlignItems(ui.Center).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(r, t.Border.Alpha(0.65), 8, 1)
		}).Children(func() {
		for _, mode := range modes {
			mode := mode
			selected := mode.ID == active.ID
			btn := ui.ButtonBase(c.Key("mode-seg:"+mode.ID)).Label("Switch to " + mode.Name).
				Tooltip(mode.Name).Grow(1).MinWidth(0).Height(22).Padding(0, 4).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).Selected(selected).
				OnClick(func() { p.switchWorkspaceMode(mode.ID) })
			if selected {
				btn.Background(t.Surface).DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, t.Border.Alpha(0.8), 6, 1)
				})
			} else if btn.Hovered() || btn.FocusVisible() {
				btn.Background(t.Surface.Alpha(0.55))
			}
			btn.Children(func() {
				fg := navigationSecondary(c)
				weight := 400
				if selected {
					fg = t.Text
					weight = 600
				}
				ui.Text(c, mode.DisplayShortName()).FontSize(11).FontWeight(weight).TextColor(fg).SingleLine()
			})
		}
		if active.UI.ShowKanbanToggle {
			boardOn := p.pane == "board"
			boardBtn := ui.ButtonBase(c.Key("workspace-board-toggle")).Label("Workspace board").Tooltip("工作区板").
				Size(22, 22).Shrink(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).Selected(boardOn).
				OnClick(func() {
					if p.pane == "board" {
						m.kanbanOpen = false
						p.setPane("")
					} else {
						m.kanbanOpen = true
						p.setPane("board")
					}
				})
			if boardOn {
				boardBtn.Background(t.Surface).DrawOver(func(painter *ui.Painter, r ui.Rect) {
					painter.Stroke(r, t.Border.Alpha(0.8), 6, 1)
				})
			} else if boardBtn.Hovered() || boardBtn.FocusVisible() {
				boardBtn.Background(t.Surface.Alpha(0.7))
			}
			boardBtn.Children(func() {
				fg := navigationSecondary(c)
				if boardOn {
					fg = t.Accent
				}
				ui.Icon(c, workspaceIcon("panels-top-left")).Size(12, 12).TextColor(fg)
			})
		}
		addBtn := ui.ButtonBase(c.Key("mode-seg-add")).Label("新建自定义模式").Tooltip("新建自定义模式").
			Size(22, 22).Shrink(0).Radius(6).AlignItems(ui.Center).Justify(ui.Center).
			OnClick(func() {
				m.creatorOpen = !m.creatorOpen
				if m.creatorOpen {
					m.creatorTemplate = active.ID
					m.creatorSidebar = active.UI.Sidebar
					m.creatorProblem = ""
				}
			})
		if addBtn.Hovered() || addBtn.FocusVisible() || m.creatorOpen {
			addBtn.Background(t.Surface.Alpha(0.7))
		}
		addBtn.Children(func() {
			ui.Icon(c, workspaceIcon("plus")).Size(11, 11).TextColor(navigationSecondary(c))
		})
	})

	if m.creatorOpen {
		p.buildWorkspaceModeCreator(c)
	}
}

// buildWorkspaceModeCreator renders the 10-second 3-step custom mode composer
// (Template + Name + Coarse Capability Packs) saving a real declarative mode.json.
func (p *NativePage) buildWorkspaceModeCreator(c *ui.Context) {
	m := p.ensureModes()
	t := c.Theme()
	ui.Column(c.Key("mode-creator-card")).Label("Create custom mode").FillWidth().MinWidth(0).
		Margin(4, 0, 4, 0).Padding(8, 8).Gap(6).Radius(10).Background(t.Surface).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Stroke(r, t.Border, 10, 1)
		}).Children(func() {
		ui.Row(c).FillWidth().AlignItems(ui.Center).Children(func() {
			ui.Text(c, "新建自定义模式").FontSize(12).FontWeight(600).TextColor(t.Text).Grow(1)
			ui.ButtonBase(c.Key("mode-creator-close")).Label("关闭新建模式").Size(20, 20).Radius(6).
				AlignItems(ui.Center).Justify(ui.Center).OnClick(func() { m.creatorOpen = false }).
				Children(func() { ui.Icon(c, workspaceIcon("x")).Size(12, 12).TextColor(t.TextMuted) })
		})
		ui.TextInput(c.Key("mode-creator-name"), &m.creatorName).Label("模式名称").Placeholder("例如：只读代码审阅").FillWidth()
		// Coarse capability pack toggles (instant state, 1 click per pack).
		packs := []struct{ id, label string }{
			{hub.CapabilityPackWeb, "联网"},
			{hub.CapabilityPackFilesReadOnly, "只读文件"},
			{hub.CapabilityPackCoding, "编程写入"},
			{hub.CapabilityPackMemory, "记忆"},
			{hub.CapabilityPackBrowser, "浏览器"},
		}
		ui.Row(c.Key("mode-creator-packs")).FillWidth().Gap(4).Wrap().Children(func() {
			for _, pk := range packs {
				pk := pk
				on := m.creatorPacks[pk.id]
				chip := ui.ButtonBase(c.Key("mode-pack:"+pk.id)).Label("能力包 " + pk.label).
					Padding(2, 7).Radius(6).Selected(on).OnClick(func() {
					m.creatorPacks[pk.id] = !m.creatorPacks[pk.id]
				})
				if on {
					chip.Background(workspacePalette(c).selection).DrawOver(func(painter *ui.Painter, r ui.Rect) {
						painter.Stroke(r, t.Accent.Alpha(0.5), 6, 1)
					})
				} else {
					chip.Background(t.SurfaceHover)
				}
				chip.Children(func() {
					fg := t.TextMuted
					if on {
						fg = t.Accent
					}
					ui.Text(c, pk.label).FontSize(11).TextColor(fg).SingleLine()
				})
			}
		})
		if m.creatorProblem != "" {
			ui.Text(c, m.creatorProblem).FontSize(11).TextColor(t.Danger).Wrap()
		}
		ui.Row(c).FillWidth().Gap(6).Justify(ui.End).Children(func() {
			workspaceControlButton(c, "mode-creator-cancel", "取消", "ghost", false).OnClick(func() {
				m.creatorOpen = false
			})
			workspaceControlButton(c, "mode-creator-save", "创建", "primary", strings.TrimSpace(m.creatorName) == "").OnClick(func() {
				name := strings.TrimSpace(m.creatorName)
				if name == "" {
					m.creatorProblem = "请输入模式名称"
					return
				}
				slug := sanitizeModeSlug(name)
				profile, err := m.service.CloneFromTemplate(m.creatorTemplate, slug, name)
				if err != nil {
					m.creatorProblem = err.Error()
					return
				}
				var selectedPacks []string
				for pk, enabled := range m.creatorPacks {
					if enabled {
						selectedPacks = append(selectedPacks, pk)
					}
				}
				profile.AI.CapabilityPacks = selectedPacks
				if _, err := m.service.Save(profile); err != nil {
					m.creatorProblem = err.Error()
					return
				}
				_, _ = m.service.SetActiveMode(profile.ID)
				m.creatorName = ""
				m.creatorProblem = ""
				m.creatorOpen = false
			})
		})
	})
}

func sanitizeModeSlug(name string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if r == ' ' || r == '-' || r == '_' {
			if b.Len() > 0 && b.String()[b.Len()-1] != '-' {
				b.WriteByte('-')
			}
		}
	}
	s := strings.Trim(b.String(), "-")
	if s == "" {
		return fmt.Sprintf("custom-%d", time.Now().Unix()%100000)
	}
	return s
}

// buildWorkspaceStatusStrip renders the compact 24px Rex-inspired global status
// strip along the bottom of the main workspace column showing active mode,
// Needs You, running agents, caffeinate toggle, active ports, and connected
// remote devices without consuming sidebar task-list height.
func (p *NativePage) buildWorkspaceStatusStrip(c *ui.Context) {
	m := p.ensureModes()
	proj := p.workspaceInboxProjection()
	active := p.activeMode()
	t := c.Theme()

	ui.Column(c.Key("workspace-status-strip-wrap")).FillWidth().MinWidth(0).Shrink(0).Gap(0).Children(func() {
		ui.Box(c).FillWidth().Height(1).Background(t.Border.Alpha(0.45))
		ui.Row(c.Key("workspace-status-strip")).Label("Workspace status strip").FillWidth().MinWidth(0).
			Height(25).Padding(0, 12).Gap(8).AlignItems(ui.Center).
			Background(t.SurfaceHover.Alpha(0.32)).Children(func() {
			ui.Text(c, active.Name).FontSize(11).FontWeight(500).TextColor(t.TextMuted).SingleLine()
			if proj.NeedsYouCount > 0 {
				pill := ui.ButtonBase(c.Key("status-needs-you")).Label(fmt.Sprintf("%d 项待处理", proj.NeedsYouCount)).
					Padding(1, 6).Radius(6).Background(t.Warning.Alpha(0.16)).
					OnClick(func() { p.openWorkspaceSearch() })
				pill.Children(func() {
					ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
						ui.Box(c).Size(5, 5).Radius(3).Background(t.Warning)
						ui.Text(c, fmt.Sprintf("待处理 %d", proj.NeedsYouCount)).FontSize(11).FontWeight(500).TextColor(t.Warning).SingleLine()
					})
				})
			} else if proj.RunningCount > 0 {
				ui.Text(c, fmt.Sprintf("运行 %d", proj.RunningCount)).FontSize(11).TextColor(t.Accent).SingleLine()
			}
			ui.Spacer(c)
			// Caffeinate toggle (instant-apply).
			caf := ui.ButtonBase(c.Key("status-caffeinate")).Label("防休眠开关").
				Tooltip("运行中防系统休眠").Padding(2, 5).Radius(5).
				OnClick(func() { m.caffeinateActive = !m.caffeinateActive })
			if m.caffeinateActive {
				caf.Background(t.Accent.Alpha(0.14))
			} else if caf.Hovered() {
				caf.Background(t.SurfaceHover)
			}
			caf.Children(func() {
				fg := t.TextMuted
				if m.caffeinateActive {
					fg = t.Accent
				}
				ui.Icon(c, workspaceIcon("sparkles")).Size(12, 12).TextColor(fg)
			})
			// Active ports summary.
			if m.activePortCount > 0 {
				ui.Text(c, fmt.Sprintf(":%d", m.activePortCount)).FontSize(11).TextColor(t.TextMuted).SingleLine()
			}
			// Remote devices & desktop indicator.
			devBtn := ui.ButtonBase(c.Key("status-remote-devices")).Label("状态与设备").
				Tooltip("远程与手机设备").Padding(2, 5).Radius(5).
				OnClick(func() { p.openWorkspaceSettingsCategory("remote") })
			if devBtn.Hovered() {
				devBtn.Background(t.SurfaceHover)
			}
			devBtn.Children(func() {
				dotColor := t.TextMuted.Alpha(0.55)
				if m.remoteDevices > 0 || m.remoteDesktopOn {
					dotColor = t.Success
				}
				ui.Row(c).Gap(4).AlignItems(ui.Center).Children(func() {
					ui.Box(c).Size(6, 6).Radius(3).Background(dotColor)
					ui.Text(c, fmt.Sprintf("%d", m.remoteDevices)).FontSize(11).TextColor(t.TextMuted).SingleLine()
				})
			})
		})
	})
}

// workRhythmKind classifies one step in the compact 2px vertical Work Rhythm Bar.
type workRhythmKind uint8

const (
	workRhythmThink workRhythmKind = iota
	workRhythmRead
	workRhythmExec
	workRhythmEdit
)

type workRhythmStep struct {
	Kind   workRhythmKind
	Failed bool
}

// buildWorkRhythmBar renders a compact horizontal cluster of 2px semantic
// vertical bars (think=3px, read=6px, exec=10px, edit=14px; red only on true
// failure) inspired by Cindy's work rhythm bar in crisp Rex neutral tones.
func buildWorkRhythmBar(c *ui.Context, key string, steps []workRhythmStep) {
	if len(steps) == 0 {
		return
	}
	t := c.Theme()
	// Compress >40 steps preserving failure highlights.
	display := steps
	if len(display) > 40 {
		compressed := make([]workRhythmStep, 0, 40)
		bucket := (len(display) + 39) / 40
		for i := 0; i < len(display); i += bucket {
			end := i + bucket
			if end > len(display) {
				end = len(display)
			}
			merged := display[i]
			for j := i + 1; j < end; j++ {
				if display[j].Kind > merged.Kind {
					merged.Kind = display[j].Kind
				}
				if display[j].Failed {
					merged.Failed = true
				}
			}
			compressed = append(compressed, merged)
		}
		display = compressed
	}
	ui.Row(c.Key(key)).Label("Work rhythm").Height(16).Gap(2).AlignItems(ui.End).Children(func() {
		for idx, st := range display {
			var h float32
			var col ui.Color
			switch st.Kind {
			case workRhythmThink:
				h, col = 3, t.TextMuted.Alpha(0.45)
			case workRhythmRead:
				h, col = 6, t.TextMuted.Alpha(0.75)
			case workRhythmExec:
				h, col = 10, t.Text.Alpha(0.65)
			case workRhythmEdit:
				h, col = 14, t.Text
			}
			if st.Failed {
				col = t.Danger
			}
			ui.Box(c.Key(fmt.Sprintf("bar-%d", idx))).Size(2, h).Radius(1).Background(col).Shrink(0)
		}
	})
}

// Unused import guard for kit when referenced by sibling helpers.
var _ = kit.ToneSecondary
var _ = theme.Space1
