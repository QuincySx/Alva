// INPUT: Shared committed preference owner, page-local drafts and MyGo native controls/themes.
// OUTPUT: Session-free General settings, explicit Save/Reload and application appearance projection.
// POS: [L7 Hub UI] Edits presentation preferences only; no SQL, validation policy or execution ownership.
//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"strconv"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type preferencesPane struct {
	base                 hub.Preferences
	theme, density, size string
	spacing, width       string
	reducedMotion        bool
	loading, saving      bool
	readFailed           bool
	saved                bool
	epoch                uint64
	problem              string
}

func (p *preferencesPane) dirty() bool {
	return p.theme != p.base.Theme || p.density != p.base.Density || p.size != strconv.Itoa(p.base.FontSize) || p.spacing != p.base.ReadingSpacing || p.width != p.base.ReadingWidth || p.reducedMotion != p.base.ReducedMotion
}
func (p *preferencesPane) accept(value hub.Preferences) {
	if value.Revision != p.base.Revision {
		p.saved = false
	}
	p.base = value
	p.theme = value.Theme
	p.density = value.Density
	p.size = strconv.Itoa(value.FontSize)
	p.spacing = value.ReadingSpacing
	p.width = value.ReadingWidth
	p.reducedMotion = value.ReducedMotion
}

// restoreDefaults changes only the draft; Save commits it like any edit.
// Density keeps its hidden saved value because it has no visible control.
func (p *preferencesPane) restoreDefaults() {
	defaults := hub.DefaultPreferences()
	p.theme = defaults.Theme
	p.size = strconv.Itoa(defaults.FontSize)
	p.spacing = defaults.ReadingSpacing
	p.width = defaults.ReadingWidth
	p.reducedMotion = defaults.ReducedMotion
	p.problem = ""
	p.saved = false
}
func (p *NativePage) openPreferences() {
	p.setPane("preferences")
	if !p.preferences.dirty() || p.preferences.base.Revision == 0 {
		p.reloadPreferences()
	}
}
func (p *NativePage) reloadPreferences() {
	if p.Service.Preferences == nil || p.preferences.saving || p.preferences.loading {
		return
	}
	p.preferences.loading = true
	p.preferences.saved = false
	p.preferences.epoch++
	epoch := p.preferences.epoch
	go func() {
		value, err := p.Service.Preferences.Read(p.ctx)
		p.dispatch(func() {
			if p.preferences.epoch != epoch {
				return
			}
			p.preferences.loading = false
			if err != nil {
				p.preferences.readFailed = true
				p.preferences.problem = "Could not read saved preferences. Reload to retry."
				return
			}
			p.preferences.accept(value)
			p.preferences.readFailed = false
			p.preferences.problem = ""
		})
	}()
}
func (p *NativePage) savePreferences() {
	v := &p.preferences
	if p.Service.Preferences == nil || v.saving || v.loading || v.readFailed || v.base.Revision == 0 || !v.dirty() {
		return
	}
	size, err := strconv.Atoi(v.size)
	if err != nil {
		v.problem = "Choose a supported body size."
		return
	}
	theme, spacing, width := v.theme, v.spacing, v.width
	update := hub.PreferenceUpdate{ExpectedRevision: v.base.Revision, Theme: &theme, ReadingSpacing: &spacing, ReadingWidth: &width, FontSize: &size}
	reducedMotion := v.reducedMotion
	update.ReducedMotion = &reducedMotion
	v.saving = true
	v.saved = false
	v.problem = ""
	v.epoch++
	epoch := v.epoch
	go func() {
		value, err := p.Service.Preferences.Update(p.ctx, update)
		p.dispatch(func() {
			if v.epoch != epoch {
				return
			}
			v.saving = false
			if err != nil {
				switch {
				case errors.Is(err, hub.ErrPreferenceConflict):
					v.problem = "Preferences changed in another window or client."
				case errors.Is(err, context.Canceled):
					v.problem = "Save canceled."
				default:
					v.problem = "Could not save preferences."
				}
				return
			}
			v.accept(value)
			v.problem = ""
			v.saved = true
		})
	}()
}

// Keep the window's context and save owner alive until storage actually returns.
func (p *NativePage) guardPreferencesClose(event *mygo.CloseEvent) bool {
	if p.uiPluginSettings.saving {
		event.PreventDefault()
		return true
	}
	if !p.preferences.saving {
		return false
	}
	event.PreventDefault()
	p.setPane("preferences")
	p.preferences.problem = "Preferences are still saving."
	return true
}

func preferenceValueLabel(value string) string {
	switch value {
	case "system":
		return "跟随系统"
	case "light":
		return "浅色"
	case "dark":
		return "深色"
	case "comfortable":
		return "舒适"
	case "compact":
		return "紧凑"
	case "":
		return "标准"
	case "relaxed":
		return "宽松"
	case "12", "13", "14", "16", "18":
		return value + " px"
	default:
		return value
	}
}

