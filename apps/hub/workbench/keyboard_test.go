package workbench

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"
)

type keyReceiver struct {
	Client
	run func(context.Context, <-chan []byte, func()) error
}

func (s keyReceiver) Control(ctx context.Context, _ Terminal, input <-chan []byte, onReady func()) error {
	return s.run(ctx, input, onReady)
}

func TestKeyboardForwardsStrokesDuringAttachInOrder(t *testing.T) {
	attached := make(chan struct{})
	closed := make(chan struct{})
	done := errors.New("session ended")
	recv := keyReceiver{run: func(ctx context.Context, input <-chan []byte, onReady func()) error {
		defer close(closed)
		<-attached
		onReady()
		for i := range 512 {
			select {
			case <-ctx.Done():
				return ctx.Err()
			case b := <-input:
				if len(b) != 1 || b[0] != byte(i) {
					return fmt.Errorf("unexpected event %d: %q", i, b)
				}
			}
		}
		return done
	}}
	k := StartInput(t.Context(), recv, Terminal{ID: "vt"})
	buf := []byte{0}
	for i := range 512 {
		buf[0] = byte(i)
		if err := k.Write(buf); err != nil {
			t.Fatal(err)
		}
	}
	select {
	case <-k.Ready():
		t.Fatal("keyboard became ready before the grant")
	default:
	}
	close(attached)
	<-k.Done()
	select {
	case <-k.Ready():
	default:
		t.Fatal("grant was not reported")
	}
	if !errors.Is(k.Wait(), done) || !errors.Is(k.Write([]byte("late")), done) {
		t.Fatal("accepted input after disconnect")
	}
	select {
	case <-closed:
	default:
		t.Fatal("Wait returned before the control stream did")
	}
}

func TestKeyboardRejectedHandshake(t *testing.T) {
	busy := errors.New("busy")
	recv := keyReceiver{run: func(context.Context, <-chan []byte, func()) error { return busy }}
	k := StartInput(t.Context(), recv, Terminal{ID: "vt"})
	if err := k.Wait(); !errors.Is(err, busy) {
		t.Fatal(err)
	}
	select {
	case <-k.Ready():
		t.Fatal("denied keyboard became ready")
	default:
	}
}

func TestKeyboardCancelDropsBacklog(t *testing.T) {
	for _, overflow := range []bool{false, true} {
		recv := keyReceiver{run: func(ctx context.Context, _ <-chan []byte, onReady func()) error {
			<-ctx.Done()
			onReady() // late reply after cancellation
			return ctx.Err()
		}}
		k := StartInput(t.Context(), recv, Terminal{ID: "vt"})
		if overflow {
			for i := 0; i < cap(k.input); i++ {
				if err := k.Write([]byte("a")); err != nil {
					t.Fatal(err)
				}
			}
			if err := k.Write([]byte("b")); err == nil {
				t.Fatal("overflow ignored")
			}
		} else {
			k.Cancel()
		}
		if err := k.Write([]byte("\r")); err == nil {
			t.Fatal("accepted Enter after cancellation")
		}
		k.Cancel()
		if err := k.Wait(); err == nil || errors.Is(err, context.Canceled) == overflow {
			t.Fatal("wrong termination", err)
		}
		select {
		case <-k.Ready():
			t.Fatal("revoked keyboard became ready")
		default:
		}
	}
}

func TestKeysAndPaste(t *testing.T) {
	for name, suffix := range map[string]string{"Up": "A", "Down": "B", "Left": "D", "Right": "C", "Home": "H", "End": "F"} {
		if string(Key(name, false)) != "\x1b["+suffix || string(Key(name, true)) != "\x1bO"+suffix {
			t.Error(name)
		}
	}
	for name, want := range map[string]string{"Escape": "\x1b", "Backspace": "\x7f", "Enter": "\r", "Tab": "\t", "Delete": "\x1b[3~", "F1": "\x1bOP", "F12": "\x1b[24~", "unsupported": ""} {
		if string(Key(name, true)) != want || string(Key(name, false)) != want {
			t.Error(name)
		}
	}
	for _, bad := range []string{"first\nsecond", "x\r", "\ttab", "\x1b[201~", "\x03", "\x00", "\xff", strings.Repeat("a", maxStroke)} {
		if b, err := Paste(bad, false); err == nil || b != nil {
			t.Errorf("unsafe unbracketed paste %q", bad)
		}
	}
	if got, err := Paste("原样粘贴", false); err != nil || string(got) != "原样粘贴" {
		t.Fatal(string(got), err)
	}
	if got, err := Paste("foo\r\n中文\t", true); err != nil || string(got) != "\x1b[200~foo\n中文\t\x1b[201~" {
		t.Fatal(string(got), err)
	}
	if b, err := Paste("a\x1b[201~\rb", true); err == nil || b != nil {
		t.Fatal("injected bracketed-paste terminator")
	}
}
