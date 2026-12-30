//go:build desktop

package hubdesktop

import (
	"fmt"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/apps/ui/kit"
	kiticon "github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

// Only typed, currently selected files participate. The form read is scoped
// like EffectiveSettings, including an existing session override.
type composerMediaPreview struct {
	key, session string
	launchImage  bool
	// Remember the rendered route, even if the connections snapshot changes
	// again while checking whether Send is allowed.
	shownTarget       hub.Target
	shownInputs       hub.MediaInputs
	settingsEpoch     uint64
	loading, override bool
	fallback          hub.MediaFallback
	connections       []hub.ModelConnection
	generation        uint64
	problem           string
}

func (p *NativePage) syncMediaPreview() {
	id := p.selected
	if len(p.composerFiles[id]) == 0 {
		p.mediaPreview = nil
		return
	}
	target := p.workspaceComposerTarget()
	if !hub.NativeMediaTarget(target) || p.api().Settings() == nil {
		p.mediaPreview = nil
		return
	}
	var ids []string
	for _, sel := range p.composerFiles[id] {
		if f, ok := p.composerFileRecords[sel.ID]; ok && hub.InputMediaKind(f.MediaType) != "" {
			ids = append(ids, sel.ID)
		}
	}
	if len(ids) == 0 {
		p.mediaPreview = nil
		return
	}
	key := strings.Join(ids, "\x00")
	if s := p.mediaPreview; s != nil && s.session == id && s.key == key && s.settingsEpoch == p.settingsForm.epoch {
		return
	}
	finish := p.referenceOwner.begin()
	if finish == nil {
		return
	}
	state := &composerMediaPreview{key: key, session: id, settingsEpoch: p.settingsForm.epoch, loading: true}
	p.mediaPreview = state
	ctx, svc := p.ctx, p.api().Settings()
	go func() {
		defer finish()
		view, err := svc.Load(ctx, product.SettingsScope{App: true, SessionID: id})
		override := view.Override && id != ""
		if err == nil && override {
			view, err = svc.Load(ctx, product.SettingsScope{SessionID: id})
		}
		p.dispatch(func() {
			if p.mediaPreview != state || p.selected != id {
				return
			}
			state.loading = false
			if err != nil {
				state.problem = "无法读取媒体设置"
				return
			}
			state.fallback, state.override = view.Capabilities.MediaFallback, override
			state.launchImage = view.LaunchImageCapable
		})
	}()
}

type composerMediaRoute struct {
	kind               hub.MediaKind
	label, tip, reader string
	problem            bool
}

func (p *NativePage) composerMediaRoutes() []composerMediaRoute {
	s := p.mediaPreview
	if s == nil || s.loading || p.api().Connections() == nil {
		return nil
	}
	if s.problem != "" {
		return []composerMediaRoute{{label: s.problem, tip: s.problem + "，请检查媒体设置", problem: true}}
	}
	if entries, generation := p.api().Connections().SnapshotAfter(s.generation); generation != s.generation {
		s.connections, s.generation = entries, generation
	}
	primary := hub.MediaInputsFor(p.workspaceComposerTarget(), s.connections, s.launchImage)
	var result []composerMediaRoute
	counts := make(map[composerMediaRoute]int)
	var budget hub.MediaInputBudget
	for _, selection := range p.composerFiles[p.selected] {
		f, ok := p.composerFileRecords[selection.ID]
		kind := hub.InputMediaKind(f.MediaType)
		if !ok || kind == "" {
			continue
		}
		reader, send := s.fallback.Delivery(primary, f.MediaType)
		if send {
			if err := budget.Include(f.Bytes); err != nil {
				return []composerMediaRoute{{label: "媒体附件超出限制", tip: err.Error(), problem: true}}
			}
		}
		if primary.Accepts(f.MediaType) {
			continue
		}
		row := composerMediaRoute{kind: kind, label: kind.Label() + " · 选择模型", tip: "当前模型无法读取此附件。打开媒体工具选择托底模型。"}
		if reader != (hub.MediaReader{}) {
			_, name, err := reader.ResolveFile(s.connections, f.MediaType)
			if err != nil {
				row.label, row.tip, row.problem = kind.Label()+" · 需重新选择", err.Error(), true
			} else {
				row = composerMediaRoute{kind: kind, reader: name}
			}
		}
		counts[row]++
		if counts[row] == 1 {
			result = append(result, row)
		}
	}
	for i, row := range result {
		if row.reader == "" {
			continue
		}
		label := row.kind.Label()
		if n := counts[row]; n > 1 {
			label += fmt.Sprintf(" ×%d", n)
		}
		result[i].label = label + " · " + row.reader
		result[i].tip = fmt.Sprintf("将向 %s 发送 %d 次独立请求，按该模型计费", row.reader, counts[row])
	}
	return result
}

// A quick Enter must not bypass a pending or invalid reader disclosure.
// With readers disabled, sending an ordinary reference remains available.
func (p *NativePage) composerMediaProblem() string {
	p.syncMediaPreview()
	if p.mediaPreview == nil {
		return ""
	}
	if p.mediaPreview.loading || p.mediaPreview.shownTarget.EngineID == "" {
		return "正在检查附件所需的模型"
	}
	for _, row := range p.composerMediaRoutes() {
		if row.problem {
			return row.tip
		}
	}
	return ""
}

func workspaceAttachmentIcon(kind hub.MediaKind) kiticon.Name {
	switch kind {
	case hub.MediaImage:
		return kiticon.Image
	case hub.MediaAudio:
		return kiticon.Microphone
	case hub.MediaVideo:
		return kiticon.Play
	default:
		return kiticon.File
	}
}

func (p *NativePage) buildComposerMediaRoutes(c *ui.Context) {
	rows := p.composerMediaRoutes()
	if s := p.mediaPreview; s != nil && !s.loading && s.problem == "" {
		s.shownTarget = p.workspaceComposerTarget()
		s.shownInputs = hub.MediaInputsFor(s.shownTarget, s.connections, s.launchImage)
	}
	if len(rows) == 0 {
		return
	}
	ui.Row(c.Key("attachment-media-routes")).FillWidth().Gap(6).AlignItems(ui.Center).Wrap().Children(func() {
		for _, row := range rows {
			action := ui.ButtonBase(c.Key("reader-"+row.label)).Label(row.label).Tooltip(row.tip).Description(row.tip).
				MinWidth(0).MaxWidthPercent(100).Height(24).Padding(2, 6).Gap(5).Radius(5).AlignItems(ui.Center).
				Disabled(p.busy || p.paneBusy).OnClick(func() {
				if p.mediaPreview != nil && p.mediaPreview.override {
					p.settingsForm.sessionOnly = true
					p.settingsForm.session = p.selected
				}
				p.openMediaSettings()
			})
			color := navigationSecondary(c)
			if row.problem {
				color = c.Theme().Danger
			} else if action.Hovered() || action.FocusVisible() {
				color = c.Theme().Accent
				action.Background(workspaceToolbarHoverFill(c))
			}
			action.Children(func() {
				kit.Icon(c, workspaceAttachmentIcon(row.kind), kit.IconProps{Small: true}).Size(14, 14).TextColor(color).Shrink(0)
				ui.Text(c, row.label).TextColor(color).SingleLine().TruncateMiddle().FontSize(workspaceFontCaption).MinWidth(0).Shrink(1)
				ui.Icon(c, workspaceIcon("chevron-right")).Size(12, 12).TextColor(color).Shrink(0)
			})
		}
	})
}
