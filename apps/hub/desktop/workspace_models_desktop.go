//go:build desktop

package hubdesktop

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/desktop/internal/modelmenu"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

type workspaceModelRow struct {
	explicitExecutor                                                 bool
	key, connection, source, name, model, capabilities, search, icon string
	routes                                                           []hub.Target
	chosen                                                           int
	contextWindow                                                    int
	promptPrice, completionPrice                                     float64
	zdr                                                              bool
	imageCapable                                                     bool
	favorite                                                         bool
	local                                                            bool
	sameModel                                                        bool
	automatic                                                        bool // the Settings "自动" choice, no route of its own
}

// workspaceAutomaticModel names the automatic default-model choice.
const workspaceAutomaticModel = "自动（第一个可用模型）"

type workspaceModelSource struct{ key, name, icon, group string }

type workspaceModelPickerState struct {
	codex                           *workspaceCodexCatalog
	open, filterOpen                bool
	saving                          bool
	sequence                        uint64
	defaults                        workspaceModelDefaultsState
	query, provider, group, problem string
	lastQuery, lastProvider         string
	groups                          modelmenu.Groups
	rows                            []workspaceModelRow
	sources                         []workspaceModelSource
	visible                         []int
	active                          int
	list, providers                 ui.ListState
	config                          string
	optionsPanel                    ui.Handle
	searchFocus                     ui.Handle
	hoverOptionsPanel               ui.Handle
	hover                           modelmenu.Hover
	inlineOptions                   workspaceModelOptionsState
}

func workspaceTargetLabel(target hub.Target) string {
	if target.ModelID == "" || hub.IsUnconfiguredTarget(target) {
		return "选择模型"
	}
	if target.ModelID == "engine-default" {
		_, _, _, defaultName := hub.LocalEngineAccountGroup(target.EngineID)
		return defaultName
	}
	return target.ModelID
}

// Connections may share a user-entered name. Show the same distinguishable
// label across views. Rank duplicates by creation time and ID so publishing
// an edit and reloading the connection list use the same labels.
func workspaceModelConnectionNames(connections []hub.ModelConnection) map[string]string {
	ordered := slices.Clone(connections)
	slices.SortFunc(ordered, func(a, b hub.ModelConnection) int {
		if a.CreatedAt != b.CreatedAt {
			return cmp.Compare(a.CreatedAt, b.CreatedAt)
		}
		return cmp.Compare(a.ID, b.ID)
	})
	counts := make(map[string]int, len(connections))
	for _, entry := range connections {
		counts[entry.Name]++
	}
	ordinals := make(map[string]int)
	names := make(map[string]string, len(connections))
	for _, entry := range ordered {
		name := entry.Name
		if counts[name] > 1 {
			ordinals[name]++
			name = fmt.Sprintf("%s（%d）", name, ordinals[name])
		}
		names[entry.ID] = name
	}
	return names
}

func workspaceTargetSource(target hub.Target) string {
	if hub.IsLocalEngineTarget(target) {
		_, label, _, _ := hub.LocalEngineAccountGroup(target.EngineID)
		return label
	}
	return target.ProviderID + " · " + target.AccountSource
}

func isSecondaryLocalExecutor(engineID string) bool {
	return engineID == "codex-acp" || engineID == "claude-acp" || engineID == "antigravity-cli"
}

type workspaceModelTargetCopy struct {
	connection, model, name, source, fullSource string
	generation                                  uint64
}

func compactComposerModelName(name string) string {
	trimmed := strings.TrimSpace(name)
	if idx := strings.Index(trimmed, ": "); idx > 0 && idx <= 24 {
		rest := strings.TrimSpace(trimmed[idx+2:])
		if rest != "" {
			return rest
		}
	}
	return trimmed
}

func composerReasoningEffortTag(effort string) string {
	switch strings.ToLower(strings.TrimSpace(effort)) {
	case "none":
		return "关闭"
	case "minimal":
		return "极低"
	case "xhigh":
		return "极高"
	case "max":
		return "最高"
	case "low":
		return "低"
	case "medium":
		return "中"
	case "high":
		return "高"
	default:
		return ""
	}
}

