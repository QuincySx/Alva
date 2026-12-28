//go:build desktop

package hubdesktop

import (
	"slices"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/egoist/mygo/ui"
)

// Discovery belongs to this open menu. A result is not a configured route
// until the user explicitly picks it and the local engine store accepts it.
type workspaceCodexCatalog struct {
	base          hub.Target
	source        string
	revision      uint64
	saved, models []string
	// Per-open-menu drafts. The same model ID may also exist on an ACP route.
	efforts                    map[string]string
	requested, loading, saving bool
	notice                     string
}

func (p *NativePage) workspaceCodexModels(targets []hub.Target) *workspaceCodexCatalog {
	local := p.api().LocalEngines()
	if local == nil {
		return nil
	}
	source, _, _, _ := hub.LocalEngineAccountGroup("codex")
	// ACP shares the account label, but its discovery creates a session.
	// Only the official Codex app-server supports a side-effect-free list.
	var base hub.Target
	for _, t := range targets {
		if t.EngineID == "codex" && t.ModelID == "engine-default" && hub.IsLocalEngineTarget(t) {
			base = t
			break
		}
	}
	if base.EngineID == "" {
		return nil
	}
	view := local.Snapshot()
	for _, row := range view.Rows {
		if row.Vendor == base.EngineID && row.State == product.LocalEngineEnabled && row.Saved != nil {
			return &workspaceCodexCatalog{base: base, source: source, revision: view.Revision,
				saved: slices.Clone(row.Saved.Models), models: slices.Clone(row.DiscoveredModels)}
		}
	}
	return nil
}

func (d *workspaceCodexCatalog) withDiscovered(targets []hub.Target) []hub.Target {
	for _, id := range d.models {
		if slices.Contains(d.saved, id) {
			continue
		}
		normalized, err := hub.NormalizeLocalModels([]string{id})
		if err != nil || len(normalized) != 1 || normalized[0] != id {
			continue
		}
		item := d.base
		item.ModelID = id
		targets = append(targets, item)
	}
	return targets
}

func (p *NativePage) fetchCodexModels(h workspaceModelPickerHost, force bool) {
	s := h.state
	d := s.codex
	if d.loading || d.saving || (!force && (d.requested || len(d.models) > 0)) {
		return
	}
	local := p.api().LocalEngines()
	d.requested, d.loading, d.notice = true, true, ""
	go func() {
		models, err := local.RefreshModels(p.ctx, d.base.EngineID)
		p.dispatch(func() {
			if !*h.open || !s.open || s.codex != d {
				return
			}
			d.loading = false
			if err != nil {
				d.notice = "未能获取模型"
				return
			}
			if len(models) == 0 {
				d.notice = "未返回可选模型"
			}
			if d.saving || s.saving {
				d.requested = false
				return
			}
			if p.api().LocalEngines().Snapshot().Revision != d.revision {
				d.notice = "连接已更改，请重新打开"
				return
			}
			// A slow response can land after keyboard navigation or a change
			// of source. Never redirect Enter to the first result.
			var active string
			if s.active < len(s.visible) {
				active = s.rows[s.visible[s.active]].key
			}
			config := s.config
			d.models = models
			p.populateWorkspaceModels(h, p.api().AvailableTargets())
			for i, n := range s.visible {
				if s.rows[n].key == active {
					s.active = i
					s.list.ScrollIntoView(i)
				}
				if s.rows[n].key == config {
					s.config = config
				}
			}
		})
	}()
}

func (p *NativePage) buildCodexRefresh(c *ui.Context, h workspaceModelPickerHost) {
	d := h.state.codex
	if d.loading || d.saving {
		p.workspaceLoadingIcon(c.Key("codex-models-loading"), 14, c.Theme().TextMuted).Label("正在更新 Codex 模型")
		return
	}
	if d.notice != "" {
		ui.Text(c, d.notice).Role(ui.RoleStatus).FontSize(workspaceFontCaption).TextColor(c.Theme().TextMuted).SingleLine()
	}
	workspaceIconAction(c, "codex-models-refresh", "Refresh Codex subscription models", "refresh-cw").Tooltip("重新获取 Codex 订阅模型").OnClick(func() { p.fetchCodexModels(h, true) })
}

