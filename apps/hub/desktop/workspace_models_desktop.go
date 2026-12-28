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

const (
	modelPickerRowHeight = 48
	modelPickerRowGap    = 4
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
	open                            bool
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
	sources := []workspaceModelSource{{name: "全部", icon: "cpu"}}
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
					if model.ImageCapable {
						row.capabilities = "视觉"
					}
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
	s.active, s.config = 0, ""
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
		p.switchBranch(target)
	}
}

func (p *NativePage) buildWorkspaceTargetMenu(c *ui.Context, anchor ui.Element, current hub.Target) {
	p.buildWorkspaceModelPicker(c, anchor, p.workspaceComposerModelPicker(current))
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
		s.open, s.query, s.provider, s.problem, s.config = true, "", "", "", ""
		s.hover.Reset()
		s.providers.ScrollTo(0, ui.Start)
		var connections []hub.ModelConnection
		if p.api().Connections() != nil {
			connections = p.api().Connections().Snapshot()
		}
		s.rows, s.sources = workspaceModelRows(p.api().AvailableTargets(), connections, h.current, p.api().NewTaskRoute().Target)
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
		for i, index := range s.visible {
			row := &s.rows[index]
			if h.autoCurrent && row.automatic || !h.autoCurrent && row.chosen >= 0 && hub.RouteKey(row.routes[row.chosen]) == hub.RouteKey(h.current) {
				s.active = i
				break
			}
		}
		s.list.ScrollTo(s.active, ui.Center)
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
	pickerWidth := float32(528)
	if h.actions {
		pickerWidth = max(380, min(pickerWidth, width-340))
	}
	// Size from the full catalog so typing or filtering doesn't move the search field.
	const pickerGap = 6
	chrome := 2*theme.Space2 + workspaceIconControlSize + workspaceControlHeight + 2*pickerGap
	if h.actions {
		chrome += workspaceControlHeight + 4 + pickerGap
	}
	rowsHeight := len(s.rows)*(modelPickerRowHeight+modelPickerRowGap) - modelPickerRowGap
	if len(s.rows) >= 4 {
		rowsHeight += 30
	} // reserve one series filter row
	bodyHeight := max(120, rowsHeight, len(s.sources)*30+28)
	pickerHeight := min(available, 420, chrome+float32(bodyHeight))
	kit.Popover(c.Key(h.key), anchor, h.open, kit.PopoverProps{Label: h.label, Width: pickerWidth, Configure: func(panel ui.Element) {
		panel.Bind(&s.optionsPanel)
		if h.below {
			panel.AttachTo(anchor, ui.AnchorBottomRight, ui.AnchorTopRight).Margin(6, 0, 0, 0)
		} else {
			panel.AttachTo(anchor, ui.AnchorTopRight, ui.AnchorBottomRight).Margin(0, 0, 6, 0)
		}
		panel.MaxWidthPercent(95).Height(pickerHeight).MinHeight(0).Padding(theme.Space2, theme.Space3).Gap(pickerGap)
	}}, func() {
		// Track pointer across root, picker, and floating options to keep MyGo's
		// overlayRoot hit-chain awake for Safe Triangle diagonal motion.
		wx, wy, rootOver := c.Root().PointerPosition()
		pickerEl := c.Resolve(s.optionsPanel)
		var pickerRect ui.Rect
		pickerOver := false
		if pickerEl.Valid() {
			pickerRect = pickerEl.Bounds()
			_, _, pickerOver = pickerEl.PointerPosition()
		}
		optionsEl := c.Resolve(s.hoverOptionsPanel)
		var optionsRect ui.Rect
		optionsOver := false
		if optionsEl.Valid() {
			optionsRect = optionsEl.Bounds()
			_, _, optionsOver = optionsEl.PointerPosition()
		}
		hasPointer := rootOver || pickerOver || optionsOver
		hoveredRow := ""

		ui.Row(c.Key("model-picker-header")).FillWidth().Height(workspaceIconControlSize).Shrink(0).AlignItems(ui.Center).Gap(8).Children(func() {
			title := "新任务默认模型"
			if h.actions {
				title = "选择模型"
				if h.below {
					title = "交接给智能体"
				}
			}
			ui.Text(c, title).FontSize(workspaceFontSubtitle).FontWeight(600).SingleLine().Grow(1).MinWidth(0).Padding(0, 4)
			if !h.actions && !h.autoCurrent {
				workspaceControlButton(c, "reset-default", "恢复自动", "ghost", h.blocked).Label("Reset default model").Tooltip("使用第一个可用模型").OnClick(func() { h.choose(0) })
			}
			workspaceIconAction(c, "close-models", "Close model picker", "x").OnClick(func() {
				*h.open = false
				if h.actions {
					p.composer.closePopovers()
				}
			})
		})
		ui.Row(c.Key("search-row")).FillWidth().Height(workspaceControlHeight).Shrink(0).Children(func() {
			var input ui.Element
			t := c.Theme()
			box := ui.Row(c.Key("model-search-box")).Grow(1).MinWidth(0).Height(workspaceControlHeight).Padding(0, 10).Gap(8).AlignItems(ui.Center).
				Radius(10).Background(workspacePalette(c).subtle).Children(func() {
				searchIcon := ui.Icon(c, workspaceIcon("search")).Size(14, 14).TextColor(t.TextMuted)
				input = ui.TextInputBase(c.Key("search"), &s.query).Bind(&s.searchFocus).Label("Search models").Placeholder("搜索模型、连接或本机账号…").
					Grow(1).MinWidth(0).FillHeight().Padding(0).FontSize(workspaceFontBody).LineHeight(1.5).FocusRing(false).
					Background(ui.Transparent).OnChange(func() { s.filter() }).OnTextKey(func(k ui.TextKey) bool {
					if k.Mods != 0 {
						return false
					}
					switch k.Key {
					case ui.KeyDown:
						p.moveWorkspaceModel(h, 0, false)
						return true
					case ui.KeyEnter:
						if len(s.visible) > 0 {
							h.choose(s.visible[s.active])
						}
						return true
					}
					return false
				})
				if s.query != "" {
					workspaceIconAction(c, "clear-model-search", "Clear model search", "x").Tooltip("清空搜索").OnClick(func() { s.query = ""; s.filter(); s.searchFocus.RequestFocus() })
				}
				if input.Focused() || input.FocusVisible() {
					searchIcon.TextColor(t.Text)
				}
			})
			active := input.Focused() || input.FocusVisible()
			hovered := box.Hovered() || input.Hovered()
			if active {
				box.Background(t.Surface)
			}
			box.DrawOver(func(p *ui.Painter, r ui.Rect) {
				paintWorkspaceInputStroke(p, r, 10, t, t.Border, active, hovered)
			})
		})
		ui.Row(c.Key("body")).FillWidth().Grow(1).MinHeight(0).Gap(12).Children(func() {
			ui.Column(c.Key("sources")).Width(min(144, pickerWidth*.28)).Shrink(0).MinHeight(0).FillHeight().Padding(0, 8, 0, 0).Gap(4).
				DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
					painter.Fill(ui.Rect{X: bounds.X + bounds.W - 1, Y: bounds.Y, W: 1, H: bounds.H}, c.Theme().Border, 0)
				}).Children(func() {
				ui.Scroll(c.Key("providers-scroll")).Label("Model connections").Column().FillWidth().MinHeight(0).Grow(1).Gap(2).Children(func() {
					renderSource := func(source workspaceModelSource) {
						button := ui.ButtonBase(c.Key("src-"+source.key+"-"+source.name)).Label("Filter models: "+source.name).
							FillWidth().MinWidth(0).Height(workspaceIconControlSize).Padding(0, 8).Gap(8).Radius(8).AlignItems(ui.Center).Justify(ui.Start).
							Selected(s.provider == source.key).TextColor(c.Theme().Text).OnClick(func() { s.provider = source.key; s.group = ""; s.filter() })
						if s.provider == source.key {
							button.Background(workspacePalette(c).selection)
						} else if button.Hovered() || button.FocusVisible() {
							button.Background(workspacePalette(c).hover)
						}
						button.Tooltip(source.name).Children(func() {
							ui.Icon(c, workspaceIcon(source.icon)).Size(16, 16).Shrink(0).TextColor(c.Theme().TextMuted)
							ui.Text(c, source.name).FontSize(workspaceFontBody).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
						})
					}
					for _, src := range s.sources {
						if src.group == "" {
							renderSource(src)
						}
					}
					hasAPI, hasLocal := false, false
					for _, src := range s.sources {
						hasAPI = hasAPI || src.group == "api"
						hasLocal = hasLocal || src.group == "local"
					}
					if hasAPI {
						ui.Text(c, "API 连接").FontSize(workspaceFontCaption).FontWeight(600).TextColor(c.Theme().TextMuted).Padding(8, 8, 2, 8).SingleLine()
						for _, src := range s.sources {
							if src.group == "api" {
								renderSource(src)
							}
						}
					}
					if hasLocal {
						ui.Text(c, "本机账号").FontSize(workspaceFontCaption).FontWeight(600).TextColor(c.Theme().TextMuted).Padding(8, 8, 2, 8).SingleLine()
						for _, src := range s.sources {
							if src.group == "local" {
								renderSource(src)
							}
						}
					}
				})
			})
			ui.Column(c.Key("results")).Grow(1).MinWidth(0).MinHeight(0).FillHeight().Gap(6).Children(func() {
				if s.groups.Active() && len(s.rows) >= 4 {
					buildModelGroupFilterBar(c, "picker-group-filter", "Filter model series", s.group, s.groups, func(next string) {
						s.group = next
						s.filter()
					})
				}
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
					FillWidth().Grow(1).MinHeight(0).PaddingEnd(theme.Space3).Gap(modelPickerRowGap)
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
		if h.actions {
			nextKey, schedule := s.hover.Update(c.Now(), ui.Point{X: wx, Y: wy}, hasPointer, hoveredRow, pickerRect, optionsRect, s.config, optionsOver || (optionsEl.Valid() && optionsEl.FocusWithin()))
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
		if !h.actions {
			return // the Settings host already is the connections page
		}
		ui.Row(c.Key("model-picker-footer")).FillWidth().Shrink(0).Padding(4, 0, 0, 0).DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
			painter.Fill(ui.Rect{X: bounds.X, Y: bounds.Y, W: bounds.W, H: 1}, c.Theme().Border, 0)
		}).Children(func() {
			ui.ButtonBase(c.Key("configure")).Label("Configure models").Height(workspaceControlHeight).Padding(0, 8).Gap(8).AlignItems(ui.Center).Radius(8).
				Justify(ui.Start).TextColor(c.Theme().TextMuted).OnClick(func() { p.composer.closePopovers(); p.openConnections() }).Children(func() {
				ui.Icon(c, workspaceIcon("settings")).Size(16, 16)
				ui.Text(c, "配置模型").FontSize(workspaceFontBody)
			})
		})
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
	actionModel := row.model
	if row.sameModel {
		label += " · " + row.source
		actionModel += " · " + row.source
	}
	meta := ""
	if !row.automatic {
		var parts []string
		if row.capabilities != "" {
			parts = append(parts, row.capabilities)
		}
		if row.chosen >= 0 {
			engineID := row.routes[row.chosen].EngineID
			if row.explicitExecutor || (!row.local && engineID != "alva") || (row.local && isSecondaryLocalExecutor(engineID)) {
				parts = append(parts, hub.LocalEngineShortName(engineID))
			}
		}
		if len(parts) > 0 {
			meta = " · " + strings.Join(parts, " · ")
		}
	}
	fullName := row.name + "\n" + row.source + meta
	optionsProblem := ""
	if h.actions {
		optionsProblem = p.workspaceSessionModelOptionsProblem()
	}
	// MyGo dispatches a click to the nearest interactive child. The row owns
	// the full surface; its actions keep their own pointer/keyboard input.
	button := ui.ButtonBase(c.Key(row.key)).Role(ui.RoleListItem).Label(label).Description(fullName).Selected(selected).
		FillWidth().MinWidth(0).MinHeight(modelPickerRowHeight).Padding(4, 12).Gap(8).Radius(8).
		AlignItems(ui.Center).Justify(ui.Start).TextColor(c.Theme().Text).FocusRing(false).
		Disabled(h.blocked).OnClick(func() { h.choose(index) })
	if optionsProblem != "" {
		button.Description(optionsProblem).Tooltip(optionsProblem)
	} else if utf8.RuneCountInString(row.name) > 28 || utf8.RuneCountInString(row.source) > 24 {
		button.Tooltip(fullName)
	}
	if visible == s.active {
		button.Bind(h.focus)
	}
	rowHovered := button.Hovered()
	if selected {
		button.Background(workspacePalette(c).selection)
	} else if rowHovered || button.FocusWithin() || s.config == row.key {
		button.Background(workspacePalette(c).subtle)
	}
	button.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
		if button.FocusVisible() {
			paintWorkspaceInputStroke(painter, bounds, 8, c.Theme(), c.Theme().Border, true, false)
		}
	})
	button.OnShortcut(0, ui.KeyHome, func() { p.moveWorkspaceModel(h, 0, true) }).
		OnShortcut(0, ui.KeyEnd, func() { p.moveWorkspaceModel(h, len(s.visible)-1, true) }).
		OnShortcut(0, ui.KeyUp, func() { p.moveWorkspaceModel(h, visible-1, true) }).
		OnShortcut(0, ui.KeyDown, func() { p.moveWorkspaceModel(h, visible+1, true) }).
		OnShortcut(0, ui.KeyRight, func() {
			if h.actions && !row.automatic {
				s.config = row.key
			}
		})
	button.Children(func() {
		indicator, color := row.icon, c.Theme().TextMuted
		if indicator == "" {
			indicator = "cpu"
		}
		if row.automatic {
			indicator = "settings"
		}
		if selected {
			indicator, color = "check", c.Theme().Accent
		}
		ui.Icon(c, workspaceIcon(indicator)).Size(16, 16).Shrink(0).TextColor(color)
		ui.Column(c.Key("copy")).Grow(1).MinWidth(0).Gap(2).Children(func() {
			ui.Text(c, row.name).FontSize(workspaceFontBody).FontWeight(600).LineHeight(1.4).TextColor(c.Theme().Text).SingleLine().TruncateMiddle().MinWidth(0)
			displaySource := row.source
			if row.local && row.model == "engine-default" {
				displaySource = "本机账号"
			} else if row.local {
				displaySource = "本机账号 · " + row.source
			} else if strings.HasPrefix(row.connection, "connection:") {
				displaySource = "API · " + row.source
			} else if s.provider != "" && s.provider != "favorites" {
				displaySource = ""
			}
			displayMeta := meta
			if displaySource == "" {
				displayMeta = strings.TrimPrefix(meta, " · ")
			}
			if displaySource != "" || displayMeta != "" {
				ui.Row(c.Key("source-detail")).MinWidth(0).FillWidth().AlignItems(ui.Center).Children(func() {
					if displaySource != "" {
						ui.Text(c, displaySource).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(c.Theme().TextMuted).SingleLine().TruncateMiddle().MinWidth(0).Shrink(1)
					}
					if displayMeta != "" {
						ui.Text(c, displayMeta).FontSize(workspaceFontCaption).LineHeight(1.4).TextColor(c.Theme().Accent).SingleLine().MinWidth(0).Shrink(2)
					}
				})
			}
		})
		if row.automatic || !h.actions {
			return
		}
		favorite := workspaceModelRowAction(c.Key("favorite"), "star", "Favorite model: "+actionModel, "收藏模型").
			Checked(row.favorite).Disabled(s.saving || p.api().Connections() == nil).
			OnClick(func() { p.toggleWorkspaceModelFavorite(row.routes[0]) })
		if row.favorite {
			favorite.TextColor(c.Theme().Accent)
		}
		if p.api().Connections() == nil {
			favorite.Description("当前未装配模型偏好存储，收藏不可用。")
		}
		config := workspaceModelRowAction(c.Key("agent"), "chevron-right", "Model options: "+actionModel, "执行器与思考强度").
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
			config.TextColor(c.Theme().Accent)
		}
	})
	if !row.automatic && rowHovered {
		return row.key
	}
	return ""
}

// Alva ModelRow uses the existing IconButton geometry:32px target,20px
// glyph. It shares the row surface instead of painting separate hover boxes.
func workspaceModelRowAction(c *ui.Context, icon, label, hint string) ui.Element {
	button := ui.ButtonBase(c).Label(label).Tooltip(hint).Size(workspaceIconControlSize, workspaceIconControlSize).Padding(0).Radius(8).
		AlignItems(ui.Center).Justify(ui.Center).TextColor(c.Theme().TextMuted)
	if button.Hovered() || button.FocusVisible() {
		button.TextColor(c.Theme().Text)
	}
	button.Children(func() { ui.Icon(c, workspaceIcon(icon)).Size(workspaceIconSize, workspaceIconSize).Shrink(0) })
	return button
}