func (p *NativePage) workspaceComposerTargetCopy(target hub.Target) (name, source, fullSource string) {
	if hub.IsDemoTarget(target) {
		return "本地演示", "", ""
	}
	name = compactComposerModelName(workspaceTargetLabel(target))
	if target.ModelID == "" || hub.IsUnconfiguredTarget(target) {
		return name, "", ""
	}
	if hub.IsLocalEngineTarget(target) {
		short := hub.LocalEngineShortName(target.EngineID)
		subSource := workspaceTargetSource(target)
		if target.ModelID == "engine-default" {
			return short, "", subSource
		}
		if isSecondaryLocalExecutor(target.EngineID) {
			suffix := "ACP"
			if target.EngineID == "antigravity-cli" {
				suffix = "CLI"
			}
			return name, suffix, subSource
		}
		return name, "", subSource
	}
	fullSource = workspaceTargetSource(target)
	id, saved := hub.ConnectionAccountID(target.AccountSource)
	if !saved || p.api().Connections() == nil {
		return name, "", fullSource
	}
	cache := &p.composer.targetCopy
	if cache.connection != id || cache.model != target.ModelID {
		*cache = workspaceModelTargetCopy{connection: id, model: target.ModelID}
	}
	connections, generation := p.api().Connections().SnapshotAfter(cache.generation)
	if generation != cache.generation {
		cache.generation, cache.name, cache.source, cache.fullSource = generation, name, "已删除的连接", "已删除的连接"
		i := slices.IndexFunc(connections, func(entry hub.ModelConnection) bool { return entry.ID == id })
		if i >= 0 {
			connName := workspaceModelConnectionNames(connections)[id]
			cache.fullSource = connName
			for _, model := range connections[i].Models {
				if model.ID == target.ModelID && model.Name != "" {
					cache.name = compactComposerModelName(model.Name)
					break
				}
			}
			// Keep the composer trigger compact: only show the connection name
			// inline when another enabled connection also exposes a model with
			// the same ID or display name. Full source stays in the tooltip.
			duplicate := false
			for j, other := range connections {
				if j == i || !other.Enabled {
					continue
				}
				for _, m := range other.Models {
					if !m.Enabled {
						continue
					}
					otherName := compactComposerModelName(m.Name)
					if otherName == "" {
						otherName = compactComposerModelName(m.ID)
					}
					if m.ID == target.ModelID || strings.EqualFold(otherName, cache.name) {
						duplicate = true
						break
					}
				}
				if duplicate {
					break
				}
			}
			if duplicate {
				cache.source = connName
			} else {
				cache.source = ""
			}
		}
	}
	return cache.name, cache.source, cache.fullSource
}

// Dynamic connection revisions protect execution, but a model's presentation
// identity survives a revision. Static routes retain the account and billing
// boundary, so equal model names never collapse distinct connections.
func workspaceModelConnection(target hub.Target) string {
	// Presentation groups every Agent's routes through one connection, so the
	// engine is deliberately not part of this identity.
	if id, ok := hub.ConnectionAccountID(target.AccountSource); ok {
		return "connection:" + id
	}
	if hub.IsLocalEngineTarget(target) {
		// Group engines sharing the same local subscription (e.g. codex +
		// codex-acp) under one source; the executor is chosen in hover options.
		groupKey, _, _, _ := hub.LocalEngineAccountGroup(target.EngineID)
		return groupKey
	}
	return target.ProviderID + "\x00" + target.AccountSource + "\x00" + target.BillingRoute
}

func workspaceModelIdentity(target hub.Target) string {
	return workspaceModelConnection(target) + "\x00" + target.ModelID
}

// Reuse the same capability checks as the sender, including a model's
// protocol override. Catalog declarations alone cannot enable a wire format.
func modelInputLabel(entry hub.ModelConnection, model hub.ConnectionModel) string {
	var labels []string
	if entry.SupportsInput(model, hub.MediaImage) {
		labels = append(labels, "视觉")
	}
	if entry.SupportsInput(model, hub.MediaAudio) {
		labels = append(labels, "音频")
	}
	if entry.SupportsInput(model, hub.MediaVideo) {
		labels = append(labels, "视频")
	}
	return strings.Join(labels, "、")
}

