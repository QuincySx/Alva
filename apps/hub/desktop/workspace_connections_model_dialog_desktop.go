//go:build desktop

package hubdesktop

import (
	"errors"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/egoist/mygo/ui"
)

// connectionModelDialog is the draft of the 42/43 model dialog. base is the
// connection exactly as read when the dialog opened: its revision is the save
// precondition, so another window's newer save is a conflict that keeps this
// draft, never something silently overwritten or replayed.
type connectionModelDialog struct {
	open, add bool
	base      hub.ModelConnection
	// modelID is the edited model's exact identity (42); empty when adding (43).
	advanced      bool
	modelID       string
	id, name, ctx string
	protocol      string
	endpoint      string
	image         bool
	enabled       bool
	// catalogContext is the window the model catalog stated; it takes
	// precedence, so the dialog shows it read-only.
	catalogContext                                      int
	promptPrice, completionPrice                        float64
	idProblem, nameProblem, ctxProblem, endpointProblem string
	problem                                             string
	conflict, missing, reloadInProgress                 bool
}

func (d *connectionModelDialog) seed(model hub.ConnectionModel) {
	d.id, d.name, d.image, d.enabled = model.ID, model.Name, model.ImageCapable, model.Enabled
	d.protocol, d.endpoint = model.Protocol, model.Endpoint
	d.catalogContext, d.ctx = model.CatalogContextWindow, ""
	d.promptPrice, d.completionPrice = model.PromptPricePer1M, model.CompletionPricePer1M
	if model.ContextWindow > 0 {
		d.ctx = strconv.Itoa(model.ContextWindow)
	}
}

// openConnectionModelSettings opens 42 for one saved model of entry.
func (p *NativePage) openConnectionModelSettings(entry hub.ModelConnection, modelID string) {
	v := &p.connections
	if v.connectionWriteBlocked() {
		return
	}
	for _, model := range entry.Models {
		if model.ID == modelID {
			v.modelDialog = connectionModelDialog{open: true, base: entry.Clone(), modelID: model.ID}
			v.modelDialog.seed(model)
			return
		}
	}
}

// openConnectionModelAdd opens 43 for entry. A manually added model starts
// enabled with no declared capability; nothing is inferred from its name.
func (p *NativePage) openConnectionModelAdd(entry hub.ModelConnection) {
	v := &p.connections
	if v.connectionWriteBlocked() {
		return
	}
	v.modelDialog = connectionModelDialog{open: true, add: true, base: entry.Clone(), enabled: true}
}

// closeConnectionModelDialog discards the dialog draft; a save in flight keeps it open.
func (p *NativePage) closeConnectionModelDialog() {
	if p.connections.saving {
		return
	}
	p.connections.modelDialog = connectionModelDialog{}
}

// model validates the draft into the model it would save. Errors are shown
// inline next to their field; nothing is written.
func (d *connectionModelDialog) model() (hub.ConnectionModel, bool) {
	d.idProblem, d.nameProblem, d.ctxProblem, d.endpointProblem = "", "", "", ""
	var model hub.ConnectionModel
	if d.add {
		model.ID = d.id
		switch {
		case strings.TrimSpace(d.id) == "":
			d.idProblem = "请填写准确的模型 ID。"
		case d.id != strings.TrimSpace(d.id):
			d.idProblem = "模型 ID 前后不能有空格；请按模型服务要求准确填写。"
		case len(d.id) > 256 || !utf8.ValidString(d.id) || strings.ContainsAny(d.id, "\x00\r\n"):
			d.idProblem = "模型 ID 过长或含有无效字符（最多 256 字节）。"
		default:
			for _, existing := range d.base.Models {
				if existing.ID == d.id {
					d.idProblem = "此连接已有模型「" + d.id + "」。"
				}
			}
		}
		if d.idProblem == "" && len(d.base.Models) >= 128 {
			d.idProblem = "此连接最多 128 个模型。"
		}
	} else {
		found := false
		for _, existing := range d.base.Models {
			if existing.ID == d.modelID {
				model, found = existing, true
			}
		}
		if !found {
			d.problem = "此模型已不在该连接中。请关闭后重新打开。"
			return hub.ConnectionModel{}, false
		}
	}
	model.Name = strings.TrimSpace(d.name)
	if len(model.Name) > 120 {
		d.nameProblem = "显示名称最多 120 字节。"
	}
	model.Enabled, model.ImageCapable = d.enabled, d.image
	model.Protocol = strings.TrimSpace(d.protocol)
	model.Endpoint = strings.TrimSpace(d.endpoint)
	if model.Endpoint != "" {
		effectiveProto := d.base.EffectiveProtocol(model)
		parsed, err := url.Parse(model.Endpoint)
		if err != nil || len(model.Endpoint) > 256 || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") ||
			parsed.User != nil || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.Path == "" ||
			strings.HasSuffix(parsed.Path, "/") || strings.ContainsAny(model.Endpoint, "\x00\r\n") {
			d.endpointProblem = "请填写完整 HTTP(S) 地址（不含查询参数或末尾斜杠）。"
		} else if (strings.Contains(model.Endpoint, "{") || strings.Contains(model.Endpoint, "}")) &&
			(effectiveProto != "gemini" || strings.Count(model.Endpoint, "{model}") != 1 || strings.ContainsAny(strings.ReplaceAll(model.Endpoint, "{model}", ""), "{}")) {
			d.endpointProblem = "仅 Gemini 协议支持 {model} 占位符。"
		}
	}
	if d.catalogContext <= 0 {
		model.ContextWindow = parseContextWindow(d.ctx)
		if model.ContextWindow != 0 && (model.ContextWindow < hub.MinContextWindow || model.ContextWindow > hub.MaxContextWindow) {
			d.ctxProblem = fmt.Sprintf("请填写 %d–%d 之间的整数，留空表示未声明。", hub.MinContextWindow, hub.MaxContextWindow)
		}
	}
	return model, d.idProblem == "" && d.nameProblem == "" && d.ctxProblem == "" && d.endpointProblem == ""
}

