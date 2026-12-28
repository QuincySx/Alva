//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"strconv"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo"
	"github.com/egoist/mygo/ui"
)

type preferencesPane struct {
	base                 hub.Preferences
	theme, density, size string
	terminalTheme        string
	codeTheme            string
	spacing, width       string
	restore, keep        bool
	reducedMotion        bool
	systemDark           bool
	loading, saving      bool
	readFailed           bool
	saved                bool
	epoch                uint64
	problem              string
}

func (p *preferencesPane) dirty() bool {
	return p.density != p.base.Density || !p.matches(p.base)
}

func (p *preferencesPane) matches(v hub.Preferences) bool {
	return p.codeTheme == v.CodeTheme && p.terminalTheme == v.TerminalTheme && p.theme == v.Theme &&
		p.size == strconv.Itoa(v.FontSize) && p.spacing == v.ReadingSpacing && p.width == v.ReadingWidth &&
		p.reducedMotion == v.ReducedMotion && p.restore == !v.SkipWorkspaceRestore && p.keep == v.KeepTerminals
}

func (p *preferencesPane) edited() {
	p.saved = false
	if !p.readFailed && p.problem != "Preferences changed in another window or client." {
		p.problem = ""
	}
}

func (p *preferencesPane) accept(value hub.Preferences) {
	if value.Revision != p.base.Revision {
		p.saved = false
		if !p.readFailed {
			p.problem = ""
		}
	}
	p.base = value
	p.terminalTheme = value.TerminalTheme
	p.codeTheme = value.CodeTheme
	p.theme = value.Theme
	p.density = value.Density
	p.size = strconv.Itoa(value.FontSize)
	p.spacing = value.ReadingSpacing
	p.width = value.ReadingWidth
	p.restore, p.keep = !value.SkipWorkspaceRestore, value.KeepTerminals
	p.reducedMotion = value.ReducedMotion
}

// restoreDefaults changes only the draft; Save commits it like any edit.
// Density keeps its hidden saved value because it has no visible control.
func (p *preferencesPane) restoreDefaults() {
	defaults := hub.DefaultPreferences()
	p.terminalTheme = defaults.TerminalTheme
	p.codeTheme = defaults.CodeTheme
	p.theme = defaults.Theme
	p.size = strconv.Itoa(defaults.FontSize)
	p.spacing = defaults.ReadingSpacing
	p.width = defaults.ReadingWidth
	p.restore, p.keep = !defaults.SkipWorkspaceRestore, defaults.KeepTerminals
	p.reducedMotion = defaults.ReducedMotion
	p.edited()
}
func (p *NativePage) openPreferences() {
	p.setPane("preferences")
	if !p.preferences.dirty() || p.preferences.base.Revision == 0 {
		p.reloadPreferences()
	}
}
func (p *NativePage) reloadPreferences() {
	if p.api().Preferences() == nil || p.preferences.saving || p.preferences.loading {
		return
	}
	p.preferences.loading = true
	p.preferences.saved = false
	p.preferences.epoch++
	epoch := p.preferences.epoch
	go func() {
		value, err := p.api().Preferences().Read(p.ctx)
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
			p.acceptPresentationPreferences(value)
			p.preferences.accept(value)
			p.preferences.readFailed = false
			p.preferences.problem = ""
		})
	}()
}
func (p *NativePage) savePreferences() {
	v := &p.preferences
	if p.api().Preferences() == nil || v.saving || v.loading || v.readFailed || v.base.Revision == 0 || !v.dirty() {
		return
	}
	size, err := strconv.Atoi(v.size)
	if err != nil {
		v.problem = "Choose a supported body size."
		return
	}
	terminalTheme := v.terminalTheme
	codeTheme := v.codeTheme
	theme, spacing, width := v.theme, v.spacing, v.width
	update := hub.PreferenceUpdate{ExpectedRevision: v.base.Revision, Theme: &theme, TerminalTheme: &terminalTheme, CodeTheme: &codeTheme, ReadingSpacing: &spacing, ReadingWidth: &width, FontSize: &size}
	reducedMotion := v.reducedMotion
	update.ReducedMotion = &reducedMotion
	skip, keep := !v.restore, v.keep
	update.SkipWorkspaceRestore, update.KeepTerminals = &skip, &keep
	v.saving = true
	v.saved = false
	v.problem = ""
	v.epoch++
	epoch := v.epoch
	go func() {
		value, err := p.api().Preferences().Update(p.ctx, update)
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
			p.acceptPresentationPreferences(value)
			v.accept(value)
			v.problem = ""
			v.saved = true
			p.refreshPresentation()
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
	case "wide":
		return "宽"
	case "full":
		return "全宽"
	default:
		return "舒适"
	}
}