func workspaceModelRows(targets []hub.Target, connections []hub.ModelConnection, current, fallback hub.Target) ([]workspaceModelRow, []workspaceModelSource) {
	names := workspaceModelConnectionNames(connections)
	metadata := make(map[string]hub.ModelConnection, len(connections))
	models := make(map[string]hub.ConnectionModel)
	for _, connection := range connections {
		metadata["connection:"+connection.ID] = connection
		for _, model := range connection.Models {
			models["connection:"+connection.ID+"\x00"+model.ID] = model
		}
	}
	rows := make([]workspaceModelRow, 0, len(targets))
	sources := []workspaceModelSource{{name: "全部", icon: "list"}}
	indices := make(map[string]int, len(targets))
	seenSources := make(map[string]bool)
	modelCounts := make(map[string]int)
	for _, target := range targets {
		key, connection := workspaceModelIdentity(target), workspaceModelConnection(target)
		index, exists := indices[key]
		if !exists {
			isLocal := hub.IsLocalEngineTarget(target)
			rowIcon := "cpu"
			if isLocal {
				_, _, brand, _ := hub.LocalEngineAccountGroup(target.EngineID)
				rowIcon = workspaceBrandIconName(brand, "terminal")
			}
			row := workspaceModelRow{key: key, connection: connection, name: workspaceTargetLabel(target), model: target.ModelID,
				source: workspaceTargetSource(target), icon: rowIcon, chosen: -1, local: isLocal}
			if entry, ok := metadata[connection]; ok {
				row.source = names[entry.ID]
				row.zdr = entry.ProviderOptions.OpenRouter != nil && entry.ProviderOptions.OpenRouter.ZeroDataRetention
				if model, exists := models[key]; exists {
					if model.Name != "" {
						row.name = model.Name
					}
					row.imageCapable = model.ImageCapable
					row.contextWindow = model.DeclaredContextWindow()
					row.promptPrice = model.PromptPricePer1M
					row.completionPrice = model.CompletionPricePer1M
					row.capabilities = modelInputLabel(entry, model)
				}
			}
			index, indices[key] = len(rows), len(rows)
			rows = append(rows, row)
			modelCounts[row.model]++
			if !seenSources[connection] {
				icon := workspaceBrandIconName(hub.ProtocolBrand(metadata[connection].Protocol), "globe")
				name := row.source
				group := "api"
				if row.local {
					_, label, brand, _ := hub.LocalEngineAccountGroup(target.EngineID)
					name, icon, group = label, workspaceBrandIconName(brand, "terminal"), "local"
				}
				sources = append(sources, workspaceModelSource{key: connection, name: name, icon: icon, group: group})
				seenSources[connection] = true
			}
		}
		duplicate := false
		for _, route := range rows[index].routes {
			duplicate = duplicate || hub.RouteKey(route) == hub.RouteKey(target)
		}
		if !duplicate {
			rows[index].routes = append(rows[index].routes, target)
		}
	}
	for i := range rows {
		row := &rows[i]
		// The actual current route wins, then compatible current/default Agent.
		for j, route := range row.routes {
			if hub.RouteKey(route) == hub.RouteKey(current) {
				row.chosen = j
				break
			}
		}
		var preferredEngines []string
		if row.local == hub.IsLocalEngineTarget(current) && current.EngineID != "" {
			preferredEngines = append(preferredEngines, current.EngineID)
		}
		if !row.local {
			preferredEngines = append(preferredEngines, "alva")
		}
		if fallback.EngineID != "" {
			preferredEngines = append(preferredEngines, fallback.EngineID)
		}
		for _, engine := range preferredEngines {
			if row.chosen >= 0 {
				break
			}
			for j, route := range row.routes {
				if route.EngineID == engine {
					row.chosen = j
					break
				}
			}
		}
		if row.chosen < 0 && len(row.routes) > 0 {
			row.chosen = 0
		}
		row.sameModel = modelCounts[row.model] > 1
		row.updateSearch()
	}
	return rows, sources
}

func (row *workspaceModelRow) updateSearch() {
	var searchTerms strings.Builder
	searchTerms.WriteString(row.name + "\n" + row.model + "\n" + row.source)
	if name := workspacePickerModelName(row); name != row.name {
		searchTerms.WriteString("\n" + name)
	}
	for _, route := range row.routes {
		searchTerms.WriteString("\n" + route.EngineID + " " + hub.LocalEngineShortName(route.EngineID))
	}
	if row.local {
		searchTerms.WriteString("\n本机订阅 本机账号 订阅 local cli")
	}
	row.search = strings.ToLower(searchTerms.String())
}

// Settings chooses a complete route. The composer keeps one row per model.
func defaultModelRows(rows []workspaceModelRow) []workspaceModelRow {
	out := make([]workspaceModelRow, 0, len(rows))
	for _, row := range rows {
		if len(row.routes) < 2 {
			out = append(out, row)
			continue
		}
		for _, target := range row.routes {
			variant := row
			variant.routes = []hub.Target{target}
			variant.chosen = 0
			variant.key = hub.RouteKey(target)
			variant.explicitExecutor = true
			variant.updateSearch()
			out = append(out, variant)
		}
	}
	return out
}

