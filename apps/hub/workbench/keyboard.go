package workbench

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"unicode"
	"unicode/utf8"
)

const maxStroke = 16 << 10

// Keyboard owns one control connection for one grant. Events accepted while
// attaching belong to this connection only. Never retry input after a failure.
type Keyboard struct {
	ctx    context.Context
	cancel context.CancelCauseFunc
	input  chan []byte
	ready  chan struct{}
	done   chan struct{}
	err    error
}

func StartInput(ctx context.Context, c Client, target Terminal) *Keyboard {
	ctx, cancel := context.WithCancelCause(ctx)
	k := &Keyboard{
		ctx: ctx, cancel: cancel, input: make(chan []byte, 1024),
		ready: make(chan struct{}), done: make(chan struct{}),
	}
	go func() {
		err := c.Control(ctx, target, k.input, func() {
			if ctx.Err() == nil {
				close(k.ready)
			}
		})
		if err == nil {
			err = errors.New("终端控制已结束")
		}
		cancel(err)
		k.err = context.Cause(ctx)
		close(k.done)
	}()
	return k
}

// Write never blocks the UI on an SSH handshake or on a slow program.
// On overflow revoke the entire grant so a partial command cannot receive
// a later Enter while characters in the middle were silently lost.
func (k *Keyboard) Write(data []byte) error {
	if err := context.Cause(k.ctx); err != nil {
		return err
	}
	if len(data) == 0 {
		return nil
	}
	if len(data) > maxStroke {
		k.cancel(errors.New("终端输入过长，已恢复只读"))
	} else {
		select {
		case k.input <- bytes.Clone(data):
		default:
			k.cancel(errors.New("终端输入积压，已恢复只读，请核对画面"))
		}
	}
	return context.Cause(k.ctx)
}

// Ready closes once the backend grants control. A rejected or canceled
// handshake only closes Done, so callers must watch both channels.
func (k *Keyboard) Ready() <-chan struct{} { return k.ready }
func (k *Keyboard) Cancel()                { k.cancel(nil) }
func (k *Keyboard) Done() <-chan struct{}  { return k.done }
func (k *Keyboard) Wait() error            { <-k.done; return k.err }

var keySequences = map[string]string{
	"Enter": "\r", "Escape": "\x1b", "Tab": "\t", "BackTab": "\x1b[Z", "Backspace": "\x7f",
	"Up": "\x1b[A", "Down": "\x1b[B", "Right": "\x1b[C", "Left": "\x1b[D",
	"Home": "\x1b[H", "End": "\x1b[F", "Insert": "\x1b[2~", "Delete": "\x1b[3~",
	"PageUp": "\x1b[5~", "PageDown": "\x1b[6~",
	"F1": "\x1bOP", "F2": "\x1bOQ", "F3": "\x1bOR", "F4": "\x1bOS",
	"F5": "\x1b[15~", "F6": "\x1b[17~", "F7": "\x1b[18~", "F8": "\x1b[19~",
	"F9": "\x1b[20~", "F10": "\x1b[21~", "F11": "\x1b[23~", "F12": "\x1b[24~",
}

func Key(name string, application bool) []byte {
	seq := keySequences[name]
	if application {
		switch name {
		case "Up", "Down", "Left", "Right", "Home", "End":
			seq = "\x1bO" + seq[2:]
		}
	}
	return []byte(seq)
}

// Paste never synthesizes a submit. Multi-line text and tabs are only
// admitted if the application has requested bracketed paste.
func Paste(text string, bracketed bool) ([]byte, error) {
	if len(text) > maxStroke-12 || !utf8.ValidString(text) {
		return nil, errors.New("粘贴内容过长或编码无效")
	}
	if text == "" {
		return nil, nil
	}
	for _, r := range text {
		if r == '\n' || r == '\r' || r == '\t' {
			if !bracketed {
				return nil, errors.New("当前终端不支持粘贴多行或制表符")
			}
		} else if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
			return nil, errors.New("粘贴内容含控制字符")
		}
	}
	if bracketed {
		text = strings.ReplaceAll(strings.ReplaceAll(text, "\r\n", "\n"), "\r", "\n")
		return []byte("\x1b[200~" + text + "\x1b[201~"), nil
	}
	return []byte(text), nil
}