// saveConnectionModelDialog writes the one model through the ordinary
// revision-checked Save. The update carries no key, key list, clear or header
// edit, so the saved credentials stay exactly as they were.
func (p *NativePage) saveConnectionModelDialog() {
	v := &p.connections
	d := &v.modelDialog
	if p.api().Connections() == nil || !d.open || v.saving || v.loading || d.missing || d.reloadInProgress {
		return
	}
	model, valid := d.model()
	if !valid {
		if d.ctxProblem != "" || d.endpointProblem != "" {
			d.advanced = true
		}
		return
	}
	base := d.base
	update := hub.ConnectionUpdate{ID: base.ID, ExpectedRevision: base.Revision, Name: base.Name, Protocol: base.Protocol,
		Endpoint: base.Endpoint, CatalogURL: base.CatalogURL, Auth: base.Auth, Enabled: base.Enabled,
		Models: append([]hub.ConnectionModel(nil), base.Models...), ProviderOptions: base.ProviderOptions.Clone()}
	if d.add {
		update.Models = append(update.Models, model)
	} else {
		for i := range update.Models {
			if update.Models[i].ID == model.ID {
				update.Models[i] = model
			}
		}
	}
	v.saving, d.problem, d.conflict = true, "", false
	go func() {
		_, err := p.api().Connections().Save(p.ctx, update)
		p.dispatch(func() {
			v.saving = false
			if err != nil {
				d.problem = "保存失败：" + err.Error()
				if errors.Is(err, hub.ErrConnectionConflict) {
					d.conflict = true
					d.problem = "此连接已在其他窗口更改。"
				}
				return
			}
			v.modelDialog = connectionModelDialog{}
			p.observeConnections()
		})
	}()
}

// reloadConnectionModelDialog is the explicit reload after a conflict: it
// reads the current connection, rebases the dialog on that revision and, for
// 42, shows the model's current saved values. A deleted connection or model
// is reported and can no longer be saved.
func (p *NativePage) reloadConnectionModelDialog() {
	v := &p.connections
	d := &v.modelDialog
	if p.api().Connections() == nil || !d.open || v.saving || v.loading {
		return
	}
	d.reloadInProgress = true
	go func() {
		entries, err := p.api().Connections().Read(p.ctx)
		p.dispatch(func() {
			d.reloadInProgress = false
			if !d.open {
				return
			}
			if err != nil {
				d.problem = "无法读取连接。"
				return
			}
			v.entries, v.readFailed = entries, false
			d.conflict, d.problem = false, ""
			for _, entry := range entries {
				if entry.ID != d.base.ID {
					continue
				}
				d.base = entry.Clone()
				if d.add {
					return
				}
				for _, model := range entry.Models {
					if model.ID == d.modelID {
						d.seed(model)
						return
					}
				}
				d.missing, d.problem = true, "此模型已从连接中移除，无法再保存。"
				return
			}
			d.missing, d.problem = true, "此连接已被删除，无法再保存。"
		})
	}()
}

