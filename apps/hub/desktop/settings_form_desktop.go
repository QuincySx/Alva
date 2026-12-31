//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type settingsEnvRow struct {
	name, value  string
	kept, reveal bool
}

// settingsEditor holds the text drafts of one form: a single-section page or
// the one list item being edited. Pointers keep control bindings stable.
type settingsEditor struct {
	media     hub.MediaFallback
	secondary bool
	kind      string
	index     int
	text      map[string]*string
	flags     map[string]*bool
	lists     map[string]*[]string
	envs      map[string]*[]settingsEnvRow
}

func newSettingsEditor(kind string, index int) *settingsEditor {
	return &settingsEditor{kind: kind, index: index, text: map[string]*string{}, flags: map[string]*bool{}, lists: map[string]*[]string{}, envs: map[string]*[]settingsEnvRow{}}
}

func (e *settingsEditor) str(key string) *string {
	if e.text[key] == nil {
		e.text[key] = new(string)
	}
	return e.text[key]
}

func (e *settingsEditor) flag(key string) *bool {
	if e.flags[key] == nil {
		e.flags[key] = new(bool)
	}
	return e.flags[key]
}

func (e *settingsEditor) list(key string) *[]string {
	if e.lists[key] == nil {
		e.lists[key] = &[]string{}
	}
	return e.lists[key]
}

func (e *settingsEditor) env(key string) *[]settingsEnvRow {
	if e.envs[key] == nil {
		e.envs[key] = &[]settingsEnvRow{}
	}
	return e.envs[key]
}

func (e *settingsEditor) setNumber(key string, value int) {
	if value == 0 {
		*e.str(key) = ""
		return
	}
	*e.str(key) = strconv.Itoa(value)
}

// number parses an optional non-negative integer; empty means 0 (default).
func (e *settingsEditor) number(key, field string, problems *product.FieldErrors) int {
	raw := strings.TrimSpace(*e.str(key))
	if raw == "" {
		return 0
	}
	n, err := strconv.Atoi(raw)
	if err != nil || n < 0 {
		*problems = append(*problems, product.FieldError{Field: field, Message: "请输入非负整数（毫秒），留空使用默认值。"})
		return 0
	}
	return n
}

func (e *settingsEditor) setEnv(key string, values map[string]string) {
	rows := e.env(key)
	*rows = nil
	for _, name := range sortedKeys(values) {
		value := values[name]
		row := settingsEnvRow{name: name}
		if value == product.SecretKept {
			row.kept = true
		} else {
			row.value = value
		}
		*rows = append(*rows, row)
	}
}

// environment rebuilds a map; a kept row left empty keeps its saved value.
func (e *settingsEditor) environment(key, field string, problems *product.FieldErrors) map[string]string {
	rows := *e.env(key)
	if len(rows) == 0 {
		return nil
	}
	result := make(map[string]string, len(rows))
	for _, row := range rows {
		name := strings.TrimSpace(row.name)
		if name == "" && row.value == "" && !row.kept {
			continue
		}
		if name == "" {
			*problems = append(*problems, product.FieldError{Field: field, Message: "名称不能为空。"})
			continue
		}
		if _, exists := result[name]; exists {
			*problems = append(*problems, product.FieldError{Field: field, Message: "“" + name + "”重复。"})
			continue
		}
		value := row.value
		if row.kept && value == "" {
			value = product.SecretKept
		}
		result[name] = value
	}
	return result
}

func (e *settingsEditor) setList(key string, values []string) {
	*e.list(key) = append([]string(nil), values...)
}

func (e *settingsEditor) values(key string) []string {
	var result []string
	for _, value := range *e.list(key) {
		if strings.TrimSpace(value) != "" {
			result = append(result, value)
		}
	}
	return result
}

func sortedKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	for i := 1; i < len(keys); i++ {
		for j := i; j > 0 && keys[j] < keys[j-1]; j-- {
			keys[j], keys[j-1] = keys[j-1], keys[j]
		}
	}
	return keys
}

type settingsConfirm struct {
	key, message, action string
	open, danger         bool
	run                  func()
}

