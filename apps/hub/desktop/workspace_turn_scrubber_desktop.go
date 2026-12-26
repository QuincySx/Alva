//go:build desktop

package hubdesktop

import (
	"fmt"
	"math"
	"strings"
	"unicode/utf8"

	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/QuincySx/Alva/apps/ui/kit/theme"
	"github.com/egoist/mygo/ui"
)

const (
	turnScrubberMaxTicks   = 36
	turnScrubberRailWidth  = float32(28)
	turnScrubberPadY       = float32(10)
	turnScrubberCardWidth  = float32(304)
	turnScrubberCardHeight = float32(96)
)

// workspaceTurnAnchor represents one user prompt + assistant reply turn in the
// visible transcript window, used by the right-edge quick-jump scrubber rail.
type workspaceTurnAnchor struct {
	TurnNumber int
	RowIndex   int
	EndRow     int
	Prompt     string
	Reply      string
	Running    bool
}

type workspaceTurnScrubberState struct {
	stage         ui.Handle
	rail          ui.Handle
	anchors       []workspaceTurnAnchor
	ticks         []workspaceTurnAnchor
	hoveredIdx    int
	hoverY        float32
	hasHoverY     bool
	cardHovered   bool
	dragging      bool
	lastJumpedIdx int
}

func (s *workspaceTurnScrubberState) reset() {
	s.anchors = nil
	s.ticks = nil
	s.hoveredIdx = -1
	s.hoverY = 0
	s.hasHoverY = false
	s.cardHovered = false
	s.dragging = false
	s.lastJumpedIdx = -1
}

// rebuild extracts user-prompt turn anchors in a single O(N) pass whenever the
// projected transcript changes (never per scroll frame).
func (s *workspaceTurnScrubberState) rebuild(rows []view.Message) {
	anchors := s.anchors[:0]
	turnNumber := 0
	for i, row := range rows {
		if row.Role == "You" {
			turnNumber++
			anchors = append(anchors, workspaceTurnAnchor{
				TurnNumber: turnNumber,
				RowIndex:   i,
				EndRow:     i,
				Prompt:     cleanTurnScrubberExcerpt(row.Text, 120),
			})
			continue
		}
		if len(anchors) == 0 {
			continue
		}
		cur := &anchors[len(anchors)-1]
		cur.EndRow = i
		if row.Status == view.Running || row.Status == view.Stopping {
			cur.Running = true
		}
		if row.Role == "Alva" {
			if reply := cleanTurnScrubberExcerpt(stripTurnMarkdownBrief(row.Text), 180); reply != "" {
				cur.Reply = reply
			}
		}
	}
	s.anchors = anchors
	s.ticks = sampleTurnScrubberTicks(anchors, turnScrubberMaxTicks)
	if s.hoveredIdx >= len(s.ticks) {
		s.hoveredIdx = -1
		s.hasHoverY = false
	}
	if len(s.ticks) < 2 {
		s.hoveredIdx = -1
		s.hasHoverY = false
		s.dragging = false
		s.lastJumpedIdx = -1
	}
}

func sampleTurnScrubberTicks(anchors []workspaceTurnAnchor, limit int) []workspaceTurnAnchor {
	if len(anchors) <= limit || limit < 2 {
		return anchors
	}
	sampled := make([]workspaceTurnAnchor, limit)
	last := len(anchors) - 1
	for i := 0; i < limit; i++ {
		idx := i * last / (limit - 1)
		sampled[i] = anchors[idx]
	}
	return sampled
}

func turnScrubberTickStep(count int) float32 {
	switch {
	case count > 26:
		return 7.5
	case count > 18:
		return 9
	default:
		return 11
	}
}

func turnScrubberTickCenterY(idx int, step float32) float32 {
	return turnScrubberPadY + float32(idx)*step + step/2
}

func turnScrubberIndexAtY(y float32, count int, step float32) int {
	if count <= 0 {
		return -1
	}
	idx := int(math.Floor(float64((y - turnScrubberPadY) / step)))
	if idx < 0 {
		return 0
	}
	if idx >= count {
		return count - 1
	}
	return idx
}

func (p *NativePage) jumpToTurnScrubberIndex(idx int) {
	s := &p.turnScrubber
	if idx < 0 || idx >= len(s.ticks) {
		return
	}
	target := s.ticks[idx]
	if target.RowIndex < 0 || target.RowIndex >= len(p.model.Messages) {
		return
	}
	p.chat.ScrollToRowStart(target.RowIndex)
	s.lastJumpedIdx = idx
}