func preferenceRows(c *ui.Context, key string, content func()) {
	_, height := c.Size()
	pad := float32(theme.Space1)
	if height < 760 {
		pad = 2
	}
	ui.Column(c.Key(key)).FillWidth().Padding(pad, theme.Space1).Radius(10).
		Background(workspacePalette(c).subtle).Children(content)
}

func (p *NativePage) preferenceSettingRow(c *ui.Context, key, label, accessibleLabel, hint string, control func()) {
	_, height := c.Size()
	minH := float32(theme.ControlHeight + theme.Space1)
	if height < 760 {
		minH = theme.ControlHeight
	}
	row := ui.Row(c.Key(key)).FillWidth().MinHeight(minH).Padding(0, theme.Space2).AlignItems(ui.Center).Gap(theme.Space2)
	if p.settingsFind.selected == "general-"+key {
		pal := workspacePalette(c)
		row.Radius(theme.RadiusCtrl).Background(pal.subtle.Mix(pal.selection, .75))
	}
	if hint != "" {
		row.Tooltip(hint)
	}
	row.Children(func() {
		name := ui.Text(c, label).Label(accessibleLabel).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).Grow(1).MinWidth(0).Wrap()
		if hint != "" {
			name.TextColor(c.Theme().TextMuted)
		}
		control()
	})
}

// Keep the draft's colors local to its previews, including when returning
// to the OS appearance from a forced light or dark theme.
func (p *preferencesPane) previewPalette() theme.Palette {
	return theme.For(p.theme == "dark" || p.theme == "system" && p.systemDark)
}

func (p *preferencesPane) themePreview(c *ui.Context) {
	pal := p.previewPalette()
	ui.Row(c.Key("theme-preview")).Label("外观预览").Width(82).Height(26).AlignItems(ui.Center).Justify(ui.Center).Radius(6).
		Background(theme.UI(pal.Surface)).Children(func() {
		ui.Text(c, "Aa 文").FontSize(14).FontWeight(theme.FontWeightStrong).TextColor(theme.UI(pal.Text))
	})
}

func (p *NativePage) preferenceChoice(c *ui.Context, key, label, accessibleLabel string, value *string, options []string, disabled bool, edited func()) {
	p.preferenceChoiceWithLabels(c, key, label, accessibleLabel, value, options, preferenceValueLabel, disabled, edited)
}