type settingsFormState struct {
	pane, session  string
	generation     uint64
	sessionOnly    bool
	scope          product.SettingsScope
	view           product.SettingsView
	loaded         bool
	loading        bool
	saving         bool
	epoch          uint64
	problem        string
	notice         string
	errors         product.FieldErrors
	editor         *settingsEditor
	listScroll     ui.ScrollState
	confirm        *settingsConfirm
	busyItem       string
	mcp            settingsMCPState
	resetEditorFor func(*NativePage)
}

// settingsFormScope edits application settings unless the user explicitly
// chose this task's own override. The selected task is the approval context.
// The security page only edits application settings.
func (p *NativePage) settingsFormScope() product.SettingsScope {
	if p.selected != "" && p.settingsForm.sessionOnly && p.pane != "settings-security" {
		return product.SettingsScope{SessionID: p.selected}
	}
	return product.SettingsScope{App: true, SessionID: p.selected}
}

// ensureSettingsForm (re)loads the form when its pane, task, generation or
// scope changed. A different owner's draft is never carried over.
func (p *NativePage) ensureSettingsForm(init func(*NativePage)) {
	f := &p.settingsForm
	scope := p.settingsFormScope()
	if f.pane == p.pane && f.session == p.selected && f.generation == p.generation && f.scope == scope && (f.loaded || f.loading || f.problem != "") {
		return
	}
	sessionOnly := f.sessionOnly && p.selected != "" && f.session == p.selected
	if f.mcp.cancel != nil {
		f.mcp.cancel() // Leaving the form ends a pending browser authorization.
	}
	*f = settingsFormState{pane: p.pane, session: p.selected, generation: p.generation, sessionOnly: sessionOnly, scope: scope, epoch: f.epoch + 1, resetEditorFor: init}
	p.loadSettingsForm()
}

func (p *NativePage) loadSettingsForm() {
	f := &p.settingsForm
	if p.api().Settings() == nil {
		f.problem = "当前程序没有提供设置服务。"
		return
	}
	f.loading = true
	epoch, pane, session, generation, scope := f.epoch, f.pane, f.session, f.generation, f.scope
	go func() {
		view, err := p.api().Settings().Load(p.ctx, scope)
		p.dispatch(func() {
			if f.epoch != epoch || p.pane != pane || p.selected != session || p.generation != generation {
				return
			}
			f.loading = false
			if err != nil {
				// A task whose override was removed elsewhere falls back to application scope.
				if !scope.App && f.sessionOnly {
					f.sessionOnly = false
				}
				f.problem = err.Error()
				return
			}
			p.acceptSettingsView(view)
		})
	}()
}

func (p *NativePage) acceptSettingsView(view product.SettingsView) {
	f := &p.settingsForm
	f.view, f.loaded = view, true
	if view.App {
		p.modes.pluginsMCP = view.Capabilities.MCP
		p.modes.pluginsAEP = view.Capabilities.AEP
		p.modes.pluginsLoaded = true
	}
	p.acceptPermissionDefault(view.DefaultPermission) // Every read carries the committed default.
	f.scope = product.SettingsScope{App: view.App, SessionID: view.SessionID}
	f.sessionOnly = view.SessionID != "" && !view.App
	if f.resetEditorFor != nil {
		f.resetEditorFor(p)
	}
}

// runSettings performs one service call. The result is published only to the
// same pane, task, generation and form epoch that issued it.
func (p *NativePage) runSettings(notice string, keepEditor bool, action func(context.Context, product.SettingsScope) (product.SettingsView, error)) {
	f := &p.settingsForm
	if f.saving || f.loading || p.api().Settings() == nil {
		return
	}
	f.saving, f.problem, f.notice, f.errors, f.confirm = true, "", "", nil, nil
	f.epoch++
	epoch, pane, session, generation, scope := f.epoch, f.pane, f.session, f.generation, f.scope
	p.paneBusy = true
	go func() {
		view, err := action(p.ctx, scope)
		p.dispatch(func() {
			p.paneBusy = false
			if f.epoch == epoch {
				f.saving, f.busyItem = false, ""
			}
			if f.epoch != epoch || p.pane != pane || p.selected != session || p.generation != generation {
				if f.epoch == epoch && err == nil {
					f.loaded = false // Force fresh reload if user returns to this pane.
				}
				return
			}
			var problems product.FieldErrors
			switch {
			case errors.As(err, &problems):
				f.showFieldErrors(problems)
				return
			case err != nil:
				f.problem = err.Error()
				return
			}
			secondaryOpen := f.editor != nil && f.editor.secondary
			editor := f.editor
			p.acceptSettingsView(view)
			if keepEditor {
				if f.resetEditorFor != nil && f.editor != nil {
					f.editor.secondary = secondaryOpen
				} else {
					f.editor = editor
				}
			}
			f.notice = notice
		})
	}()
}

