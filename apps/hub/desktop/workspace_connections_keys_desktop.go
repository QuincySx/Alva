//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

// connectionKeyRow is one entry of the editable key list. saved>=0 is the index
// of an already saved key (its text never leaves storage; value, when set,
// replaces it); saved<0 is a new backup key typed in value.
type connectionKeyRow struct {
	saved  int
	value  string
	reveal bool
	// replacing shows the inline replacement input of a saved row.
	replacing bool
}

// ensureKeyRows seeds the editable list from the edited connection's key
// hints once per draft identity, so a draft whose ID was adopted by creation
// recovery still edits the keys that creation saved.
func (p *NativePage) ensureKeyRows() {
	v := &p.connections
	if v.draft.ID == "" || v.keyRowsID == v.draft.ID {
		return
	}
	entry, ok := p.editingConnection()
	if !ok {
		return
	}
	p.seedKeyRows(entry)
}

func savedConnectionKeyCount(entry hub.ModelConnection) int {
	if entry.HasAPIKey && len(entry.KeyHints) == 0 {
		return 1
	}
	return len(entry.KeyHints)
}

func (p *NativePage) seedKeyRows(entry hub.ModelConnection) {
	v := &p.connections
	count := savedConnectionKeyCount(entry)
	v.keyRows = make([]connectionKeyRow, count)
	for i := range v.keyRows {
		v.keyRows[i].saved = i
	}
	v.keySaved, v.keyRowsID = count, entry.ID
}

func (v *modelConnectionsPane) resetKeyRows() {
	v.keyRows, v.keySaved, v.keyRowsID = nil, 0, ""
}

// connectionKeyEdits states the complete new ordered key list from the page
// drafts. The primary input replaces the first saved key (or becomes the first
// key when none is saved). changed is false when the list is exactly the saved
// one, so an untouched list never sends ReplaceKeys.
func (v *modelConnectionsPane) connectionKeyEdits() (edits []hub.ConnectionKeyEdit, changed bool) {
	for _, row := range v.keyRows {
		switch {
		case row.value != "":
			edits = append(edits, hub.ConnectionKeyEdit{Keep: -1, Value: row.value})
		case row.saved >= 0:
			edits = append(edits, hub.ConnectionKeyEdit{Keep: row.saved})
		}
	}
	if v.draft.APIKey != "" {
		primary := hub.ConnectionKeyEdit{Keep: -1, Value: v.draft.APIKey}
		if len(v.keyRows) > 0 && v.keyRows[0].saved >= 0 {
			edits[0] = primary
		} else {
			edits = append([]hub.ConnectionKeyEdit{primary}, edits...)
		}
	}
	changed = len(edits) != v.keySaved
	for i, edit := range edits {
		changed = changed || edit.Keep != i
	}
	return edits, changed
}

func (p *NativePage) addBackupKey() {
	v := &p.connections
	p.ensureKeyRows()
	if p.connectionKeyCount() >= hub.MaxConnectionKeys {
		return
	}
	v.keyRows = append(v.keyRows, connectionKeyRow{saved: -1})
	p.resetConnectionProbe()
}

// Existing keys always precede new backup entries. Deleting the last saved
// row restores the primary input, even before saving the change.
func (v *modelConnectionsPane) hasSavedKeyRow() bool {
	return len(v.keyRows) > 0 && v.keyRows[0].saved >= 0
}

// connectionKeyCount is the number of key slots the draft occupies, including
// still-empty backup rows, so the 8-key limit holds before anything is typed.
func (p *NativePage) connectionKeyCount() int {
	v := &p.connections
	n := len(v.keyRows)
	if !v.hasSavedKeyRow() { // The primary input owns a slot even before typing.
		n++
	}
	return n
}

func (p *NativePage) removeKeyRow(i int) {
	v := &p.connections
	if i < 0 || i >= len(v.keyRows) {
		return
	}
	v.keyRows = append(v.keyRows[:i], v.keyRows[i+1:]...)
	p.resetConnectionProbe()
}