func (p *NativePage) preferenceChoiceWithLabels(c *ui.Context, key, label, accessibleLabel string, value *string, options []string, labelOf func(string) string, disabled bool, edited func()) {
	choices := make([]kit.Option[string], len(options))
	for i, option := range options {
		choices[i] = kit.Option[string]{Value: option, Label: labelOf(option)}
		if key == "theme" {
			switch option {
			case "system":
				choices[i].Icon = icon.Window
			case "light":
				choices[i].Icon = icon.Sun
			case "dark":
				choices[i].Icon = icon.Moon
			}
		}
	}
	p.preferenceSettingRow(c, key, label, accessibleLabel, "", func() {
		width, _ := c.Size()
		if width >= 540 {
			switch key {
			case "theme":
				p.preferences.themePreview(c)
			case "code-theme":
				codeThemePreview(c, *value)
			case "terminal-theme":
				terminalThemePreview(c, terminalColors(*value))
			}
		}
		choice := kit.Select(c, value, choices, kit.SelectProps{
			Key: "preference-" + key, Label: "Select " + accessibleLabel, Plain: true,
			Placeholder: labelOf(*value), Disabled: disabled, PopupMaxHeight: 320,
		}).Width(128).MinWidth(0).Value(labelOf(*value)).OnChange(edited)
		if !disabled {
			p.locateSetting("general-"+key, choice)
		}
		// The plain select and the group share the same subtle surface.
		if !disabled && choice.Hovered() {
			choice.Background(workspacePalette(c).hover)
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
	edited := v.edited
	c.OnWindowShortcut(ui.Cmd, ui.KeyS, p.savePreferences)
	settingsPageTitle(c, "通用", "")
	_, height := c.Size()
	sectionGap, headingGap := float32(20), float32(theme.Space2)
	if height < 760 {
		sectionGap = theme.Space3
		headingGap = theme.Space1
	}
	settingsScroll(c, "general-settings-scroll", "General settings content").MinWidth(0).Children(func() {
		ui.Column(c).FillWidth().Gap(sectionGap).Children(func() {
			ui.Column(c.Key("preferences-appearance")).Label("Preferences appearance").FillWidth().Gap(headingGap).Children(func() {
				ui.Text(c, "外观").Role(ui.RoleHeading).Level(2).FontSize(settingsGroupFont).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
				preferenceRows(c, "appearance-card", func() {
					p.preferenceChoice(c, "theme", "颜色主题", "Color theme", &v.theme, options.Themes, disabled, edited)
					p.preferenceChoiceWithLabels(c, "terminal-theme", "终端主题", "Terminal theme", &v.terminalTheme, options.TerminalThemes, func(id string) string { return terminalColors(id).name }, disabled, edited)
					p.preferenceChoiceWithLabels(c, "code-theme", "代码主题", "Code theme", &v.codeTheme, options.CodeThemes, codeThemeLabel, disabled, edited)
					p.preferenceSettingRow(c, "motion", "减弱动效", "Reduce motion setting", "", func() {
						control := workspaceControlSwitch(c, "preference-reduced-motion", &v.reducedMotion, disabled).
							Label("Reduce application motion").Tooltip("系统要求减弱动效时始终遵循系统。").OnChange(edited)
						if !disabled {
							p.locateSetting("general-motion", control)
						}
					})
				})
			})
			ui.Column(c.Key("preferences-workspace")).Label("Preferences workspace").FillWidth().Gap(headingGap).Children(func() {
				ui.Text(c, "工作台").Role(ui.RoleHeading).Level(2).FontSize(settingsGroupFont).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
				preferenceRows(c, "workspace-card", func() {
					var dependency string
					if !v.restore {
						dependency = "需先开启「启动时恢复工作台」"
					}
					p.preferenceSettingRow(c, "restore", "启动时恢复工作台", "Restore workspace setting", "", func() {
						restore := workspaceControlSwitch(c, "restore-workspace", &v.restore, disabled).Label("Restore workspace").OnChange(func() {
							if !v.restore {
								v.keep = false
							}
							edited()
						})
						if !disabled {
							p.locateSetting("general-restore", restore)
							if !v.restore {
								p.locateSetting("general-keep", restore)
							}
						}
					})
					p.preferenceSettingRow(c, "keep", "关窗后保持工作台运行", "Keep terminals setting", dependency, func() {
						keep := workspaceControlSwitch(c, "keep-terminals", &v.keep, disabled || !v.restore).Label("Keep terminals running").Tooltip("关闭最后一个窗口后，Agent 和终端继续运行。退出应用时只保留终端。").OnChange(edited)
						if !v.restore {
							keep.Description(dependency).Tooltip(dependency)
						} else if !disabled {
							p.locateSetting("general-keep", keep)
						}
					})
				})
			})
			ui.Column(c.Key("preferences-reading")).Label("Preferences reading").FillWidth().Gap(headingGap).Children(func() {
				ui.Text(c, "聊天阅读").Role(ui.RoleHeading).Level(2).FontSize(settingsGroupFont).FontWeight(theme.FontWeightStrong).LineHeight(theme.LineNormal)
				preferenceRows(c, "reading-card", func() {
					p.preferenceChoice(c, "size", "聊天字号", "Body size", &v.size, sizes, disabled, edited)
					p.preferenceChoice(c, "reading", "阅读间距", "Reading spacing", &v.spacing, options.ReadingSpacings, disabled, edited)
					p.preferenceChoiceWithLabels(c, "width", "对话宽度", "Conversation width", &v.width, options.ReadingWidths, preferenceReadingWidthLabel, disabled, edited)
				})
				p.buildPreferenceReadingPreview(c)
			})
		})
	})
	p.buildPreferenceActions(c, disabled)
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
	_, height := c.Size()
	padY, padX, gap := float32(10), float32(16), float32(theme.Space1)
	if height < 760 {
		padY, padX, gap = 8, 12, 4
	}
	pal := v.previewPalette()
	ui.Column(c.Key("reading-preview")).Label("Reading preview").FillWidth().Padding(padY, padX).Gap(gap).
		Margin(theme.Space1, 0, 0, 0).Radius(10).Background(theme.UI(pal.Surface)).Children(func() {
		ui.Text(c, "聊天预览").FontSize(theme.FontSizeCaption).LineHeight(theme.LineNormal).TextColor(theme.UI(pal.Secondary))
		ui.Column(c).FillWidth().Gap(paragraph).Children(func() {
			ui.Text(c, "我会先看项目结构，把值得关注的文件列出来。").TextColor(theme.UI(pal.Text)).FontSize(float32(size) * scale).LineHeight(lineHeight).Wrap()
			if height >= 760 {
				ui.Text(c, "确认范围后，再逐项检查。").TextColor(theme.UI(pal.Text)).FontSize(float32(size) * scale).LineHeight(lineHeight).Wrap()
			}
		})
	})
}

func (p *NativePage) buildPreferenceActions(c *ui.Context, disabled bool) {
	v := &p.preferences
	t := c.Theme()
	dirty := v.dirty()
	problem := v.problem
	if problem == "" && !v.saving && !v.loading && p.api().Preferences() != nil && v.base.Revision != 0 && v.base.Revision != p.api().Preferences().Snapshot().Revision && dirty {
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
	ui.Row(c.Key("preferences-actions")).Label("Preference actions").FillWidth().Gap(theme.Space2).AlignItems(ui.Center).
		Padding(theme.Space3, theme.Space3, theme.Space1, 0).Children(func() {
		workspaceControlButton(c, "preference-defaults", "恢复默认", "ghost", disabled || v.matches(hub.DefaultPreferences())).Label("Restore default preferences").
			Tooltip("恢复通用设置的默认值，保存后生效").OnClick(v.restoreDefaults)
		if status == "" {
			ui.Spacer(c)
		} else {
			ui.Text(c, status).Role(ui.RoleStatus).Grow(1).MinWidth(0).
				FontSize(workspaceFontCaption).LineHeight(theme.LineNormal).TextColor(color).Wrap()
		}
		ui.Row(c).Shrink(0).Gap(theme.Space2).Children(func() {
			busy := v.loading || v.saving
			switch {
			case v.readFailed || problem != "":
				workspaceControlButton(c, "preference-reload", "重新加载", "secondary", busy).Label("Reload preferences").
					Tooltip("放弃本页更改，重新读取已保存的偏好").OnClick(p.reloadPreferences)
			case dirty:
				workspaceControlButton(c, "preference-reload", "放弃更改", "ghost", busy).Label("Reload preferences").
					Tooltip("重新载入已保存的偏好").OnClick(p.reloadPreferences)
			default:
				kit.IconButton(c, icon.Refresh, "重新加载", kit.IconButtonProps{Key: "preference-reload", Disabled: busy, OnClick: p.reloadPreferences}).Label("Reload preferences")
			}
			p.workspaceControlAction(c, "preference-save", "保存偏好", "", "primary", v.saving, p.savePreferences, disabled || v.readFailed || !dirty).
				Label("Save preferences").KeyShortcuts(ui.Cmd, ui.KeyS)
		})
	})
}

func (p *NativePage) observePreferences() {
	if p.api().Preferences() == nil {
		return
	}
	p.observeWorkspaceLayoutPreferences()
	if !p.preferences.loading && !p.preferences.saving && (p.preferences.base.Revision == 0 || !p.preferences.dirty()) {
		p.preferences.accept(p.api().Preferences().Snapshot())
	}
}

func (p *NativePage) applyPreferences(c *ui.Context) {
	p.preferences.systemDark = c.Theme().Dark
	value := p.displayPreferences(false)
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
	if p.api().Operations != nil && p.api().Preferences() != nil {
		return p.api().Preferences().Snapshot()
	}
	return hub.DefaultPreferences()
}