func (p *NativePage) saveSettingsSection(section string, desired hub.Capabilities, keepEditor bool) {
	expected := p.settingsForm.view.Fingerprints[section]
	p.runSettings("已保存，下一轮生效。", keepEditor, func(ctx context.Context, scope product.SettingsScope) (product.SettingsView, error) {
		return p.api().Settings().Save(ctx, scope, section, expected, desired)
	})
}

// toggleSettingsItem changes one switch. Enabling a host item asks first:
// in application scope it also approves the selected task's workspace.
func (p *NativePage) toggleSettingsItem(kind, item, label string, enabled bool) {
	f := &p.settingsForm
	current, _ := f.view.Item(kind, item)
	run := func() {
		f.busyItem = kind + "\x00" + item
		p.runSettings("", true, func(ctx context.Context, scope product.SettingsScope) (product.SettingsView, error) {
			return p.api().Settings().SetEnabled(ctx, scope, kind, item, enabled)
		})
	}
	if !enabled || !current.Host {
		run()
		return
	}
	message := "启用后，" + label + " 会以你的权限访问本机或网络。"
	switch {
	case !f.view.App:
		message += "确认只对这个任务启用当前配置。"
	case f.view.Workspace != "":
		message += "确认在工作区 " + f.view.Workspace + " 中允许它运行；其他工作区第一次使用时仍要单独批准。"
	default:
		message += "现在没有选择任务，它会在每个工作区第一次使用前请求批准。"
	}
	f.confirm = &settingsConfirm{open: true, key: "enable-" + kind + "-" + item, message: message, action: "确认启用", run: run}
}

func (p *NativePage) approveSettingsItem(kind, item, label string, approve bool) {
	f := &p.settingsForm
	run := func() {
		f.busyItem = kind + "\x00" + item
		session := f.view.SessionID
		p.runSettings("", true, func(ctx context.Context, _ product.SettingsScope) (product.SettingsView, error) {
			return p.api().Settings().Approve(ctx, session, kind, item, approve)
		})
	}
	if !approve {
		run()
		return
	}
	f.confirm = &settingsConfirm{open: true, key: "approve-" + kind + "-" + item, message: "允许 " + label + " 在工作区 " + f.view.Workspace + " 中运行当前配置？配置改变后需要重新批准。", action: "批准", run: run}
}

func (p *NativePage) resetSettingsSection(section, description string) {
	f := &p.settingsForm
	f.confirm = &settingsConfirm{open: true, key: "reset-" + section, message: description, action: "恢复默认", danger: true, run: func() {
		p.runSettings("已恢复默认。", false, func(ctx context.Context, scope product.SettingsScope) (product.SettingsView, error) {
			return p.api().Settings().Reset(ctx, scope, section)
		})
	}}
}

func (p *NativePage) setSettingsOverride(override bool) {
	f := &p.settingsForm
	session := f.view.SessionID
	message := "为这个任务单独保存一份插件与工具设置？会复制它现在实际会用到的配置；之后修改应用设置不再影响它。"
	action := "仅本会话"
	if !override {
		message, action = "让这个任务改回使用应用设置？它自己的那份设置会被丢弃。", "改回应用设置"
	}
	f.confirm = &settingsConfirm{open: true, key: "override", message: message, action: action, danger: !override, run: func() {
		p.runSettings("", false, func(ctx context.Context, _ product.SettingsScope) (product.SettingsView, error) {
			return p.api().Settings().SetOverride(ctx, session, override)
		})
	}}
}