func (p *NativePage) promoteKeyRow(i int) {
	v := &p.connections
	if i <= 0 || i >= len(v.keyRows) {
		return
	}
	row := v.keyRows[i]
	copy(v.keyRows[1:i+1], v.keyRows[0:i])
	v.keyRows[0] = row
	p.resetConnectionProbe()
}

func connectionKeyName(hint string, index int) string {
	if hint == "" {
		return fmt.Sprintf("密钥 %d", index+1)
	}
	return "…" + hint
}

func connectionStatusText(c *ui.Context, text string, ok bool) {
	t := c.Theme()
	color := t.TextMuted
	if ok {
		color = t.Success
	}
	ui.Text(c, text).Role(ui.RoleStatus).Shrink(0).FontSize(workspaceFontCaption).LineHeight(1.5).SingleLine().TextColor(color)
}

// connectionKeyCopy is the single-key field's title, placeholder and hint.
// Official API services always need the vendor's key; only custom and local
// services may run without authentication. Saving stays allowed either way
// (the manager then warns about a keyless preset).
func connectionKeyCopy(source string, custom bool) (title, placeholder, hint string) {
	if preset, ok := connectionPresetFor(source); ok && !custom && !preset.optionalKey {
		return preset.name + " API Key", "粘贴你的 API Key", preset.keyHint
	}
	return "API Key（可选）", "服务不需要认证时留空", ""
}

func (v *modelConnectionsPane) hideConnectionKeys() {
	v.revealAPIKey = false
	for i := range v.keyRows {
		v.keyRows[i].reveal = false
	}
}