// buildWorkspaceTurnScrubber renders a minimalist right-edge tick-mark rail
// (Codex / Alma style) when a conversation has at least three turns. Hovering
// magnifies nearby ticks and reveals a floating turn preview card; clicking or
// dragging scrubs directly to each turn.
func (p *NativePage) buildWorkspaceTurnScrubber(c *ui.Context) {
	s := &p.turnScrubber
	if len(s.ticks) < 3 {
		return
	}
	stageBounds := s.stage.Bounds(c)
	if stageBounds.W > 0 && stageBounds.W < 420 {
		return
	}
	t := c.Theme()
	step := turnScrubberTickStep(len(s.ticks))
	railHeight := turnScrubberPadY*2 + float32(len(s.ticks))*step
	visFirst, visLast := p.chat.VisibleRows()

	ui.Box(c.Key("turn-scrubber-layer")).Absolute().Top(0).Bottom(0).Left(0).Right(0).PassThrough().Children(func() {
		var railHovered bool
		// Right-edge vertically centered tick rail, tucked into the conversation
		// card's right margin gutter so idle ticks never overlap message bubbles.
		ui.Column(c.Key("turn-scrubber-rail-wrap")).Absolute().Top(0).Bottom(0).Right(-18).
			Justify(ui.Center).AlignItems(ui.End).PassThrough().Children(func() {
			rail := ui.Box(c.Key("turn-scrubber-rail")).
				Label("Conversation turn scrubber").
				Role(ui.RoleSlider).
				Width(turnScrubberRailWidth).Height(railHeight).
				Cursor(ui.CursorPointer).
				Bind(&s.rail)
			railHovered = rail.Hovered()
			if !railHovered && !s.cardHovered && !s.dragging {
				s.hoveredIdx = -1
				s.hasHoverY = false
			}

			rail.HandleInput(func(ev ui.InputEvent) bool {
				switch ev.Kind {
				case ui.InputPointerMove:
					idx := turnScrubberIndexAtY(ev.Y, len(s.ticks), step)
					s.hoverY = ev.Y
					s.hasHoverY = true
					s.hoveredIdx = idx
					if s.dragging && ev.Button == 0 {
						if idx != s.lastJumpedIdx {
							p.jumpToTurnScrubberIndex(idx)
						}
						return true
					}
					return false
				case ui.InputPointerDown:
					if ev.Button != 0 {
						return false
					}
					idx := turnScrubberIndexAtY(ev.Y, len(s.ticks), step)
					s.dragging = true
					s.hoverY = ev.Y
					s.hasHoverY = true
					s.hoveredIdx = idx
					p.jumpToTurnScrubberIndex(idx)
					return true
				case ui.InputPointerUp:
					if ev.Button == 0 && s.dragging {
						s.dragging = false
						return true
					}
				}
				return false
			})

			rail.Draw(func(painter *ui.Painter, bounds ui.Rect) {
				activeMagnify := (railHovered || s.dragging || s.cardHovered) && s.hoveredIdx >= 0
				focusY := s.hoverY
				if !s.hasHoverY && s.hoveredIdx >= 0 {
					focusY = turnScrubberTickCenterY(s.hoveredIdx, step)
				}
				for i, anchor := range s.ticks {
					cy := turnScrubberTickCenterY(i, step)
					inView := visLast >= visFirst && anchor.EndRow >= visFirst && anchor.RowIndex <= visLast

					w := float32(6)
					h := float32(1.5)
					col := t.TextMuted.Alpha(.18)
					if t.Dark {
						col = t.TextMuted.Alpha(.24)
					}
					if inView {
						w = 10
						col = t.Text.Alpha(.48)
						if t.Dark {
							col = t.Text.Alpha(.52)
						}
					}

					if activeMagnify {
						dist := float32(math.Abs(float64(cy-focusY))) / step
						switch {
						case i == s.hoveredIdx || dist < 0.45:
							w = 22
							h = 2.5
							col = t.Text
							if s.dragging {
								col = t.Accent
							}
						case dist < 1.45:
							w = 16
							h = 2
							col = t.Text.Alpha(.55)
						case dist < 2.45:
							w = 12.5
							h = 2
							col = t.Text.Alpha(.40)
						default:
							w = 9
							h = 2
						}
					}

					x := bounds.X + bounds.W - 4 - w
					y := bounds.Y + cy - h/2
					painter.Fill(ui.Rect{X: x, Y: y, W: w, H: h}, col, h/2)
				}
			})
		})

		// Floating preview card positioned beside the hovered / scrubbed tick.
		if s.hoveredIdx >= 0 && s.hoveredIdx < len(s.ticks) {
			anchor := s.ticks[s.hoveredIdx]
			railBounds := s.rail.Bounds(c)
			tickTopInStage := float32(0)
			if stageBounds.H > 0 && railBounds.H > 0 {
				tickYInWindow := railBounds.Y + turnScrubberTickCenterY(s.hoveredIdx, step)
				tickTopInStage = tickYInWindow - stageBounds.Y - turnScrubberCardHeight/2
				maxTop := stageBounds.H - turnScrubberCardHeight - 12
				if maxTop < 8 {
					maxTop = 8
				}
				if tickTopInStage < 8 {
					tickTopInStage = 8
				} else if tickTopInStage > maxTop {
					tickTopInStage = maxTop
				}
			} else {
				tickTopInStage = 24
			}

			pal := theme.For(t.Dark)
			shadow := pal.Popup
			shadowCol := ui.Color{R: shadow.Color.R, G: shadow.Color.G, B: shadow.Color.B, A: shadow.Color.A}
			cardWidth := turnScrubberCardWidth
			if stageBounds.W > 0 && cardWidth > stageBounds.W-64 {
				cardWidth = max(200, stageBounds.W-64)
			}

			card := ui.ButtonBase(c.Key("turn-scrubber-preview")).
				Label(fmt.Sprintf("Jump to turn %d", anchor.TurnNumber)).
				Absolute().Top(tickTopInStage).Right(turnScrubberRailWidth - 2).
				Width(cardWidth).
				Padding(12, 14).Gap(6).
				Radius(theme.RadiusCard).
				Background(t.Surface).
				Shadow(shadow.X, shadow.Y, shadow.Blur, shadow.Spread, shadowCol).
				FocusRing(false).
				OnClick(func() { p.jumpToTurnScrubberIndex(s.hoveredIdx) })
			s.cardHovered = card.Hovered()
			card.DrawOver(func(painter *ui.Painter, bounds ui.Rect) {
				painter.Stroke(bounds, t.Border.Alpha(.85), theme.RadiusCard, 1)
			})
			card.Children(func() {
				ui.Column(c).FillWidth().MinWidth(0).Gap(5).Children(func() {
					ui.Row(c).FillWidth().MinWidth(0).Gap(8).AlignItems(ui.Center).Children(func() {
						prompt := anchor.Prompt
						if prompt == "" {
							prompt = fmt.Sprintf("第 %d 轮提问", anchor.TurnNumber)
						}
						ui.Text(c, prompt).
							FontSize(13).FontWeight(600).LineHeight(1.35).
							TextColor(t.Text).SingleLine().Grow(1).MinWidth(0)
						ui.Text(c, fmt.Sprintf("%d/%d", anchor.TurnNumber, len(s.anchors))).
							FontSize(11).LineHeight(1.3).TextColor(t.TextMuted).Shrink(0)
					})
					reply := anchor.Reply
					if reply == "" && anchor.Running {
						reply = "正在回复…"
					}
					if reply != "" {
						ui.Text(c, truncateRunesEllipsis(reply, 76)).
							FontSize(12).LineHeight(1.45).
							TextColor(t.TextMuted).Wrap().MinWidth(0)
					}
				})
			})
		} else {
			s.cardHovered = false
		}
	})
}