// buildSettingsScope shows what is being edited and, for the selected task,
// whether it uses application settings or its own override.
func (p *NativePage) buildSettingsScope(c *ui.Context) {
	f := &p.settingsForm
	v := f.view
	if !f.loaded {
		return
	}
	ui.Row(c.Key("settings-scope-bar")).Label("Settings scope").FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
		title := "应用设置"
		help := "新任务和沿用应用设置的会话从下一轮开始使用此配置。访问本机或网络的能力需按工作区批准。"
		if !v.App {
			title = "仅本会话"
			help = "「" + v.SessionTitle + "」从下一轮开始使用此配置。"
		} else if v.Override {
			help = "当前任务「" + v.SessionTitle + "」有单独的配置。"
		}
		running := v.SessionID != "" && !v.Idle
		if running {
			help += "本轮使用启动时的配置。"
		}
		kit.Text(c, title, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Strong: !v.App, Key: "scope-title"}).MinWidth(0)
		kit.Help(c, title, help)
		if v.SessionTitle != "" {
			kit.Text(c, v.SessionTitle, kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, SingleLine: true, Key: "scope-task"}).MinWidth(0)
		}
		if running {
			kit.Text(c, "运行中", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneWarning, Key: "scope-running"}).Role(ui.RoleStatus)
		}
		if n := v.PendingApprovals(); v.App && !v.Override && v.SessionID != "" && n > 0 {
			kit.Text(c, strconv.Itoa(n)+" 项待批准", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneWarning, Key: "scope-pending"}).Role(ui.RoleStatus)
		}
		ui.Spacer(c).Grow(1)
		busy := f.saving || f.loading
		switch {
		case v.SessionID == "":
		case !v.App:
			workspaceControlButton(c, "settings-scope-app", "编辑应用设置", "ghost", busy).Label("Edit application settings").OnClick(func() { f.sessionOnly = false })
			workspaceControlButton(c, "settings-scope-revert", "改回应用设置", "secondary", busy || !v.Idle).Label("Return task to application settings").OnClick(func() { p.setSettingsOverride(false) })
		case v.Override:
			workspaceControlButton(c, "settings-scope-session", "编辑本会话设置", "secondary", busy).Label("Edit this task's own settings").OnClick(func() { f.sessionOnly = true })
		default:
			workspaceControlButton(c, "settings-scope-override", "仅本会话…", "ghost", busy || !v.Idle).Label("Use session-only settings for this task").OnClick(func() { p.setSettingsOverride(true) })
		}
	})
}

// buildSettingsStatus renders the confirmation, problem and save notice rows.
func (p *NativePage) buildSettingsStatus(c *ui.Context) {
	f := &p.settingsForm
	t := c.Theme()
	if f.loading && !f.loaded {
		ui.Text(c, "正在读取设置…").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(t.TextMuted)
	}
	if f.confirm != nil {
		confirm := f.confirm
		if !confirm.open {
			f.confirm = nil
		} else {
			props := kit.DialogProps{Label: "Settings confirmation"}
			props.Header = func() { kit.DialogHeader(c, confirm.action, "", nil) }
			props.Footer = func() {
				kind := kit.Primary
				if confirm.danger {
					kind = kit.Danger
				}
				kit.DialogFooter(c, func() {
					kit.Button(c, "取消", kit.ButtonProps{Key: "settings-confirm-cancel", OnClick: func() { confirm.open = false }}).Label("Cancel confirmation").AutoFocus()
					kit.Button(c, confirm.action, kit.ButtonProps{Key: "settings-confirm-run", Kind: kind, Disabled: f.saving, OnClick: func() {
						confirm.open = false
						confirm.run()
					}}).Label("Confirm " + confirm.key)
				})
			}
			kit.Dialog(c.Key("settings-confirm"), &confirm.open, props, func() {
				kit.Text(c, confirm.message, kit.TextProps{Tone: kit.ToneSecondary})
			})
		}
	}
	if f.problem != "" {
		kit.Text(c, f.problem, kit.TextProps{Tone: kit.ToneDanger, Key: "settings-problem"}).Role(ui.RoleStatus)
		if !f.loaded && p.api().Settings() != nil && p.pane != "settings-security" {
			workspaceControlButton(c, "settings-retry", "重试", "secondary", f.loading).Label("Retry reading settings").AlignSelf(ui.Start).OnClick(p.reloadSettingsForm)
		}
	}
	if len(f.errors) > 0 {
		ui.Text(c, "请先修正标红的字段。").Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(t.Danger)
		for _, problem := range f.errors {
			if !strings.Contains(problem.Field, ".") {
				ui.Text(c, problem.Message).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(t.Danger).Wrap()
			}
		}
	}
	if f.notice != "" {
		kit.Text(c, f.notice, kit.TextProps{Tone: kit.ToneSuccess, Key: "settings-receipt"}).Role(ui.RoleStatus)
	}
}