// buildConnectionKeys is the 密钥 block of the connection form.
func (p *NativePage) buildConnectionKeys(c *ui.Context, busy, custom bool) {
	v := &p.connections
	t := c.Theme()
	p.ensureKeyRows()
	entry, _ := p.editingConnection()
	saved := v.hasSavedKeyRow()
	title, placeholder, hint := connectionKeyCopy(v.source, custom)
	if saved {
		title, hint = "密钥", ""
	}
	ui.Row(c).FillWidth().Gap(theme.Space1).AlignItems(ui.Center).Children(func() {
		settingsFieldLabel(c, title)
		kit.Help(c, title, hint)
		ui.Spacer(c).Grow(1)
		connectionButton(c, "connection-key-add", "添加备用密钥", "plus", busy || p.connectionKeyCount() >= hub.MaxConnectionKeys).
			Padding(0, 4).Label("Add backup key").Tooltip("请求先走第一个密钥；额度用完或被限流时由下一个接替").OnClick(p.addBackupKey)
	})
	if saved {
		ui.Column(c).Label("Saved keys").FillWidth().Children(func() {
			position := 0
			for i := range v.keyRows {
				row := &v.keyRows[i]
				if row.saved < 0 {
					continue
				}
				hint := ""
				if row.saved < len(entry.KeyHints) {
					hint = entry.KeyHints[row.saved]
				}
				name, at, index := connectionKeyName(hint, row.saved), position, i
				position++
				ui.Column(c.Key(fmt.Sprintf("saved-key-%d", row.saved))).FillWidth().Children(func() {
					ui.Row(c).FillWidth().MinHeight(40).Gap(8).AlignItems(ui.Center).Children(func() {
						ui.Icon(c, workspaceIcon("key-round")).Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).TextColor(t.TextMuted)
						ui.Text(c, name).FontSize(workspaceFontBody).LineHeight(1.5).SingleLine().Grow(1).MinWidth(0)
						if at == 0 {
							connectionStatusText(c, "使用中", true)
						} else {
							connectionStatusText(c, fmt.Sprintf("备用 %d", at), false)
							workspaceIconAction(c, "promote", fmt.Sprintf("Promote key %d to primary", at+1), "arrow-up").
								Tooltip("设为主密钥").Disabled(busy).OnClick(func() { p.promoteKeyRow(index) })
						}
						connectionButton(c, "replace", "替换", "", busy).Label(fmt.Sprintf("Replace key %d", at+1)).AlignSelf(ui.Center).OnClick(func() {
							row.replacing = !row.replacing
							row.reveal = false
							if !row.replacing && row.value != "" {
								row.value = ""
								p.resetConnectionProbe()
							}
						})
						workspaceIconAction(c, "delete", fmt.Sprintf("Delete key %d", at+1), "trash-2").Disabled(busy).OnClick(func() { p.removeKeyRow(index) })
					})
					if row.replacing {
						ui.Row(c).FillWidth().Padding(0, 12, 8).Gap(8).Children(func() {
							workspaceControlPassword(c, "replace-input", &row.value, &row.reveal, busy).
								Label(fmt.Sprintf("Replacement for key %d", at+1)).Placeholder("输入新的密钥").OnChange(p.resetConnectionProbe)
						})
					}
				})
			}
		})
	}
	// Saved keys already have an inline replacement action.
	if !saved {
		key := workspaceControlPasswordAtHeight(c, "connection-key", &v.draft.APIKey, &v.revealAPIKey, busy, 40).
			Label("Edit API Key").Placeholder(placeholder).OnChange(p.resetConnectionProbe)
		if !custom {
			key.Ref(&v.focus)
		}
	}
	number := 0
	for i := range v.keyRows {
		row := &v.keyRows[i]
		if row.saved >= 0 {
			continue
		}
		number++
		index, n := i, number
		ui.Row(c.Key(fmt.Sprintf("backup-key-%d", i))).FillWidth().Gap(8).AlignItems(ui.Center).Children(func() {
			ui.Column(c).Grow(1).MinWidth(0).Children(func() {
				workspaceControlPassword(c, "input", &row.value, &row.reveal, busy).
					Label(fmt.Sprintf("Backup key %d", n)).Placeholder(fmt.Sprintf("备用密钥 %d", n)).OnChange(p.resetConnectionProbe)
			})
			workspaceIconAction(c, "delete", fmt.Sprintf("Delete backup key %d", n), "trash-2").Disabled(busy).OnClick(func() { p.removeKeyRow(index) })
		})
	}
}

func connectionTestTime(at int64) string {
	if at <= 0 {
		return ""
	}
	return time.Unix(at, 0).Local().Format("01-02 15:04")
}

func connectionTestPassedCount(keys []hub.ConnectionKeyTest) (passed int) {
	for _, key := range keys {
		if key.OK {
			passed++
		}
	}
	return passed
}

func (v *modelConnectionsPane) connectionTestDraftChanged(entry hub.ModelConnection) bool {
	_, keysChanged := v.connectionKeyEdits()
	return v.draft.ExpectedRevision != entry.Revision || v.draft.Protocol != entry.Protocol || v.draft.Endpoint != entry.Endpoint ||
		v.draft.CatalogURL != entry.CatalogURL || strings.TrimSpace(v.draft.ProxyURL) != entry.ProxyURL || v.draft.Auth != entry.Auth || v.draft.ReplaceHeaders || keysChanged
}

// connectionKeyTestSummary is the one-line per-key result: "…1111 312 ms · …2222 失败：原因".
func connectionKeyTestSummary(keys []hub.ConnectionKeyTest) string {
	parts := make([]string, len(keys))
	for i, key := range keys {
		parts[i] = connectionKeyName(key.Hint, i)
		if key.OK {
			parts[i] += fmt.Sprintf(" %d ms", key.LatencyMS)
		} else {
			parts[i] += " 失败"
			if key.Problem != "" {
				parts[i] += "：" + key.Problem
			}
		}
	}
	return strings.Join(parts, " · ")
}