func cleanTurnScrubberExcerpt(text string, maxRunes int) string {
	fields := strings.Fields(text)
	if len(fields) == 0 {
		return ""
	}
	return truncateRunesEllipsis(strings.Join(fields, " "), maxRunes)
}

func stripTurnMarkdownBrief(text string) string {
	if text == "" {
		return ""
	}
	var out strings.Builder
	inFence := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "```") {
			inFence = !inFence
			continue
		}
		if inFence || trimmed == "" {
			continue
		}
		trimmed = strings.TrimLeft(trimmed, "#>-*• ")
		trimmed = strings.ReplaceAll(trimmed, "**", "")
		trimmed = strings.ReplaceAll(trimmed, "`", "")
		if trimmed == "" {
			continue
		}
		if out.Len() > 0 {
			out.WriteByte(' ')
		}
		out.WriteString(trimmed)
		if out.Len() > 360 {
			break
		}
	}
	return out.String()
}

func truncateRunesEllipsis(s string, maxRunes int) string {
	if maxRunes <= 0 || utf8.RuneCountInString(s) <= maxRunes {
		return s
	}
	var b strings.Builder
	count := 0
	for _, r := range s {
		if count >= maxRunes-1 {
			break
		}
		b.WriteRune(r)
		count++
	}
	b.WriteRune('…')
	return b.String()
}