func settingsPageTitle(c *ui.Context, title, description string) {
	ui.Row(c.Key("settings-title")).MinWidth(0).AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
		kit.Text(c, title, kit.TextProps{Role: kit.RoleHeading, Strong: true, Key: "title"}).Role(ui.RoleHeading).Level(1).MinWidth(0)
		kit.Help(c, title, description)
	})
}

// The application scope fits alongside the title. A task needs a separate
// line for its name, overrides and pending approvals.
func (p *NativePage) settingsScopedTitle(c *ui.Context, title, description string) {
	if p.settingsForm.view.SessionID != "" {
		settingsPageTitle(c, title, description)
		p.buildSettingsScope(c)
		return
	}
	ui.Row(c.Key("settings-scoped-header")).FillWidth().Gap(theme.Space3).AlignItems(ui.Center).Children(func() {
		ui.Column(c).Grow(1).MinWidth(0).Children(func() { settingsPageTitle(c, title, description) })
		ui.Column(c).Shrink(0).Children(func() { p.buildSettingsScope(c) })
	})
}

const settingsGroupFont = 16

func settingsGroup(c *ui.Context, key, title, description string, children func()) {
	ui.Column(c.Key(key)).Label(title).FillWidth().MinWidth(0).Gap(theme.Space2).Children(func() {
		ui.Row(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			kit.Text(c, title, kit.TextProps{Role: kit.RoleSubtitle, Strong: true, Key: "title"}).Role(ui.RoleHeading).Level(2).FontSize(settingsGroupFont).MinWidth(0)
			kit.Help(c, title, description)
		})
		children()
	})
}

func settingsEditorTitle(name string, index int) string {
	action := "添加"
	if index >= 0 {
		action = "编辑"
	}
	return action + " " + name
}

// settingsEditorLayout keeps the save and cancel actions reachable while
// arguments and environment rows grow inside the editor.
func settingsEditorLayout(c *ui.Context, key, label string, fields, actions func()) {
	settingsScroll(c, key, label).Children(fields)
	ui.Row(c.Key(key + "-actions")).FillWidth().PaddingEnd(theme.Space3).Gap(theme.Space2).Justify(ui.End).Wrap().Children(actions)
}

func settingsScroll(c *ui.Context, key, label string) ui.Element {
	// MyGo draws an overlay scrollbar inside the scroll bounds.
	return ui.Scroll(c.Key(key)).Label(label).Grow(1).FillWidth().MinHeight(0).PaddingEnd(theme.Space3)
}

// Keep related fields side by side only when both have room for their values.
func settingsFieldPair(c *ui.Context, key string, first, second func()) {
	width, _ := c.Size()
	if width < 780 {
		first()
		second()
		return
	}
	ui.Row(c.Key(key)).FillWidth().Gap(theme.Space4).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("first")).Width(0).Grow(1).MinWidth(0).Children(first)
		ui.Column(c.Key("second")).Width(0).Grow(1).MinWidth(0).Children(second)
	})
}

func settingsFieldLabel(c *ui.Context, label string) ui.Element {
	return ui.Text(c, label).FontSize(workspaceFontBody).FontWeight(500).LineHeight(theme.LineNormal)
}