func (s *workspaceModelPickerState) filter() {
	s.visible = s.visible[:0]
	query := strings.Fields(strings.ToLower(s.query))
	var providerItems []modelmenu.Input
	for _, row := range s.rows {
		if row.automatic {
			continue
		}
		if s.provider == "favorites" && !row.favorite || s.provider != "" && s.provider != "favorites" && row.connection != s.provider {
			continue
		}
		providerItems = append(providerItems, modelmenu.Input{ID: row.model, Name: row.name})
	}
	s.groups = modelmenu.Classify(providerItems, false)
	if s.group != "" && s.groups.Active() {
		found := false
		for _, b := range s.groups.Buckets {
			if b.Label == s.group {
				found = true
				break
			}
		}
		if !found {
			s.group = ""
		}
	} else if !s.groups.Active() {
		s.group = ""
	}
	for i, row := range s.rows {
		if row.automatic && s.provider != "" {
			continue // the automatic choice belongs to no connection
		}
		if s.provider == "favorites" && !row.favorite || s.provider != "" && s.provider != "favorites" && row.connection != s.provider {
			continue
		}
		if s.group != "" && s.groups.Active() && !row.automatic {
			if row.model == "engine-default" || s.groups.LabelFor(row.model, row.name) != s.group {
				continue
			}
		}
		matches := true
		for _, word := range query {
			// Match the API category as a whole, so "pi" finds the Pi executor.
			if word == "api" && strings.HasPrefix(row.connection, "connection:") {
				continue
			}
			matches = matches && strings.Contains(row.search, word)
		}
		if matches {
			s.visible = append(s.visible, i)
		}
	}
	s.active, s.config, s.filterOpen = 0, "", false
	s.hover.Reset()
	s.lastQuery, s.lastProvider = s.query, s.provider
	s.list.ScrollTo(0, ui.Start)
}

// workspaceModelPickerHost is one owner of the shared model picker popover:
// the composer (the next route, with favorite/options row actions) or the
// Settings default-model selector (the app default, with an automatic first
// row). Rows, search, the provider rail and keyboard navigation are shared;
// only what a choice does differs.
type workspaceModelPickerHost struct {
	key, label string
	state      *workspaceModelPickerState
	open       *bool
	focus      *ui.Handle
	current    hub.Target
	// automatic, when non-empty, adds the "自动（第一个可用模型）" row with this
	// description; autoCurrent marks it as the current choice.
	automatic   string
	autoCurrent bool
	actions     bool // favorite and options row actions (composer only)
	below       bool // open under the anchor instead of above it
	blocked     bool
	choose      func(index int)
}

func (p *NativePage) workspaceComposerModelPicker(current hub.Target) workspaceModelPickerHost {
	return workspaceModelPickerHost{key: "models", label: "Composer menu", state: &p.composer.modelPicker, open: &p.composer.targetOpen,
		focus: &p.composer.targetFocus, current: current, actions: true, blocked: p.workspacePickerBlocked(), choose: p.chooseWorkspaceModel}
}

func (p *NativePage) moveWorkspaceModel(h workspaceModelPickerHost, delta int, absolute bool) {
	s := h.state
	if len(s.visible) == 0 {
		return
	}
	if absolute {
		s.active = min(max(delta, 0), len(s.visible)-1)
	} else {
		s.active = min(max(s.active+delta, 0), len(s.visible)-1)
	}
	s.list.ScrollIntoView(s.active)
	h.focus.RequestFocus()
}

func (p *NativePage) chooseWorkspaceModel(index int) {
	s := &p.composer.modelPicker
	if !p.composer.targetOpen || p.workspacePickerBlocked() || index < 0 || index >= len(s.rows) || s.rows[index].automatic {
		return
	}
	row := s.rows[index]
	if row.chosen < 0 || row.chosen >= len(row.routes) {
		s.problem = "请先为这个模型选择可用 Agent。"
		return
	}
	target := row.routes[row.chosen]
	if p.workspaceSessionModelOptionsProblem() != "" {
		return
	}
	if problem := p.workspaceGoalTargetProblem(target); problem != "" {
		s.problem = problem
		return
	}
	if p.workspaceTargetOptions(target).ValidateTarget(target) != nil {
		s.problem = "这个 Agent 不支持已保存的模型参数，请先在参数设置中调整。"
		return
	}
	if p.saveCodexChoice(p.workspaceComposerModelPicker(p.workspaceComposerTarget()), index, target) {
		return
	}
	if p.api().ValidateTarget(target) != nil {
		s.problem = "连接已更改或停用，请重新选择。"
		return
	}
	current := p.workspaceComposerTarget()
	p.composer.closePopovers()
	if hub.RouteKey(current) == hub.RouteKey(target) {
		return
	}
	if p.selected == "" {
		p.composer.target = target
		p.markWorkspaceDraftEdited()
	} else {
		if p.checkModelSwitchContext(target, false) {
			return
		}
		p.switchBranch(target)
	}
}

func (p *NativePage) targetContextWindow(target hub.Target) uint64 {
	if p.api().Connections() == nil {
		return 0
	}
	connID, ok := hub.ConnectionAccountID(target.AccountSource)
	if !ok {
		return 0
	}
	for _, entry := range p.api().Connections().Snapshot() {
		if entry.ID != connID {
			continue
		}
		for _, m := range entry.Models {
			if m.ID != target.ModelID {
				continue
			}
			if m.CatalogContextWindow > 0 {
				return uint64(m.CatalogContextWindow)
			}
			if m.ContextWindow > 0 {
				return uint64(m.ContextWindow)
			}
		}
	}
	return 0
}

