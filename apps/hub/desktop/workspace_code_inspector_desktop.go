//go:build desktop

package hubdesktop

import (
	"fmt"
	"strconv"
	"strings"

	"github.com/QuincySx/Alva/apps/ui/kit"
	"github.com/QuincySx/Alva/apps/ui/kit/icon"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
	"github.com/egoist/mygo/ui/editor"
)

// codeFindBarProps configures the shared in-view Find Bar used by file preview,
// committed resources, command output, and trace detail panels.
type codeFindBarProps struct {
	Key           string
	InputLabel    string
	Placeholder   string
	CloseLabel    string
	Query         *string
	Focus         *bool
	CaseSensitive *bool
	Index         int
	Total         int
	OnChange      func()
	OnStep        func(delta int)
	OnClose       func()
}

func buildCodeFindBar(c *ui.Context, props codeFindBarProps) {
	t := c.Theme()
	ui.Row(c.Key(props.Key)).FillWidth().Padding(6, 14).Gap(6).AlignItems(ui.Center).
		Background(t.SurfaceHover.Alpha(0.35)).
		OnShortcut(0, ui.KeyEscape, func() {
			if props.OnClose != nil {
				props.OnClose()
			}
		}).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border.Alpha(0.55), 0)
		}).Children(func() {
		input := kit.Input(c, props.Query, kit.InputProps{
			Label:       props.InputLabel,
			Placeholder: props.Placeholder,
			Key:         "query",
		}).Grow(1).MinWidth(0).OnChange(func() {
			if props.OnChange != nil {
				props.OnChange()
			}
		}).OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape {
				if props.OnClose != nil {
					props.OnClose()
				}
				return true
			}
			if k.Key == ui.KeyEnter {
				if props.OnStep != nil {
					if k.Mods&ui.Shift != 0 {
						props.OnStep(-1)
					} else {
						props.OnStep(1)
					}
				}
				return true
			}
			return false
		}).OnShortcut(0, ui.KeyEscape, func() {
			if props.OnClose != nil {
				props.OnClose()
			}
		})
		if props.Focus != nil && *props.Focus {
			input.Focus()
			*props.Focus = false
		}
		if props.Query != nil && *props.Query != "" {
			status := "0/0"
			if props.Total > 0 {
				cur := props.Index + 1
				if cur < 1 {
					cur = 1
				}
				if cur > props.Total {
					cur = props.Total
				}
				status = fmt.Sprintf("%d/%d", cur, props.Total)
			}
			ui.Text(c, status).Role(ui.RoleStatus).FontSize(11).TextColor(t.TextMuted).SingleLine().Shrink(0)
		}
		if props.CaseSensitive != nil {
			cs := *props.CaseSensitive
			aa := ui.ButtonBase(c.Key("case")).Label("区分大小写").Tooltip("区分大小写").
				Height(24).Padding(0, 6).Radius(6).Selected(cs).Shrink(0).KeepFocus().
				AlignItems(ui.Center).Justify(ui.Center).OnClick(func() {
				*props.CaseSensitive = !*props.CaseSensitive
				if props.OnChange != nil {
					props.OnChange()
				}
			})
			if cs {
				aa.Background(workspacePalette(c).selection)
			} else if aa.Hovered() {
				aa.Background(t.SurfaceHover)
			}
			aa.Children(func() {
				fg := t.TextMuted
				if cs {
					fg = t.Accent
				}
				ui.Text(c, "Aa").FontSize(11).FontWeight(600).TextColor(fg).SingleLine()
			})
		}
		canStep := props.Total > 0
		kit.IconButton(c, icon.ChevronLeft, "上一个匹配", kit.IconButtonProps{
			Key: "prev", Tooltip: "上一个匹配  ⇧Enter", Disabled: !canStep,
			OnClick: func() {
				if props.OnStep != nil {
					props.OnStep(-1)
				}
			},
		}).KeepFocus()
		kit.IconButton(c, icon.ChevronRight, "下一个匹配", kit.IconButtonProps{
			Key: "next", Tooltip: "下一个匹配  Enter", Disabled: !canStep,
			OnClick: func() {
				if props.OnStep != nil {
					props.OnStep(1)
				}
			},
		}).KeepFocus()
		kit.IconButton(c, icon.Close, props.CloseLabel, kit.IconButtonProps{
			Key: "close", Tooltip: "关闭查找  Esc", OnClick: props.OnClose,
		})
	})
}