func (d *workspaceCodexCatalog) candidate(target hub.Target) bool {
	if d == nil || target.EngineID != d.base.EngineID || target.ModelID == "engine-default" {
		return false
	}
	base := target
	base.ModelID = "engine-default"
	return hub.RouteKey(base) == hub.RouteKey(d.base) && slices.Contains(d.models, target.ModelID) && !slices.Contains(d.saved, target.ModelID)
}

func (d *workspaceCodexCatalog) stageEffort(target hub.Target, value string) {
	if d.efforts == nil {
		d.efforts = make(map[string]string)
	}
	d.efforts[hub.RouteKey(target)] = value
}

// Save only the chosen model, using the revision that produced the menu.
// The normal selection path still validates the committed route and owns
// draft changes, session branching and the Settings default respectively.
func (p *NativePage) saveCodexChoice(h workspaceModelPickerHost, index int, target hub.Target) bool {
	s := h.state
	d := s.codex
	if d == nil {
		return false
	}
	if d.saving {
		return true
	}
	if !d.candidate(target) {
		return false
	}
	if len(d.saved) >= hub.MaxLocalEngineModels {
		d.notice = "请先在设置里移除一个模型"
		s.provider = d.source
		return true
	}
	d.saving, d.notice, s.problem = true, "", ""
	local := p.api().LocalEngines()
	selected, generation, branch := p.selected, p.generation, p.detail.Session.ActiveBranchID
	next := append(slices.Clone(d.saved), target.ModelID)
	key := hub.RouteKey(target)
	effort, staged := d.efforts[key]
	current := func() bool {
		return s.open && *h.open && s.codex == d && p.selected == selected && p.generation == generation && p.detail.Session.ActiveBranchID == branch
	}
	selectRoute := func(err error) {
		d.saving = false
		if !current() {
			return
		}
		if err != nil {
			s.problem = "模型已添加，思考强度未能确认。" + err.Error()
			return
		}
		if index < len(s.rows) && s.rows[index].chosen >= 0 && hub.RouteKey(s.rows[index].routes[s.rows[index].chosen]) == key {
			h.choose(index)
		}
	}
	finish := func() {
		if !current() {
			d.saving = false
			return
		}
		if p.isHosted() && p.presentation.disconnectedErr != nil {
			d.saving = false
			s.problem = "模型已保存，暂时无法刷新连接，请重新打开选择器。"
			return
		}
		if p.api().ValidateTarget(target) != nil || p.api().LocalEngines() == nil || p.api().LocalEngines().Snapshot().Revision != d.revision+1 {
			d.saving = false
			s.problem = "连接已更改，请重新打开选择器。"
			return
		}
		d.saved = next
		d.revision++
		if staged {
			// Only a published route has a preference key on the hosted client.
			// Complete the scoped write before changing the active branch.
			delete(d.efforts, key)
			p.commitWorkspaceEffort(target, effort, selectRoute)
			return
		}
		selectRoute(nil)
	}
	go func() {
		err := local.SaveModels(p.ctx, d.revision, target.EngineID, next)
		p.dispatch(func() {
			if err == nil && p.isHosted() {
				// The hosted picker validates against the published snapshot.
				// Don't wait for a render frame to notice the completed write.
				p.presentation.afterRefresh = append(p.presentation.afterRefresh, finish)
				p.refreshPresentation()
				return
			}
			if !current() {
				d.saving = false
				return
			}
			if err != nil {
				d.saving = false
				s.problem = localEngineError(err)
				return
			}
			p.observeConnections()
			finish()
		})
	}()
	return true
}