// checkModelSwitchContext warns before switching into a smaller-window model
// when the current conversation already exceeds 85% of the destination window.
func (p *NativePage) checkModelSwitchContext(target hub.Target, forCompanion bool) bool {
	if p.selected == "" {
		return false
	}
	meter := p.workspaceContextMeter()
	if meter.usage == nil || meter.usage.UsedTokens() == 0 {
		return false
	}
	win := p.targetContextWindow(target)
	if win == 0 {
		return false
	}
	used := meter.usage.UsedTokens()
	if float64(used) < float64(win)*0.85 {
		return false
	}
	p.composer.switchGuard = modelSwitchGuard{
		open:         true,
		forCompanion: forCompanion,
		sessionID:    p.selected,
		target:       target,
		usedTokens:   used,
		windowTokens: win,
	}
	return true
}

func (p *NativePage) commitModelSwitch(target hub.Target, forCompanion, compactFirst bool) {
	sessionID := p.selected
	p.composer.switchGuard = modelSwitchGuard{}
	applySwitch := func() {
		if forCompanion {
			p.applyWorkspaceCompanionModel(target)
			return
		}
		if sessionID == "" {
			p.composer.target = target
			p.markWorkspaceDraftEdited()
			return
		}
		p.switchBranch(target)
	}
	if compactFirst && sessionID != "" {
		go func() {
			err := p.api().RequestContextCompaction(p.ctx, sessionID)
			p.dispatch(func() {
				if p.selected != sessionID {
					return
				}
				if err != nil {
					p.problem = "无法请求压缩：" + err.Error()
					return
				}
				applySwitch()
			})
		}()
		return
	}
	applySwitch()
}

func (p *NativePage) buildModelSwitchContextGuard(c *ui.Context, forCompanion bool) {
	g := p.composer.switchGuard
	if !g.open || g.forCompanion != forCompanion {
		return
	}
	if g.sessionID != p.selected {
		p.composer.switchGuard = modelSwitchGuard{}
		return
	}
	t := c.Theme()
	pl := theme.Of(c)
	meter := p.workspaceContextMeter()
	exceeded := g.usedTokens > g.windowTokens
	title := "目标模型上下文较紧"
	if exceeded {
		title = "目标模型上下文装不下当前会话"
	}
	summary := fmt.Sprintf("%s 上下文窗口 %s，当前会话已用 %s。", p.companionTargetShortLabel(g.target), compactTokens(g.windowTokens), compactTokens(g.usedTokens))
	ui.Column(c.Key("model-switch-context-guard")).Label("Model switch context warning").FillWidth().
		Padding(10, 12).Gap(8).Radius(theme.RadiusCard).Background(theme.UI(pl.WarningBg)).Children(func() {
		ui.Row(c).FillWidth().Gap(6).AlignItems(ui.Center).Children(func() {
			ui.Icon(c, workspaceIcon("triangle-alert")).Size(15, 15).TextColor(theme.UI(pl.Warning)).Shrink(0)
			ui.Text(c, title).FontSize(workspaceFontBody).FontWeight(theme.FontWeightStrong).TextColor(t.Text).Grow(1).MinWidth(0)
		})
		ui.Text(c, summary).FontSize(workspaceFontCaption).TextColor(t.TextMuted).Wrap().FillWidth()
		ui.Row(c).FillWidth().Gap(6).Wrap().AlignItems(ui.Center).Children(func() {
			if meter.supported {
				kit.Button(c, "压缩并切换", kit.ButtonProps{
					Key:     "switch-guard-compact",
					Kind:    kit.Primary,
					OnClick: func() { p.commitModelSwitch(g.target, forCompanion, true) },
				}).Label("Compact context and switch model")
			}
			if !forCompanion {
				newKind := kit.Secondary
				if !meter.supported {
					newKind = kit.Primary
				}
				kit.Button(c, "新开会话", kit.ButtonProps{
					Key:      "switch-guard-new-session",
					Kind:     newKind,
					Disabled: p.busy,
					OnClick: func() {
						if p.busy {
							return
						}
						target := g.target
						p.composer.switchGuard = modelSwitchGuard{}
						p.startWorkspaceTask()
						p.composer.target = target
						p.setPane("")
					},
				}).Label("Start new session with selected model")
			}
			kit.Button(c, "仍直接切换", kit.ButtonProps{
				Key:     "switch-guard-force",
				Kind:    kit.Ghost,
				OnClick: func() { p.commitModelSwitch(g.target, forCompanion, false) },
			}).Label("Switch model anyway")
			ui.Spacer(c)
			kit.Button(c, "取消", kit.ButtonProps{
				Key:     "switch-guard-cancel",
				Kind:    kit.Ghost,
				OnClick: func() { p.composer.switchGuard = modelSwitchGuard{} },
			}).Label("Cancel model switch")
		})
	})
}