func preferenceReadingWidthLabel(value string) string {
	switch value {
	case "narrow":
		return "窄"
	case "full":
		return "全宽"
	default:
		return "宽"
	}
}

func preferenceSettingRow(c *ui.Context, key, label, accessibleLabel, description string, divided bool, control func()) {
	row := ui.Row(c.Key(key)).FillWidth().AlignItems(ui.Center).Padding(theme.Space2, 0).Gap(theme.Space3)
	if divided {
		border := c.Theme().Border
		row.DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, border, 0)
		})
	}
	row.Children(func() {
		ui.Row(c).Grow(1).MinWidth(0).Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
			ui.Text(c, label).Label(accessibleLabel).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).MinWidth(0).Wrap()
			kit.Help(c, label, description)
		})
		control()
	})
}

func (p *NativePage) preferenceChoice(c *ui.Context, key, label, accessibleLabel string, value *string, options []string, disabled, divided bool, edited func()) {
	p.preferenceChoiceWithLabels(c, key, label, accessibleLabel, value, options, preferenceValueLabel, disabled, divided, edited)
}

func (p *NativePage) preferenceChoiceWithLabels(c *ui.Context, key, label, accessibleLabel string, value *string, options []string, labelOf func(string) string, disabled, divided bool, edited func()) {
	display := labelOf(*value)
	choices := make([]string, len(options))
	for i, option := range options {
		choices[i] = labelOf(option)
	}
	preferenceSettingRow(c, key, label, accessibleLabel, "", divided, func() {
		palette := workspacePalette(c)
		choice := workspaceControlValueSelect(c, "preference-"+key, &display, choices).
			Label("Select " + accessibleLabel).Width(112).MinWidth(0).
			Background(palette.subtle).TextColor(c.Theme().Text).Disabled(disabled).
			OnChange(func() {
				for i, option := range options {
					if display == choices[i] {
						*value = option
						edited()
						return
					}
				}
			})
		if !disabled {
			p.locateSetting("general-"+key, choice)
		}
		if !disabled && choice.Hovered() {
			choice.Background(palette.hover)
		}
	})
}

func preferenceProblemText(problem string) string {
	switch problem {
	case "Could not read saved preferences. Reload to retry.":
		return "无法读取已保存的偏好。"
	case "Choose a supported body size.":
		return "请选择受支持的正文大小。"
	case "Preferences changed in another window or client.":
		return "偏好已在其他窗口或客户端更改。"
	case "Save canceled.":
		return "保存已取消。"
	case "Could not save preferences.":
		return "无法保存偏好。"
	case "Preferences are still saving.":
		return "正在保存偏好…"
	default:
		return problem
	}
}

func (p *NativePage) buildPreferences(c *ui.Context) {
	v := &p.preferences
	options := hub.PreferenceChoices()
	sizes := make([]string, len(options.FontSizes))
	for i, n := range options.FontSizes {
		sizes[i] = strconv.Itoa(n)
	}
	disabled := v.base.Revision == 0 || v.loading || v.saving
	edited := func() { v.saved = false }
	ui.Text(c, "通用").Role(ui.RoleHeading).Level(1).
		FontSize(workspaceFontHeading).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
	ui.Scroll(c.Key("general-settings-scroll")).Label("General settings content").Grow(1).FillWidth().MinWidth(0).MinHeight(0).Children(func() {
		ui.Column(c).FillWidth().Gap(theme.Space4).Children(func() {
			ui.Column(c.Key("preferences-appearance")).Label("Preferences appearance").FillWidth().Gap(theme.Space1).Children(func() {
				ui.Text(c, "外观").Role(ui.RoleHeading).Level(2).FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
				p.preferenceChoice(c, "theme", "颜色主题", "Color theme", &v.theme, options.Themes, disabled, true, edited)
				preferenceSettingRow(c, "motion", "减弱动效", "Reduce motion setting", "系统要求减弱动效时始终遵循系统。", false, func() {
					control := workspaceControlSwitch(c, "preference-reduced-motion", &v.reducedMotion, disabled).
						Label("Reduce application motion").OnChange(edited)
					if !disabled {
						p.locateSetting("general-motion", control)
					}
				})
			})
			ui.Column(c.Key("preferences-reading")).Label("Preferences reading").FillWidth().Gap(theme.Space1).Children(func() {
				ui.Text(c, "聊天阅读").Role(ui.RoleHeading).Level(2).FontSize(workspaceFontSubtitle).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
				p.preferenceChoice(c, "size", "聊天字号", "Body size", &v.size, sizes, disabled, true, edited)
				p.preferenceChoice(c, "reading", "阅读间距", "Reading spacing", &v.spacing, options.ReadingSpacings, disabled, true, edited)
				p.preferenceChoiceWithLabels(c, "width", "对话宽度", "Conversation width", &v.width, options.ReadingWidths, preferenceReadingWidthLabel, disabled, false, edited)
				p.buildPreferenceReadingPreview(c)
			})
			p.buildPreferenceActions(c, disabled)
		})
	})
}

