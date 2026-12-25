//go:build desktop

package hubdesktop

import (
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/hub/workbench"
	"github.com/egoist/mygo/ui"
)

// Text comes from the keyboard layout or IME. Encode only special keys
// and control chords here, independently of the keyboard layout.
var terminalKeys = map[ui.Key]string{
	ui.KeyEnter: "Enter", ui.KeyEscape: "Escape", ui.KeyTab: "Tab", ui.KeyBackspace: "Backspace",
	ui.KeyUp: "Up", ui.KeyDown: "Down", ui.KeyLeft: "Left", ui.KeyRight: "Right",
	ui.KeyHome: "Home", ui.KeyEnd: "End", ui.KeyInsert: "Insert", ui.KeyDelete: "Delete",
	ui.KeyPageUp: "PageUp", ui.KeyPageDown: "PageDown",
	ui.KeyF1: "F1", ui.KeyF2: "F2", ui.KeyF3: "F3", ui.KeyF4: "F4", ui.KeyF5: "F5", ui.KeyF6: "F6",
	ui.KeyF7: "F7", ui.KeyF8: "F8", ui.KeyF9: "F9", ui.KeyF10: "F10", ui.KeyF11: "F11", ui.KeyF12: "F12",
}

func terminalKey(ev ui.InputEvent, application bool) []byte {
	if ev.Mods&ui.Ctrl != 0 && ev.Mods&ui.Alt == 0 {
		if ev.Key >= ui.KeyA && ev.Key <= ui.KeyZ {
			return []byte{byte(ev.Key-ui.KeyA) + 1}
		}
		switch ev.Key {
		case ui.KeySpace, ui.Key2:
			return []byte{0}
		case ui.KeyBracketLeft, ui.Key3:
			return []byte{0x1b}
		case ui.KeyBackslash, ui.Key4:
			return []byte{0x1c}
		case ui.KeyBracketRight, ui.Key5:
			return []byte{0x1d}
		case ui.Key6:
			return []byte{0x1e}
		case ui.KeyMinus, ui.KeySlash, ui.Key7:
			return []byte{0x1f}
		case ui.Key8:
			return []byte{0x7f}
		}
	}
	if ev.Key == ui.KeySpace && ev.Mods&^ui.Shift == 0 {
		return []byte{' '}
	}
	name := terminalKeys[ev.Key]
	if ev.Key == ui.KeyTab && ev.Mods&ui.Shift != 0 {
		name = "BackTab"
	}
	return workbench.Key(name, application)
}

func (v *terminalView) handleInput(p *NativePage, k *workbench.Keyboard, services ui.Services, ev ui.InputEvent) bool {
	if v.input != k || !p.terminalFocused(v) {
		return false
	}
	var data []byte
	paste := false
	switch ev.Kind {
	case ui.InputCompose:
		v.preedit, v.preeditCaret, v.sentKey = ev.Text, ev.Caret, ui.KeyUnknown
		return true
	case ui.InputText:
		v.preedit, v.preeditCaret = "", 0
		// Some platforms deliver text after the key already sent, for
		// example Space. An IME commit may also arrive without a key.
		if v.sentKey != ui.KeyUnknown || strings.IndexFunc(ev.Text, unicode.IsControl) >= 0 {
			return true
		}
		data = []byte(ev.Text)
	case ui.InputCommand:
		if ev.Text != "paste" && ev.Text != "pasteAndMatchStyle" {
			return false
		}
		paste = true
	case ui.InputKeyUp:
		if ev.Key == v.sentKey {
			v.sentKey = ui.KeyUnknown
		}
		return false
	case ui.InputKeyDown:
		v.sentKey = ui.KeyUnknown
		// TextCaret has no editor to consume candidate selection keys.
		// Enter, Space and arrows during preedit belong to the IME.
		if v.preedit != "" && ev.Mods&(ui.Ctrl|ui.Super) == 0 {
			return true
		}
		if ev.Key == ui.KeyV && (ev.Mods == ui.Super || ev.Mods == ui.Ctrl|ui.Shift) {
			paste = true
		} else if ev.Mods&ui.Super != 0 {
			return false
		} else {
			data = terminalKey(ev, v.screen.ApplicationCursor || v.applicationCursor)
			if len(data) == 0 {
				return false
			}
		}
		v.sentKey = ev.Key
	default:
		return false
	}
	if paste {
		var err error
		data, err = workbench.Paste(services.ReadClipboard(), v.screen.BracketedPaste)
		if err != nil {
			// Do not let a subsequent Enter submit a partial command.
			v.release()
			v.problem = err.Error()
			return true
		}
	}
	if len(data) > 0 {
		v.history = terminalHistory{}
		v.follow = true
	}
	v.problem = ""
	if err := k.Write(data); err != nil {
		v.release()
		v.problem = err.Error()
	}
	return true
}