// Keep invalid values reachable even if the user collapsed the fields before saving.
func (f *settingsFormState) showFieldErrors(problems product.FieldErrors) {
	f.errors, f.notice = problems, ""
	if f.editor != nil {
		f.editor.secondary = true
	}
}

// Secondary options keep the draft in the editor, even while collapsed.
func (p *NativePage) settingsDisclosure(c *ui.Context, key, title string, fields func()) {
	f := &p.settingsForm
	open := &f.editor.secondary
	glyph := "chevron-right"
	if *open {
		glyph = "chevron-down"
	}
	workspaceControlIconButton(c, key+"-disclosure", title, glyph, "ghost", f.saving).Label("Show "+key+" settings").Padding(0, 6).Expanded(*open).AlignSelf(ui.Start).OnClick(func() { *open = !*open })
	if *open {
		ui.Column(c.Key(key + "-fields")).FillWidth().Gap(theme.Space3).Children(fields)
	}
}

// settingsSwitchRow is a SettingRow with a switch bound to one capability item.
func (p *NativePage) settingsSwitchRow(c *ui.Context, kind, item, title, description string) {
	p.settingsSwitchRowWithSubtitle(c, kind, item, title, "", description)
}

func (p *NativePage) settingsSwitchRowWithSubtitle(c *ui.Context, kind, item, title, subtitle, description string) {
	p.settingsSwitchRowWithActions(c, kind, item, title, subtitle, description, nil)
}

func (p *NativePage) settingsSwitchRowWithActions(c *ui.Context, kind, item, title, subtitle, description string, actions func()) {
	f := &p.settingsForm
	state, ok := f.view.Item(kind, item)
	enabled := state.Enabled
	tip := title
	if strings.TrimSpace(description) != "" {
		tip = description
	}
	kit.SettingRow(c, kit.SettingRowProps{Title: title, Subtitle: subtitle, Key: "switch-" + kind + "-" + item}, func() {
		ui.Row(c.Key("switch-control")).Gap(theme.Space2).AlignItems(ui.Center).Shrink(0).Children(func() {
			if actions != nil {
				actions()
			}
			value := enabled
			label := "Toggle " + kind
			if item != "" {
				label += " " + item
			}
			if f.saving && f.busyItem == kind+"\x00"+item {
				p.workspaceLoadingIcon(c, workspaceIconSmall, c.Theme().TextMuted)
			}
			workspaceControlSwitch(c, "toggle-"+kind+"-"+item, &value, !ok || f.saving || f.loading || !f.view.Idle && !f.view.App).
				Label(label).Description(tip).Tooltip(tip).OnChange(func() { p.toggleSettingsItem(kind, item, title, value) })
		})
	})
	p.settingsApprovalLine(c, state, title)
}

// settingsApprovalLine explains whether an enabled host item runs for the
// selected task and offers the explicit per-workspace approval.
func (p *NativePage) settingsApprovalLine(c *ui.Context, state product.SettingsItem, label string) {
	f := &p.settingsForm
	t := c.Theme()
	if !state.Host || !state.Enabled || !f.view.App || f.view.SessionID == "" || f.view.Override {
		return
	}
	ui.Row(c.Key("workspace-approval-" + state.Kind + "-" + state.Item)).FillWidth().Gap(theme.Space2).AlignItems(ui.Center).Wrap().Children(func() {
		if state.Approved {
			ui.Text(c, "工作区已批准").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Success)
			workspaceControlButton(c, "unapprove-"+state.Kind+"-"+state.Item, "撤销批准", "ghost", f.saving).Label("Withdraw workspace approval " + state.Kind + " " + state.Item).
				OnClick(func() { p.approveSettingsItem(state.Kind, state.Item, label, false) })
			return
		}
		ui.Text(c, "工作区待批准").Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(t.Warning)
		workspaceControlButton(c, "approve-"+state.Kind+"-"+state.Item, "在此工作区批准", "secondary", f.saving).Label("Approve in workspace " + state.Kind + " " + state.Item).
			OnClick(func() { p.approveSettingsItem(state.Kind, state.Item, label, true) })
	})
}