func connectionModelDialogColumns(c *ui.Context, key string, left, right func()) {
	ui.Row(c.Key(key)).FillWidth().Gap(8).AlignItems(ui.Start).Children(func() {
		ui.Column(c.Key("left")).Basis(0).Grow(1).MinWidth(0).Children(left)
		ui.Column(c.Key("right")).Basis(0).Grow(1).MinWidth(0).Children(right)
	})
}

// buildConnectionModelDialog draws 42 or 43 over the manager while it is open.
func (p *NativePage) buildConnectionModelDialog(c *ui.Context) {
	v := &p.connections
	d := &v.modelDialog
	if !d.open {
		return
	}
	busy := v.saving || v.loading || d.reloadInProgress
	connectionName := v.connectionDisplayName(d.base.ID, d.base.Name)
	label, title, description := "Model settings dialog", "模型设置", d.modelID+" · "+connectionName
	action, actionLabel := "保存设置", "Save model settings"
	saveHelp := "模型设置从下一轮开始生效。"
	if d.add {
		label, title, description = "Add model dialog", "手动添加模型", "添加到 "+connectionName
		action, actionLabel, saveHelp = "添加到连接", "Add model to connection", ""
	}
	props := kit.DialogProps{Label: label, Width: 720, DismissLocked: v.saving, OnDismiss: p.closeConnectionModelDialog}
	if d.add && !d.advanced {
		props.Width = 560
	}
	props.Header = func() {
		closeDialog := p.closeConnectionModelDialog
		if v.saving {
			closeDialog = nil
		}
		kit.DialogHeader(c, title, description, closeDialog)
	}
	props.Footer = func() {
		kit.Divider(c, false)
		kit.DialogFooter(c, func() {
			if !d.add {
				kit.Button(c, "移除模型", kit.ButtonProps{Key: "delete", Kind: kit.Danger, Disabled: busy || d.missing, OnClick: func() {
					entry := d.base
					modelID := d.modelID
					v.modelDialog = connectionModelDialog{}
					p.deleteConnectionModel(entry, modelID)
				}}).Label("Delete model from dialog")
			}
			ui.Spacer(c).Grow(1)
			kit.Button(c, "取消", kit.ButtonProps{Key: "cancel", Disabled: v.saving, OnClick: p.closeConnectionModelDialog}).Label("Cancel model dialog")
			kit.Button(c, action, kit.ButtonProps{Key: "save", Kind: kit.Primary, Busy: v.saving, Disabled: v.loading || d.reloadInProgress || d.missing,
				Tooltip: saveHelp, OnClick: p.saveConnectionModelDialog}).Label(actionLabel)
		}).AlignItems(ui.Center)
	}
	kit.Dialog(c.Key("connection-model-dialog"), &d.open, props, func() {
		connectionModelDialogColumns(c, "identity", func() {
			if d.add {
				kit.Field(c, kit.FieldProps{Title: "模型 ID", Error: d.idProblem, Disabled: busy, Key: "model-id"}, func() {
					kit.Input(c, &d.id, kit.InputProps{Label: "Model ID", Placeholder: "填写准确的模型 ID", Key: "input"}).OnChange(func() { d.idProblem = "" })
				})
				return
			}
			kit.Field(c, kit.FieldProps{Title: "模型 ID", Hint: "已有模型的身份保持不变。", ReadOnly: true, Key: "model-id"}, func() {
				kit.Input(c, &d.id, kit.InputProps{Label: "Model ID", Trailing: icon.Lock, Key: "input"})
			})
		}, func() {
			placeholder := "可选，默认使用模型 ID"
			if !d.add {
				placeholder = d.modelID
			}
			kit.Field(c, kit.FieldProps{Title: "显示名称", Error: d.nameProblem, Disabled: busy, Key: "model-name"}, func() {
				kit.Input(c, &d.name, kit.InputProps{Label: "Model display name", Placeholder: placeholder, Key: "input"}).OnChange(func() { d.nameProblem = "" })
			})
		})
		if d.add {
			glyph := "chevron-right"
			if d.advanced {
				glyph = "chevron-down"
			}
			workspaceControlIconButton(c, "model-advanced", "高级设置", glyph, "ghost", busy).Label("Advanced model settings").Expanded(d.advanced).OnClick(func() { d.advanced = !d.advanced })
		}
		if !d.add || d.advanced {
			connectionModelDialogColumns(c, "limits", func() {
				if d.catalogContext > 0 {
					stated := strconv.Itoa(d.catalogContext)
					kit.Field(c, kit.FieldProps{Title: "Context 上限 · token", Hint: "模型目录已声明，优先于手填。", ReadOnly: true, Key: "model-context"}, func() {
						kit.Input(c, &stated, kit.InputProps{Label: "Model context window", Key: "input"})
					})
					return
				}
				kit.Field(c, kit.FieldProps{Title: "Context 上限 · token", Error: d.ctxProblem, Disabled: busy, Key: "model-context"}, func() {
					kit.Input(c, &d.ctx, kit.InputProps{Label: "Model context window", Placeholder: "未声明", Key: "input"}).OnChange(func() { d.ctxProblem = "" })
				})
			}, func() {
				kit.Field(c, kit.FieldProps{Title: "模型启用", Disabled: busy, Key: "model-visibility"}, func() {
					stateText := "已停用"
					if d.enabled {
						stateText = "已启用"
					}
					ui.Row(c).FillWidth().Height(32).AlignItems(ui.Center).Justify(ui.SpaceBetween).Children(func() {
						kit.Text(c, stateText, kit.TextProps{Tone: kit.ToneSecondary, Key: "state"})
						kit.Switch(c, &d.enabled, "Model visibility", kit.SwitchProps{Disabled: busy, Key: "switch"})
					})
				})
			})
			if price := formatModelPriceCompact(d.promptPrice, d.completionPrice); price != "" {
				kit.Text(c, "参考单价："+price+"（由模型目录提供）", kit.TextProps{Role: kit.RoleCaption, Tone: kit.ToneSecondary, Key: "price"})
			}
			ui.Column(c.Key("routing")).FillWidth().Gap(12).Children(func() {
				kit.Text(c, "接口协议与路由", kit.TextProps{Role: kit.RoleSubtitle, Strong: true, Key: "title"})
				previewModel := hub.ConnectionModel{ID: d.id, Protocol: d.protocol}
				if previewModel.ID == "" {
					previewModel.ID = d.modelID
				}
				if previewModel.ID == "" {
					previewModel.ID = "{model}"
				}
				_, derivedEndpoint := d.base.ResolveModelEndpoint(previewModel)
				connectionModelDialogColumns(c, "protocol-fields", func() {
					protocolOpts := []kit.Option[string]{
						{Value: "", Label: "继承连接默认（" + connectionProtocolLabel(d.base.Protocol) + "）"},
					}
					for _, proto := range connectionProtocols {
						protocolOpts = append(protocolOpts, kit.Option[string]{Value: proto.id, Label: proto.label})
					}
					kit.Field(c, kit.FieldProps{Title: "API 协议", Disabled: busy, Key: "model-protocol"}, func() {
						kit.Select(c, &d.protocol, protocolOpts, kit.SelectProps{Label: "Model API protocol", Disabled: busy, Key: "select"})
					})
				}, func() {
					placeholder := derivedEndpoint
					if placeholder == "" {
						placeholder = "留空按连接地址自动派生"
					}
					kit.Field(c, kit.FieldProps{Title: "自定义请求地址（可选）", Error: d.endpointProblem, Disabled: busy, Key: "model-endpoint"}, func() {
						kit.Input(c, &d.endpoint, kit.InputProps{Label: "Model custom endpoint", Placeholder: placeholder, Key: "input"}).OnChange(func() { d.endpointProblem = "" })
					})
				})
			})
			ui.Column(c.Key("capabilities")).FillWidth().Gap(12).Children(func() {
				kit.Text(c, "能力声明", kit.TextProps{Role: kit.RoleSubtitle, Strong: true, Key: "title"})
				connectionModelDialogColumns(c, "fields", func() {
					kit.SettingRow(c, kit.SettingRowProps{Title: "视觉输入", Description: "按服务说明填写。", Key: "vision"}, func() {
						kit.Switch(c, &d.image, "Model image input", kit.SwitchProps{Disabled: busy, Key: "switch"})
					})
					kit.Divider(c, false)
				}, func() {})
			})
		}
		if d.problem != "" {
			tone := kit.ToneDanger
			if d.conflict {
				tone = kit.ToneWarning
			}
			kit.Text(c, d.problem, kit.TextProps{Tone: tone, Key: "problem"}).Role(ui.RoleStatus)
			if d.conflict {
				kit.Button(c, "重新载入", kit.ButtonProps{Key: "reload", Busy: d.reloadInProgress, Disabled: v.saving, OnClick: p.reloadConnectionModelDialog}).Label("Reload model dialog")
			}
		}
	})
}
