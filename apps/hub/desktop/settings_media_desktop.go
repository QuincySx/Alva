//go:build desktop

package hubdesktop

import (
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/egoist/mygo/ui"
)

func mediaReaderOptions(entries []hub.ModelConnection, kind hub.MediaKind, current hub.MediaReader) ([]kit.Option[hub.MediaReader], bool) {
	opts := []kit.Option[hub.MediaReader]{{Label: "关闭"}}
	found := current == (hub.MediaReader{})
	for _, entry := range entries {
		if !entry.Enabled {
			continue
		}
		for _, m := range entry.Models {
			if !m.Enabled || !entry.SupportsInput(m, kind) {
				continue
			}
			value := entry.Reader(m)
			found = found || current == value
			opts = append(opts, kit.Option[hub.MediaReader]{Value: value, Label: entry.Name + " · " + m.ID, Description: entry.BaseURL()})
		}
	}
	if !found {
		opts = append(opts, kit.Option[hub.MediaReader]{Value: current, Label: "需重新选择 · " + current.ModelID, Disabled: true})
	}
	return opts, found
}

func (p *NativePage) buildMediaReaders(c *ui.Context, selection *hub.MediaFallback) {
	var entries []hub.ModelConnection
	if svc := p.api().Connections(); svc != nil {
		entries = svc.Snapshot()
	}
	f := &p.settingsForm
	settingsGroup(c, "media-readers", "媒体托底", "主模型无法读取附件时，将原文件单独发给所选连接，按该模型计费。只把识别结果交给主模型。", func() {
		for _, row := range []struct {
			kind   hub.MediaKind
			reader *hub.MediaReader
			hint   string
		}{
			{hub.MediaImage, &selection.Image, "选择支持图片输入的模型"},
			{hub.MediaAudio, &selection.Audio, "OpenAI Chat 支持 WAV 和 MP3，Gemini 支持原生音频"},
			{hub.MediaVideo, &selection.Video, "选择支持视频输入的 Gemini 模型"},
		} {
			opts, valid := mediaReaderOptions(entries, row.kind, *row.reader)
			label := row.kind.Label()
			kit.SettingRow(c, kit.SettingRowProps{Title: label, Key: "media-" + string(row.kind)}, func() {
				if len(opts) == 1 {
					workspaceControlButton(c, "connect-"+string(row.kind), "配置模型", "ghost", f.saving || p.api().Connections() == nil).
						Label("Configure " + string(row.kind) + " model").Tooltip("暂无可选模型。前往模型连接，添加模型或声明输入能力。").OnClick(p.openConnections)
					return
				}
				w, _ := c.Size()
				width := min(float32(328), max(float32(144), w*0.34))
				ui.Box(c.Key("choice")).Width(width).MinWidth(0).Children(func() {
					kit.Select(c, row.reader, opts, kit.SelectProps{Key: "reader", Label: label + "托底模型", Invalid: !valid, Disabled: f.saving, PopupMaxHeight: 280}).FillWidth().Tooltip(row.hint)
				})
			})
		}
		p.settingsFieldError(c, "media.fallback")
	})
}

func mediaSettingsSummary(c hub.Capabilities) string {
	var kinds []string
	for _, kind := range []hub.MediaKind{hub.MediaImage, hub.MediaAudio, hub.MediaVideo} {
		if c.MediaFallback.Reader(kind) != (hub.MediaReader{}) {
			kinds = append(kinds, kind.Label())
		}
	}
	if len(kinds) > 0 {
		return strings.Join(kinds, "、")
	}
	if c.MediaEnabled || c.MediaDecoder.Enabled {
		return "已启用"
	}
	return "未启用"
}