func (p *NativePage) buildPreferenceReadingPreview(c *ui.Context) {
	v := &p.preferences
	preview := hub.Preferences{ReadingSpacing: v.spacing}
	lineHeight, paragraph, _ := preview.ReadingMetrics()
	size, parseErr := strconv.Atoi(v.size)
	if parseErr != nil {
		size = hub.DefaultPreferences().FontSize
	}
	scale := c.Preferences().TextScale
	if scale <= 0 {
		scale = 1
	}
	ui.Column(c.Key("reading-preview")).Label("Reading preview").FillWidth().Padding(theme.Space3).Gap(theme.Space2).
		Margin(theme.Space1, 0, 0, 0).Radius(theme.RadiusCtrl).Background(workspacePalette(c).subtle).Children(func() {
		ui.Text(c, "聊天预览").FontSize(theme.FontSizeCaption).LineHeight(theme.LineNormal).TextColor(c.Theme().TextMuted)
		ui.Column(c).FillWidth().Gap(paragraph).Children(func() {
			ui.Text(c, "我会先看项目结构，把值得关注的文件列出来。").FontSize(float32(size) * scale).LineHeight(lineHeight).Wrap()
			ui.Text(c, "确认范围后，再逐项检查。").FontSize(float32(size) * scale).LineHeight(lineHeight).Wrap()
		})
	})
}

func (p *NativePage) buildPreferenceActions(c *ui.Context, disabled bool) {
	v := &p.preferences
	t := c.Theme()
	dirty := v.dirty()
	problem := v.problem
	if problem == "" && !v.saving && !v.loading && p.Service.Preferences != nil && v.base.Revision != 0 && v.base.Revision != p.Service.Preferences.Snapshot().Revision && dirty {
		problem = "Preferences changed in another window or client."
	}
	status, color := "", t.TextMuted
	switch {
	case v.loading:
		status = "正在加载偏好…"
	case problem != "":
		status, color = preferenceProblemText(problem), t.Danger
	case v.saving:
		status = "正在保存偏好…"
	case dirty && v.base.Revision != 0:
		status = "有未保存的更改"
	case v.saved:
		status, color = "偏好已保存", t.Success
	}
	ui.Row(c.Key("preferences-actions")).Label("Preference actions").FillWidth().Gap(theme.Space4).AlignItems(ui.Center).
		Padding(theme.Space3, 0, theme.Space1, 0).
		DrawOver(func(painter *ui.Painter, r ui.Rect) {
			painter.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, t.Border, 0)
		}).Children(func() {
		if status == "" {
			ui.Spacer(c)
		} else {
			ui.Text(c, status).Role(ui.RoleStatus).Grow(1).MinWidth(0).
				FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(color).Wrap()
		}
		ui.Row(c).Shrink(0).Gap(theme.Space2).Children(func() {
			workspaceControlButton(c, "preference-defaults", "恢复默认", "ghost", disabled).Label("Restore default preferences").
				Tooltip("把草稿改回默认外观，点保存后生效").OnClick(v.restoreDefaults)
			workspaceControlButton(c, "preference-reload", "重新加载", "secondary", v.loading || v.saving).Label("Reload preferences").OnClick(p.reloadPreferences)
			p.workspaceControlAction(c, "preference-save", "保存偏好", "", "primary", v.saving, p.savePreferences, disabled || v.readFailed || !dirty).
				Label("Save preferences")
		})
	})
}

func (p *NativePage) observePreferences() {
	if p.Service.Preferences == nil {
		return
	}
	p.observeWorkspaceLayoutPreferences()
	if !p.preferences.loading && !p.preferences.saving && (p.preferences.base.Revision == 0 || !p.preferences.dirty()) {
		p.preferences.accept(p.Service.Preferences.Snapshot())
	}
}

func (p *NativePage) applyPreferences(c *ui.Context) {
	value := p.readingPreferences()
	appearance := theme.ForceLight
	switch value.Theme {
	case "system":
		appearance = theme.System
	case "dark":
		appearance = theme.ForceDark
	}
	theme.Apply(c, theme.Options{Appearance: appearance, ReduceMotion: value.ReducedMotion})
	t := *c.Theme()
	system := c.Preferences()
	scale := system.TextScale
	if scale <= 0 {
		scale = 1
	}
	t.FontSize = float32(value.FontSize) * scale
	if system.HighContrast {
		t.Border = t.Border.Mix(t.Text, .45)
		t.TextMuted = t.TextMuted.Mix(t.Text, .4)
	}
	c.SetTheme(&t)
}

// readingPreferences reads the shared committed snapshot, never a settings
// pane draft or SQL. Every ordinary chat consumes the same reading policy.
func (p *NativePage) readingLineHeight() float32 {
	lineHeight, _, _ := p.readingPreferences().ReadingMetrics()
	return lineHeight
}

func (p *NativePage) readingPreferences() hub.Preferences {
	if p.Service.Preferences != nil {
		return p.Service.Preferences.Snapshot()
	}
	return hub.DefaultPreferences()
}