func (p *NativePage) buildWorkspaceTargetMenu(c *ui.Context, anchor ui.Element, current hub.Target) {
	p.buildWorkspaceModelPicker(c, anchor, p.workspaceComposerModelPicker(current))
}

func (p *NativePage) populateWorkspaceModels(h workspaceModelPickerHost, targets []hub.Target) {
	s := h.state
	if s.codex != nil {
		targets = s.codex.withDiscovered(targets)
	}
	var connections []hub.ModelConnection
	if p.api().Connections() != nil {
		connections = p.api().Connections().Snapshot()
	}
	s.rows, s.sources = workspaceModelRows(targets, connections, h.current, p.api().NewTaskRoute().Target)
	if p.api().Connections() != nil {
		s.sources = append(s.sources[:1], append([]workspaceModelSource{{key: "favorites", name: "收藏", icon: "star"}}, s.sources[1:]...)...)
		for i := range s.rows {
			row := &s.rows[i]
			pref := p.api().Connections().ModelPreference(row.routes[0])
			row.favorite = pref.Favorite
			if row.key != workspaceModelIdentity(h.current) && pref.PreferredEngine != "" {
				for j, route := range row.routes {
					if route.EngineID == pref.PreferredEngine {
						row.chosen = j
						break
					}
				}
			}
		}
	}
	if h.automatic != "" {
		automatic := workspaceModelRow{key: "automatic", automatic: true, name: workspaceAutomaticModel, source: h.automatic, chosen: -1,
			search: strings.ToLower(workspaceAutomaticModel + "\nautomatic auto\n" + h.automatic)}
		s.rows = append([]workspaceModelRow{automatic}, defaultModelRows(s.rows)...)
	}
	s.filter()
}