// buildConnectionTestBlock shows the draft's latest model-list check, or the
// saved check if it still applies. Per-key details show only redacted hints.
func (p *NativePage) buildConnectionTestBlock(c *ui.Context) {
	v := &p.connections
	t := c.Theme()
	status := connectionCatalogStatus{text: connectionCatalogUnchecked, icon: "clock", color: t.TextMuted}
	var keys []hub.ConnectionKeyTest
	var detail []string
	entry, editing := p.editingConnection()
	switch {
	case v.testState == "loading":
		status.text = "正在检查模型列表…"
	case v.testState == "idle" && v.testProblem != "":
		status.text = v.testProblem
	case v.testHas:
		keys, status = v.testResult.Keys, connectionModelListStatus(t, v.testResult)
	case v.testProblem != "":
		status.text, status.icon, status.color = v.testProblem, "triangle-alert", t.Danger
	case editing && p.api().Connections() != nil:
		if last, revision, ok := p.api().Connections().LastTest(entry.ID); ok {
			switch {
			case revision != entry.Revision:
				status.text, status.icon, status.color = connectionCatalogStale, "triangle-alert", t.Warning
			case v.connectionTestDraftChanged(entry):
				status.text, status.icon, status.color = "连接草稿已修改，请重新检查模型列表", "triangle-alert", t.Warning
			default:
				keys, status = last.Keys, connectionModelListStatus(t, last)
				status.text = "上次检查：" + status.text
			}
		}
	}
	if v.testState == "unavailable" && len(keys) <= 1 {
		status.text, status.icon, status.color, status.when = "此服务未提供可读取的模型列表。", "list", t.TextMuted, ""
	} else if v.testProblem == "model catalog request failed (HTTP 401)" && len(keys) <= 1 {
		status.text, status.color = "认证失败，请检查 API Key（HTTP 401）", t.Danger
		status.when = ""
	} else if v.testProblem == "model catalog request failed (HTTP 403)" && len(keys) <= 1 {
		status.text, status.color = "没有读取模型列表的权限（HTTP 403）", t.Danger
		status.when = ""
	} else if v.testProblem != "" && v.testHas {
		detail = append(detail, v.testProblem)
	}
	if len(keys) > 1 {
		detail = append(detail, connectionKeyTestSummary(keys))
	} else if len(keys) == 1 && keys[0].Problem != "" && v.testProblem == "" {
		detail = append(detail, keys[0].Problem)
	}
	if status.when != "" {
		detail = append(detail, status.when)
	}
	if status.text == connectionCatalogUnchecked {
		return
	}
	ui.Row(c).Label("Connection test result").FillWidth().Gap(theme.Space2).AlignItems(ui.Start).Children(func() {
		ui.Icon(c, workspaceIcon(status.icon)).Size(workspaceIconSmall, workspaceIconSmall).Shrink(0).TextColor(status.color).Margin(3, 0, 0, 0)
		ui.Column(c).Grow(1).MinWidth(0).Gap(2).Children(func() {
			main := ui.Text(c, status.text).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).Wrap()
			main.TextColor(status.color)
			for _, line := range detail {
				ui.Text(c, line).FontSize(workspaceFontBody).LineHeight(theme.LineNormal).TextColor(t.TextMuted).Wrap()
			}
		})
	})
}

// connectionHasTestRecord reports whether a result (current or valid last)
// exists, turning the check action into "重新检查".
func (p *NativePage) connectionHasTestRecord() bool {
	v := &p.connections
	if v.testHas {
		return true
	}
	entry, ok := p.editingConnection()
	if !ok || p.api().Connections() == nil {
		return false
	}
	_, _, found := p.api().Connections().LastTest(entry.ID)
	return found
}

func connectionInitial(name string) string {
	name = strings.TrimSpace(name)
	for _, r := range name {
		return strings.ToUpper(string(r))
	}
	return "?"
}