func (p *NativePage) settingsFieldError(c *ui.Context, field string) {
	if message := p.settingsForm.errors.For(field); message != "" {
		ui.Text(c, message).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Danger).Wrap()
	}
}

func (p *NativePage) markSettingsField(c *ui.Context, input ui.Element, field string) {
	if message := p.settingsForm.errors.For(field); message != "" {
		input.Invalid(true).Description(message)
		workspaceControlInputBorder(input, c.Theme(), c.Theme().Danger)
	}
}

// settingsTextField is a labelled input with its field error underneath.
func (p *NativePage) settingsTextField(c *ui.Context, key, label, field, placeholder string, value *string) {
	ui.Column(c.Key("field-" + key)).FillWidth().Gap(6).Children(func() {
		settingsFieldLabel(c, label)
		input := workspaceControlInput(c, key, value).Label(label + "输入").FillWidth().Disabled(p.settingsForm.saving)
		if placeholder != "" {
			input.Placeholder(placeholder)
		}
		p.markSettingsField(c, input, field)
		p.settingsFieldError(c, field)
	})
}

// settingsPathField adds an explicit file/folder chooser; choosing never runs anything.
func (p *NativePage) settingsPathField(c *ui.Context, key, label, field, placeholder string, value *string, directory bool) {
	ui.Column(c.Key("field-" + key)).FillWidth().Gap(6).Children(func() {
		settingsFieldLabel(c, label)
		ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			input := workspaceControlInput(c, key, value).Label(label + "输入").Grow(1).MinWidth(0).Disabled(p.settingsForm.saving)
			if placeholder != "" {
				input.Placeholder(placeholder)
			}
			p.markSettingsField(c, input, field)
			workspaceControlButton(c, key+"-choose", "选择…", "secondary", p.window == nil || p.settingsForm.saving).Label("Choose " + label).
				OnClick(func() { p.chooseSettingsPath(value, label, directory) })
		})
		p.settingsFieldError(c, field)
	})
}

func (p *NativePage) settingsCheckRow(c *ui.Context, key, label string, value *bool) {
	ui.Row(c.Key("check-" + key)).FillWidth().AlignItems(ui.Center).Gap(12).Children(func() {
		ui.Text(c, label).FontSize(workspaceFontBody).LineHeight(1.5).Grow(1).MinWidth(0)
		workspaceControlSwitch(c, key, value, p.settingsForm.saving).Label(label)
	})
}

// settingsListField edits an ordered list of plain strings (arguments, origins).
func (p *NativePage) settingsListField(c *ui.Context, key, label, field, placeholder string, values *[]string) {
	ui.Column(c.Key("list-" + key)).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			settingsFieldLabel(c, label)
			ui.Spacer(c).Grow(1)
			workspaceControlIconButton(c, key+"-add", "添加", "plus", "ghost", p.settingsForm.saving || len(*values) >= 128).Label("Add " + label).
				OnClick(func() { *values = append(*values, "") })
		})
		for i := range *values {
			index := i
			ui.Row(c.Key(key + "-row-" + strconv.Itoa(index))).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				input := workspaceControlInput(c, key+"-"+strconv.Itoa(index), &(*values)[index]).Label(label + " " + strconv.Itoa(index+1)).Grow(1).MinWidth(0).Disabled(p.settingsForm.saving)
				if placeholder != "" {
					input.Placeholder(placeholder)
				}
				p.markSettingsField(c, input, field)
				workspaceControlIconButton(c, key+"-remove-"+strconv.Itoa(index), "", "trash-2", "ghost", p.settingsForm.saving).Label("Remove " + label + " " + strconv.Itoa(index+1)).
					OnClick(func() { *values = append((*values)[:index:index], (*values)[index+1:]...) })
			})
		}
		p.settingsFieldError(c, field)
	})
}

