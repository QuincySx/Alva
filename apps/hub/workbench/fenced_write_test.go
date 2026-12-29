package workbench

import (
	"errors"
	"testing"
	"time"
)

func TestFencedWriteRejectsPGIDDrift(t *testing.T) {
	written := ""
	err := FencedWrite(4200, 4200, []byte("continue\n"), func(b []byte) error {
		written = string(b)
		return nil
	})
	if err != nil || written != "continue\n" {
		t.Fatalf("expected fenced write to succeed when pgid matches: err=%v written=%q", err, written)
	}

	called := false
	err = FencedWrite(4200, 9999, []byte("rm -rf /"), func(b []byte) error {
		called = true
		return nil
	})
	if !errors.Is(err, ErrForegroundPGIDMismatch) || called {
		t.Fatalf("expected ErrForegroundPGIDMismatch without calling writeFn, got err=%v called=%v", err, called)
	}
}

func TestParseOSC7501AndTieredTUIIdle(t *testing.T) {
	chunk := "normal output\x1b]7501;state=working;progress=45;summary=Running tests\a...more\x1b]7501;state=permission;summary=Approve git push\x1b\\"
	st, ok := ParseOSC7501(chunk)
	if !ok || st.State != ProgramStatePermission || st.Summary != "Approve git push" {
		t.Fatalf("unexpected OSC 7501 parse: ok=%v st=%+v", ok, st)
	}

	if v := EvaluateTUIIdle(TUIIdleEvidence{OSCStatus: st}); v != TUIIdleBlocked {
		t.Fatalf("expected blocked for permission state, got %q", v)
	}
	if v := EvaluateTUIIdle(TUIIdleEvidence{OSCStatus: ProgramStatus{State: ProgramStateIdle}, ComposerHoldsDraft: true}); v != TUIIdlePending {
		t.Fatalf("expected pending when composer holds unsent draft, got %q", v)
	}
	if v := EvaluateTUIIdle(TUIIdleEvidence{OSCStatus: ProgramStatus{State: ProgramStateIdle}}); v != TUIIdleReadyStrong {
		t.Fatalf("expected ready-strong for OSC idle, got %q", v)
	}
	if v := EvaluateTUIIdle(TUIIdleEvidence{QuietFor: 2 * time.Second, CommandPainted: false}); v != TUIIdlePending {
		t.Fatalf("must not report ready on silence alone without CommandPainted, got %q", v)
	}
	if v := EvaluateTUIIdle(TUIIdleEvidence{QuietFor: 2 * time.Second, CommandPainted: true}); v != TUIIdleReadyWeak {
		t.Fatalf("expected ready-weak when painted and quiet, got %q", v)
	}
}