func (p *NativePage) buildWorkspaceModelPicker(c *ui.Context, anchor ui.Element, h workspaceModelPickerHost) {
	s := h.state
	if !*h.open {
		s.open = false
		s.config = ""
		s.hover.Reset()
		return
	}
	if !s.open {
		s.sequence++
		s.open, s.query, s.provider, s.problem, s.config, s.group = true, "", "", "", "", ""
		s.hover.Reset()
		s.providers.ScrollTo(0, ui.Start)
		targets := p.api().AvailableTargets()
		s.codex = p.workspaceCodexModels(targets)
		p.populateWorkspaceModels(h, targets)
		// When there is only one source, avoid repeating its label beside every model.
		if h.actions && len(s.rows) > 0 && s.rows[0].local && !slices.ContainsFunc(s.rows, func(r workspaceModelRow) bool { return r.connection != s.rows[0].connection }) {
			s.provider = s.rows[0].connection
			s.filter()
		}
		if s.codex != nil && workspaceModelConnection(h.current) == s.codex.source {
			p.fetchCodexModels(h, false)
		}
		for i, index := range s.visible {
			row := &s.rows[index]
			if h.autoCurrent && row.automatic || !h.autoCurrent && row.chosen >= 0 && hub.RouteKey(row.routes[row.chosen]) == hub.RouteKey(h.current) {
				s.active = i
				break
			}
		}
		s.list.ScrollTo(s.active, ui.Center)
	}
	if s.codex != nil {
		h.blocked = h.blocked || s.codex.saving
	}
	if s.query != s.lastQuery || s.provider != s.lastProvider {
		s.filter()
	}
	width, height := c.Size()
	bounds := anchor.Bounds()
	available := max(0, max(bounds.Y, height-bounds.Y-bounds.H)-10)
	if h.below {
		available = max(0, height-bounds.Y-bounds.H-16)
	}
	pickerWidth := float32(448)
	if h.actions {
		pickerWidth = max(366, min(pickerWidth, width-workspaceModelDetailWidth-28))
	}
	// Keep the search header still while filtering. Both columns scroll independently.
	rows := min(modelPickerMaxRows, max(5, len(s.rows), len(s.sources)+3))
	pickerHeight := min(available, float32(modelPickerHeaderHeight+2*modelPickerInset+rows*modelPickerRowHeight))
	kit.Popover(c.Key(h.key), anchor, h.open, kit.PopoverProps{Label: h.label, Width: pickerWidth, Configure: func(panel ui.Element) {
		panel.Bind(&s.optionsPanel)
		if h.below {
			panel.AttachTo(anchor, ui.AnchorBottomRight, ui.AnchorTopRight).Margin(6, 0, 0, 0)
		} else {
			panel.AttachTo(anchor, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(0, 0, 6, 0)
		}
		panel.MaxWidthPercent(95).Height(pickerHeight).MinHeight(0).Padding(0).Gap(0).Radius(14).Background(modelPickerPalette(c).surface)
	}}, func() {
		wx, wy, rootOver := c.Root().PointerPosition()
		pickerEl := c.Resolve(s.optionsPanel)
		pickerRect := pickerEl.Bounds()
		_, _, pickerOver := pickerEl.PointerPosition()
		// The sibling popover is bound later in this pass. Read its committed bounds.
		optionsRect := s.hoverOptionsPanel.Bounds(c)
		optionsOver := optionsRect.W > 0 && optionsRect.Contains(wx, wy)
		hoveredRow := ""
		p.modelPickerSearch(c, h)
		ui.Row(c.Key("body")).FillWidth().Grow(1).MinHeight(0).Children(func() {
			p.modelPickerSources(c, h, pickerWidth)
			ui.Column(c.Key("results")).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Padding(modelPickerInset, 6).Children(func() {
				if len(s.visible) == 0 {
					message := "没有匹配的模型"
					if len(s.rows) == 0 {
						message = "没有可用模型。"
					}
					ui.Text(c, message).Role(ui.RoleStatus).FontSize(workspaceFontBody).LineHeight(1.5).TextColor(c.Theme().TextMuted).Padding(8).FillWidth()
					return
				}
				s.list.Key = func(i int) any { return s.rows[s.visible[i]].key }
				list := ui.List(c.Key("model-list"), &s.list, len(s.visible)).Label("Configured agents and models").
					FillWidth().Grow(1).MinHeight(0).Gap(0)
				list.OnShortcut(0, ui.KeyHome, func() { p.moveWorkspaceModel(h, 0, true) }).
					OnShortcut(0, ui.KeyEnd, func() { p.moveWorkspaceModel(h, len(s.visible)-1, true) }).
					OnShortcut(0, ui.KeyUp, func() { p.moveWorkspaceModel(h, -1, false) }).
					OnShortcut(0, ui.KeyDown, func() { p.moveWorkspaceModel(h, 1, false) })
				list.Rows(func(item ui.ListRow) {
					if hovered := p.buildWorkspaceModelRow(item.Context, h, item.Index); hovered != "" {
						hoveredRow = hovered
					}
				})
			})
		})
		if h.actions && !s.filterOpen {
			nextKey, schedule := s.hover.Update(c.Now(), ui.Point{X: wx, Y: wy}, rootOver || pickerOver || optionsOver, hoveredRow, pickerRect, optionsRect, s.config, optionsOver || (hoveredRow == "" && s.hoverOptionsPanel.FocusWithin(c)))
			if nextKey != s.config {
				s.config = nextKey
			}
			if schedule > 0 {
				c.After(schedule)
			}
			if s.config != "" {
				for i := range s.rows {
					if s.rows[i].key == s.config && !s.rows[i].automatic {
						p.buildWorkspaceModelOptions(c, anchor, &s.rows[i])
						break
					}
				}
			}
		}
		if s.problem != "" {
			ui.Text(c, s.problem).Role(ui.RoleStatus).FontSize(workspaceFontCaption).LineHeight(1.5).TextColor(c.Theme().Danger).FillWidth()
			if h.actions {
				workspaceControlButton(c, "reload-model-preferences", "重新加载", "secondary", s.saving).Label("Reload model preferences").OnClick(func() { p.reloadWorkspaceModelPreferences(false) })
			}
		}
	})
}

func (p *NativePage) buildWorkspaceModelRow(c *ui.Context, h workspaceModelPickerHost, visible int) string {
	s := h.state
	index := s.visible[visible]
	row := &s.rows[index]
	selected := false
	label := "Choose Agent · " + row.model
	switch {
	case row.automatic:
		selected, label = h.autoCurrent, "Use the first available model"
	case row.chosen >= 0:
		target := row.routes[row.chosen]
		selected = !h.autoCurrent && hub.RouteKey(target) == hub.RouteKey(h.current)
		label = "Use " + target.EngineID + " · " + target.ModelID
	}
	// Discovery enables inspection immediately. Only saved targets own preferences.
	preview := h.actions && !row.automatic && len(row.routes) > 0
	favoriteAllowed := preview && row.chosen >= 0 && !s.codex.candidate(row.routes[row.chosen])
	actionModel := row.model
	if row.sameModel {
		label += " · " + row.source
		actionModel += " · " + row.source
	}
	fullName := row.name + "\n" + row.source
	colors := modelPickerPalette(c)
	optionsProblem := ""
	if h.actions {
		optionsProblem = p.workspaceSessionModelOptionsProblem()
	}
	// MyGo dispatches a click to the nearest interactive child. The row owns
	// the full surface; its actions keep their own pointer/keyboard input.
	button := ui.ButtonBase(c.Key(row.key)).Role(ui.RoleListItem).Label(label).Description(fullName).Selected(selected).
		FillWidth().MinWidth(0).Height(modelPickerRowHeight).Padding(0, 10, 0, 12).Gap(2).Radius(7).
		AlignItems(ui.Center).Justify(ui.Start).TextColor(c.Theme().Text).FocusRing(false).
		Disabled(h.blocked).OnClick(func() { h.choose(index) })
	if optionsProblem != "" {
		button.Description(optionsProblem).Tooltip(optionsProblem)
	} else if !preview && (utf8.RuneCountInString(row.name) > 28 || utf8.RuneCountInString(row.source) > 24) {
		button.Tooltip(fullName)
	}
	if visible == s.active {
		button.Bind(h.focus)
	}
	rowHovered := button.Hovered()
	if selected {
		button.Background(colors.selected)
	} else if rowHovered || button.FocusWithin() || s.config == row.key {
		button.Background(colors.hover)
	}
	button.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if button.FocusVisible() {
			painter.Stroke(bounds, colors.accent.Alpha(.7), 7, 1)
		}
	})
	button.OnShortcut(0, ui.KeyHome, func() { p.moveWorkspaceModel(h, 0, true) }).
		OnShortcut(0, ui.KeyEnd, func() { p.moveWorkspaceModel(h, len(s.visible)-1, true) }).
		OnShortcut(0, ui.KeyUp, func() { p.moveWorkspaceModel(h, visible-1, true) }).
		OnShortcut(0, ui.KeyDown, func() { p.moveWorkspaceModel(h, visible+1, true) }).
		OnShortcut(0, ui.KeyRight, func() {
			if preview {
				s.config = row.key
			}
		})
	button.Children(func() {
		ink, weight := c.Theme().Text, 400
		if selected {
			ink, weight = colors.accent, 550
		}
		ui.Text(c, workspacePickerModelName(row)).FontSize(13.5).FontWeight(weight).TextColor(ink).Grow(1).MinWidth(0).TruncateMiddle().SingleLine()
		// Keep identical names distinguishable in mixed-source and Settings lists.
		source := row.source
		if s.provider != "" && s.provider != "favorites" {
			source = ""
		}
		if row.explicitExecutor && row.chosen >= 0 {
			engine := hub.LocalEngineShortName(row.routes[row.chosen].EngineID)
			if source != "" {
				source += " · "
			}
			source += engine
		}
		if source != "" {
			ui.Text(c, source).Margin(0, 0, 0, 6).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).MaxWidthPercent(36).MinWidth(0).SingleLine().TruncateMiddle()
		}
		if preview {
			reveal := rowHovered || button.FocusWithin() || s.config == row.key
			if favoriteAllowed {
				favorite := workspaceModelRowAction(c.Key("favorite"), "star", "Favorite model: "+actionModel, "收藏模型").
					Checked(row.favorite).Disabled(s.saving || p.api().Connections() == nil).
					OnClick(func() { p.toggleWorkspaceModelFavorite(row.routes[row.chosen]) })
				if row.favorite {
					favorite.TextColor(colors.accent)
				} else if !reveal {
					favorite.Opacity(0)
				}
				if p.api().Connections() == nil {
					favorite.Description("当前未装配模型偏好存储，收藏不可用。")
				}
			}
			config := workspaceModelRowAction(c.Key("agent"), "sliders-horizontal", "Model options: "+actionModel, "执行器与思考强度").
				Expanded(s.config == row.key).OnClick(func() {
				if s.config == row.key {
					s.config = ""
					s.hover.Reset()
				} else {
					s.config = row.key
					wx, wy, ok := c.Root().PointerPosition()
					s.hover.LockKey(row.key, ui.Point{X: wx, Y: wy}, ok)
				}
			})
			if s.config == row.key {
				config.TextColor(colors.accent)
			} else if !reveal {
				config.Opacity(0)
			}
		}
		if selected {
			ui.Icon(c, workspaceIcon("check")).Size(15, 15).TextColor(colors.accent).Shrink(0).Margin(0, 4)
		}

	})
	if preview && rowHovered {
		return row.key
	}
	return ""
}

func workspaceModelRowAction(c *ui.Context, icon, label, hint string) ui.Element {
	button := ui.ButtonBase(c).Label(label).Tooltip(hint).Size(workspaceIconControlSize, workspaceIconControlSize).Padding(0).Radius(7).
		AlignItems(ui.Center).Justify(ui.Center).TextColor(c.Theme().TextMuted)
	if button.Pressed() {
		button.TextColor(c.Theme().Text).Background(workspaceToolbarPressFill(c))
	} else if button.Hovered() || button.FocusVisible() {
		button.TextColor(c.Theme().Text).Background(workspaceToolbarHoverFill(c))
	}
	button.Children(func() { ui.Icon(c, workspaceIcon(icon)).Size(14, 14).Shrink(0) })
	return button
}