// settingsEnvField edits names and write-only values. A saved value is never
// shown; leaving its box empty keeps it, typing replaces it.
func (p *NativePage) settingsEnvField(c *ui.Context, key, label, field, namePlaceholder string, rows *[]settingsEnvRow) {
	ui.Column(c.Key("env-" + key)).FillWidth().Gap(4).Children(func() {
		ui.Row(c.Key("heading")).FillWidth().AlignItems(ui.Center).Gap(theme.Space2).Children(func() {
			settingsFieldLabel(c, label)
			ui.Spacer(c).Grow(1)
			workspaceControlIconButton(c, key+"-add", "添加", "plus", "ghost", p.settingsForm.saving || len(*rows) >= 64).Label("Add " + label).
				OnClick(func() { *rows = append(*rows, settingsEnvRow{}) })
		})
		for i := range *rows {
			index := i
			row := &(*rows)[index]
			ui.Row(c.Key(key + "-row-" + strconv.Itoa(index))).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
				name := workspaceControlInput(c, key+"-name-"+strconv.Itoa(index), &row.name).Label(label + " name " + strconv.Itoa(index+1)).
					Placeholder(namePlaceholder).Grow(1).MinWidth(0).MaxWidth(200).Disabled(p.settingsForm.saving)
				value := workspaceControlInput(c, key+"-value-"+strconv.Itoa(index), &row.value).Label(label + " value " + strconv.Itoa(index+1)).Grow(1).MinWidth(0).Disabled(p.settingsForm.saving)
				p.markSettingsField(c, name, field)
				p.markSettingsField(c, value, field)
				if !row.reveal {
					value.Password()
				}
				if row.kept {
					value.Placeholder("已保存（不显示），留空保持不变")
				} else {
					value.Placeholder("值")
				}
				workspaceControlIconButton(c, key+"-reveal-"+strconv.Itoa(index), "", "eye", "ghost").Label("Toggle value visibility " + strconv.Itoa(index+1)).
					Tooltip("只显示本窗口刚输入的内容").OnClick(func() { row.reveal = !row.reveal })
				workspaceControlIconButton(c, key+"-remove-"+strconv.Itoa(index), "", "trash-2", "ghost", p.settingsForm.saving).Label("Remove " + label + " " + strconv.Itoa(index+1)).
					OnClick(func() { *rows = append((*rows)[:index:index], (*rows)[index+1:]...) })
			})
		}
		p.settingsFieldError(c, field)
	})
}

// settingsSaveBar is the shared Save / Reset row of a configuration form.
func (p *NativePage) settingsSaveBar(c *ui.Context, key string, save func(), reset func()) {
	f := &p.settingsForm
	kit.Divider(c, false)
	ui.Row(c.Key(key)).FillWidth().PaddingEnd(theme.Space3).Gap(theme.Space2).Justify(ui.End).AlignItems(ui.Center).Wrap().Children(func() {
		if reset != nil {
			workspaceControlButton(c, key+"-reset", "恢复默认", "ghost", f.saving || !f.loaded).Label("Reset " + key + " to defaults").OnClick(reset)
			ui.Spacer(c).Grow(1)
		}
		workspaceControlButton(c, key+"-reload", "重新载入", "secondary", f.saving || f.loading).Label("Reload " + key).OnClick(p.reloadSettingsForm)
		p.workspaceControlAction(c, key+"-save", "保存", "", "primary", f.saving, save, !f.loaded || f.loading).Label("Save " + key)
	})
}

func (p *NativePage) reloadSettingsForm() {
	f := &p.settingsForm
	f.loaded, f.problem, f.errors, f.notice, f.confirm = false, "", nil, "", nil
	f.epoch++
	p.loadSettingsForm()
}

// sessionReady reports whether a task-bound page may act now.
func (p *NativePage) settingsNeedsTask(c *ui.Context, purpose string) bool {
	if p.selected != "" && p.workspaceNavigationDetailReady() {
		return false
	}
	ui.Row(c).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
		ui.Text(c, "尚未选择任务").Role(ui.RoleStatus).FontSize(workspaceFontBody).TextColor(c.Theme().TextMuted).Grow(1).MinWidth(0)
		workspaceControlButton(c, "settings-choose-session", "选择任务", "secondary", p.busy || p.paneBusy).Label("Choose settings session").Tooltip(purpose).
			OnClick(func() { p.openWorkspaceSessionChooser(p.workspaceSettingsCategory()) })
	})
	return true
}
