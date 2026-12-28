package hubtui

import (
	"bytes"
	"strings"
	"unicode"
	"unicode/utf8"
)

type tuiKey struct {
	name, text string
}

func (k tuiKey) local() bool { return k.name == "Blur" || k.name == "Release" }
func (k tuiKey) enter() bool { return k.name == "Enter" || k.name == "Raw" && k.text == "\n" }

type tuiDecoder struct {
	pending []byte
	paste   bool
	invalid bool
}

var tuiControls = map[byte]string{
	9: "Tab", 13: "Enter", 27: "Escape", 29: "Release", 127: "Backspace",
}

var tuiEscapes = map[string]string{
	"\x1b[A": "Up", "\x1b[B": "Down", "\x1b[C": "Right", "\x1b[D": "Left",
	"\x1bOA": "Up", "\x1bOB": "Down", "\x1bOC": "Right", "\x1bOD": "Left",
	"\x1b[H": "Home", "\x1bOH": "Home", "\x1b[F": "End", "\x1bOF": "End",
	"\x1b[1~": "Home", "\x1b[2~": "Insert", "\x1b[3~": "Delete", "\x1b[4~": "End",
	"\x1b[5~": "PageUp", "\x1b[6~": "PageDown", "\x1b[7~": "Home", "\x1b[8~": "End",
	"\x1bOP": "F1", "\x1bOQ": "F2", "\x1bOR": "F3", "\x1bOS": "F4",
	"\x1b[11~": "F1", "\x1b[12~": "F2", "\x1b[13~": "F3", "\x1b[14~": "F4",
	"\x1b[15~": "F5", "\x1b[17~": "F6", "\x1b[18~": "F7", "\x1b[19~": "F8",
	"\x1b[20~": "F9", "\x1b[21~": "F10", "\x1b[23~": "F11", "\x1b[24~": "F12",
	"\x1b[Z": "BackTab", "\x1b[O": "Blur",
}

func unsafePaste(r rune) bool {
	return r != '\n' && r != '\r' && r != '\t' && unicode.IsControl(r)
}

// An empty read after the poll interval disambiguates a standalone Esc.
// Paste stays a single event, even across multiple tty reads.
func (d *tuiDecoder) feed(data []byte) []tuiKey {
	d.pending = append(d.pending, data...)
	var keys []tuiKey
	for len(d.pending) > 0 {
		p := d.pending
		if d.paste {
			const end = "\x1b[201~"
			const limit = (16 << 10) - 12
			n := bytes.Index(p, []byte(end))
			if i := bytes.Index(p, []byte("\x1b[O")); i >= 0 && (n < 0 || i < n) {
				keys = append(keys, tuiKey{name: "Blur"})
				d.invalid, d.pending = true, p[i+3:]
				continue
			}
			if n < 0 {
				if len(p) > limit+len(end) {
					d.invalid = true
					d.pending = p[len(p)-len(end):]
				}
				break
			}
			text := string(p[:n])
			key := tuiKey{name: "Paste", text: text}
			if d.invalid || n > limit || !utf8.ValidString(text) || strings.IndexFunc(text, unsafePaste) >= 0 {
				key = tuiKey{name: "InvalidPaste"}
			}
			keys = append(keys, key)
			d.pending, d.paste, d.invalid = p[n+len(end):], false, false
			continue
		}
		if p[0] == 27 && len(p) == 1 && len(data) > 0 {
			break
		}
		if p[0] == 27 && len(p) > 1 && (p[1] == '[' || p[1] == 'O') {
			n := 2
			for n < len(p) && p[n] >= 0x20 && p[n] < 0x40 {
				n++
			}
			if n == len(p) && len(p) <= 64 {
				break
			}
			if n < len(p) && p[n] >= 0x40 && p[n] <= 0x7e {
				seq := string(p[:n+1])
				d.pending = p[n+1:]
				switch {
				case seq == "\x1b[200~":
					d.paste = true
				case tuiEscapes[seq] != "":
					keys = append(keys, tuiKey{name: tuiEscapes[seq]})
				case seq != "\x1b[I" && seq != "\x1b[201~":
					// Retain modified function and navigation keys.
					keys = append(keys, tuiKey{name: "Raw", text: seq})
				}
				continue
			}
		}
		if p[0] < 32 || p[0] == 127 {
			key := tuiKey{name: tuiControls[p[0]]}
			if key.name == "" {
				key = tuiKey{name: "Raw", text: string(p[:1])}
			}
			keys = append(keys, key)
			d.pending = p[1:]
			continue
		}
		// Keep contiguous text together and retain any split UTF-8 rune.
		if !utf8.FullRune(p) {
			break
		}
		n := 0
		for n < len(p) && utf8.FullRune(p[n:]) {
			r, size := utf8.DecodeRune(p[n:])
			if unicode.IsControl(r) || r == utf8.RuneError && size == 1 {
				if n == 0 {
					d.pending = p[size:]
				}
				break
			}
			n += size
		}
		if n > 0 {
			keys = append(keys, tuiKey{text: string(p[:n])})
			d.pending = p[n:]
		}
	}
	return keys
}