// buildCodeGotoLineBar renders an inline Cmd+G / Ctrl+G go-to-line bar.
func buildCodeGotoLineBar(c *ui.Context, key string, query *string, focus *bool, maxLine int, onJump func(line int), onClose func()) {
	t := c.Theme()
	ui.Row(c.Key(key)).Label("Go to line bar").FillWidth().Padding(6, 14).Gap(6).AlignItems(ui.Center).
		Background(t.SurfaceHover.Alpha(0.35)).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y + r.H - 1, W: r.W, H: 1}, t.Border.Alpha(0.55), 0)
		}).Children(func() {
		placeholder := "输入行号并回车"
		if maxLine > 0 {
			placeholder = fmt.Sprintf("跳转到行 (1–%d)", maxLine)
		}
		submit := func() {
			n, err := strconv.Atoi(strings.TrimSpace(*query))
			if err != nil || n < 1 {
				return
			}
			if maxLine > 0 && n > maxLine {
				n = maxLine
			}
			if onJump != nil {
				onJump(n)
			}
			if onClose != nil {
				onClose()
			}
		}
		input := kit.Input(c, query, kit.InputProps{
			Label:       "Go to line number",
			Placeholder: placeholder,
			Key:         "line",
		}).Grow(1).MinWidth(0).OnTextKey(func(k ui.TextKey) bool {
			if k.Key == ui.KeyEscape {
				if onClose != nil {
					onClose()
				}
				return true
			}
			if k.Key == ui.KeyEnter {
				submit()
				return true
			}
			return false
		}).OnShortcut(0, ui.KeyEscape, onClose)
		if focus != nil && *focus {
			input.Focus()
			*focus = false
		}
		kit.Button(c, "跳转", kit.ButtonProps{Key: "go", Kind: kit.Secondary, OnClick: submit})
		kit.IconButton(c, icon.Close, "关闭行号跳转", kit.IconButtonProps{Key: "close", Tooltip: "关闭  Esc", OnClick: onClose})
	})
}

// buildCodeDecodeDrawer renders a compact inline syntax-highlighted drawer for
// decoded payloads (JWT, Base64, URL, Unicode escapes, escaped JSON, Hex).
func (p *NativePage) buildCodeDecodeDrawer(c *ui.Context, key string, results []decodedPayload, selected *int, ed **editor.State, edText *string, onClose func()) {
	t := c.Theme()
	ui.Column(c.Key(key)).Label("Code decode inspector").FillWidth().MinWidth(0).Shrink(0).
		Background(t.Surface).
		DrawOver(func(pt *ui.Painter, r ui.Rect) {
			pt.Fill(ui.Rect{X: r.X, Y: r.Y, W: r.W, H: 1}, t.Border.Alpha(0.75), 0)
		}).Children(func() {
		if len(results) == 0 {
			ui.Row(c).FillWidth().Padding(8, 14).Gap(8).AlignItems(ui.Center).Children(func() {
				ui.Text(c, "未检测到可解码的 JWT / Base64 / URL / Unicode / 转义 JSON 内容").
					FontSize(12).TextColor(t.TextMuted).Grow(1).MinWidth(0).SingleLine()
				kit.IconButton(c, icon.Close, "关闭解码面板", kit.IconButtonProps{Key: "close", Tooltip: "关闭  Esc", OnClick: onClose})
			})
			return
		}
		if *selected < 0 || *selected >= len(results) {
			*selected = 0
		}
		active := results[*selected]
		ui.Row(c).FillWidth().Padding(6, 14).Gap(6).AlignItems(ui.Center).
			Background(t.SurfaceHover.Alpha(0.35)).Children(func() {
			for i, res := range results {
				idx := i
				on := idx == *selected
				tab := ui.ButtonBase(c.Key("decode-tab-"+strconv.Itoa(idx))).Label("解码方式 "+res.Kind).
					Height(22).Padding(0, 8).Radius(6).Selected(on).OnClick(func() { *selected = idx })
				if on {
					tab.Background(t.Surface).DrawOver(func(pt *ui.Painter, r ui.Rect) {
						pt.Stroke(r, t.Border.Alpha(0.7), 6, 1)
					})
				} else if tab.Hovered() {
					tab.Background(t.SurfaceHover)
				}
				tab.Children(func() {
					fg := t.TextMuted
					if on {
						fg = t.Text
					}
					ui.Text(c, res.Kind).FontSize(11).FontWeight(500).TextColor(fg).SingleLine()
				})
			}
			if active.Summary != "" {
				ui.Text(c, active.Summary).FontSize(11).TextColor(t.TextMuted).SingleLine().MinWidth(0).Grow(1)
			} else {
				ui.Spacer(c)
			}
			kit.Button(c, "复制", kit.ButtonProps{Key: "decode-copy", Kind: kit.Ghost, OnClick: func() {
				c.WriteClipboard(active.Content)
				c.Toast("已复制解码结果")
			}})
			kit.IconButton(c, icon.Close, "关闭解码面板", kit.IconButtonProps{Key: "decode-close", Tooltip: "关闭  Esc", OnClick: onClose})
		})
		if *ed == nil || *edText != active.Content {
			buf := editor.NewBuffer(active.Content)
			if active.Language != "" {
				if lang := editor.LanguageNamed(active.Language); lang != nil {
					buf.SetLanguage(lang)
				}
			}
			*ed = &editor.State{
				Buffer:          buf,
				ReadOnly:        true,
				SoftWrap:        true,
				LineNumbers:     editor.LineNumbersOn,
				NoFolding:       false,
				NoActiveLine:    true,
				NoScrollPastEnd: true,
				Label:           "Decoded content",
			}
			*edText = active.Content
		}
		style := *p.codeStyle(c)
		style.Background = t.Surface
		(*ed).Theme = &style
		(*ed).Font = ui.Font{Family: workspaceCodeFont, Size: c.Theme().FontSize}
		(*ed).LineHeight = theme.LineReading
		ui.Box(c).FillWidth().Height(196).Padding(4, 8, 8, 8).Children(func() {
			editor.View(c.Key("decode-editor"), *ed).FillWidth().FillHeight()
		})
	})
}
