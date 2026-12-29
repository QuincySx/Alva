package workbench

import (
	"errors"
	"testing"
	"time"
)

func TestFencedHerdrWrite(t *testing.T) {
	const validID = "core-1/4200/t1/1700000000000/9001"

	cases := []struct {
		name               string
		expectedIdentity   string
		expectedForeground string
		live               HerdrTerminalSnapshot
		wantErr            error
		wantWrite          bool
	}{
		{
			name:               "allows matching live claude terminal",
			expectedIdentity:   validID,
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "claude",
			},
			wantWrite: true,
		},
		{
			name:               "allows matching codex via full path",
			expectedIdentity:   validID,
			expectedForeground: "/opt/homebrew/bin/codex",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "/usr/local/bin/codex",
			},
			wantWrite: true,
		},
		{
			name:               "allows non-shell child runtime under default policy",
			expectedIdentity:   validID,
			expectedForeground: "pi",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "node",
			},
			wantWrite: true,
		},
		{
			name:               "allows explicit interactive shell expectation",
			expectedIdentity:   validID,
			expectedForeground: "zsh",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "/bin/zsh",
			},
			wantWrite: true,
		},
		{
			name:               "allows identity-only fence when expected foreground is empty",
			expectedIdentity:   validID,
			expectedForeground: "",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "",
			},
			wantWrite: true,
		},
		{
			name:               "refuses exited terminal",
			expectedIdentity:   validID,
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "exited",
				ForegroundName: "claude",
			},
			wantErr: ErrHerdrTerminalNotLive,
		},
		{
			name:               "refuses empty state",
			expectedIdentity:   validID,
			expectedForeground: "codex",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "",
				ForegroundName: "codex",
			},
			wantErr: ErrHerdrTerminalNotLive,
		},
		{
			name:               "refuses identity mismatch",
			expectedIdentity:   validID,
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       "core-1/4200/t1/1700000009999/9999",
				State:          "live",
				ForegroundName: "claude",
			},
			wantErr: ErrHerdrIdentityMismatch,
		},
		{
			name:               "refuses empty expected identity",
			expectedIdentity:   "",
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "claude",
			},
			wantErr: ErrHerdrIdentityMismatch,
		},
		{
			name:               "refuses empty foreground when agent CLI expected",
			expectedIdentity:   validID,
			expectedForeground: "opencode",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "",
			},
			wantErr: ErrHerdrForegroundMismatch,
		},
		{
			name:               "refuses fallback from claude to zsh",
			expectedIdentity:   validID,
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "zsh",
			},
			wantErr: ErrHerdrShellFallback,
		},
		{
			name:               "refuses fallback from codex to login -zsh",
			expectedIdentity:   validID,
			expectedForeground: "codex",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "-zsh",
			},
			wantErr: ErrHerdrShellFallback,
		},
		{
			name:               "refuses fallback from pi to /bin/bash",
			expectedIdentity:   validID,
			expectedForeground: "pi",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "/bin/bash",
			},
			wantErr: ErrHerdrShellFallback,
		},
		{
			name:               "refuses fallback from opencode to sh",
			expectedIdentity:   validID,
			expectedForeground: "opencode",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "/bin/sh",
			},
			wantErr: ErrHerdrShellFallback,
		},
		{
			name:               "refuses fallback from claude to fish",
			expectedIdentity:   validID,
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "fish",
			},
			wantErr: ErrHerdrShellFallback,
		},
		{
			name:               "refuses fallback from codex to nu",
			expectedIdentity:   validID,
			expectedForeground: "codex",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: "nu",
			},
			wantErr: ErrHerdrShellFallback,
		},
		{
			name:               "refuses fallback from claude to pwsh.exe",
			expectedIdentity:   validID,
			expectedForeground: "claude",
			live: HerdrTerminalSnapshot{
				Identity:       validID,
				State:          "live",
				ForegroundName: `C:\Program Files\PowerShell\7\pwsh.exe`,
			},
			wantErr: ErrHerdrShellFallback,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			var written string
			err := FencedHerdrWrite(tc.expectedIdentity, tc.expectedForeground, tc.live, []byte("continue\n"), func(b []byte) error {
				called = true
				written = string(b)
				return nil
			})
			if tc.wantErr != nil {
				if !errors.Is(err, tc.wantErr) {
					t.Fatalf("expected error %v, got %v", tc.wantErr, err)
				}
				if called {
					t.Fatal("writeFn must not be called when fence refuses")
				}
				return
			}
			if err != nil {
				t.Fatalf("unexpected error: %v", err)
			}
			if !called || written != "continue\n" {
				t.Fatalf("expected writeFn called with payload, called=%v written=%q", called, written)
			}
		})
	}

	t.Run("nil write callback rejected after checks pass", func(t *testing.T) {
		err := FencedHerdrWrite(validID, "claude", HerdrTerminalSnapshot{
			Identity:       validID,
			State:          "live",
			ForegroundName: "claude",
		}, []byte("hi"), nil)
		if err == nil {
			t.Fatal("expected error for nil writeFn")
		}
	})
}

func TestHerdrFencePolicyOptionsAndTerminalAdapter(t *testing.T) {
	term := Terminal{
		ID:       "t1",
		CoreName: "alva-demo",
		Title:    "Claude Code",
		Status:   "idle",
		Identity: "core/12/t1/1700000000/42",
	}
	snap := HerdrSnapshotFromTerminal(term, "live", "node", "Claude Code — idle")

	strict := DefaultHerdrFencePolicy()
	strict.RequireExactForeground = true
	if err := strict.Check(term.Identity, "claude", snap); !errors.Is(err, ErrHerdrForegroundMismatch) {
		t.Fatalf("expected ErrHerdrForegroundMismatch under RequireExactForeground, got %v", err)
	}

	custom := HerdrFencePolicy{
		InteractiveShells:     []string{"tcsh"},
		RejectEmptyForeground: true,
	}
	snap.ForegroundName = "/bin/tcsh"
	if err := custom.Check(term.Identity, "claude", snap); !errors.Is(err, ErrHerdrShellFallback) {
		t.Fatalf("expected ErrHerdrShellFallback for custom shell tcsh, got %v", err)
	}
	if !custom.IsInteractiveShell("-tcsh") {
		t.Fatal("expected -tcsh to match custom shell list")
	}
}

func TestEvaluateHerdrIdle(t *testing.T) {
	cases := []struct {
		name            string
		live            HerdrTerminalSnapshot
		vtChunk         string
		quietFor        time.Duration
		overlayBlocking bool
		holdsDraft      bool
		want            TUIIdleVerdict
	}{
		{
			name: "non-live terminal is blocked even if stale status says idle",
			live: HerdrTerminalSnapshot{
				State:       "exited",
				StatusState: "idle",
			},
			want: TUIIdleBlocked,
		},
		{
			name: "native herdr idle state yields ready-strong",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "idle",
			},
			want: TUIIdleReadyStrong,
		},
		{
			name: "native herdr working state yields working",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "working",
			},
			want: TUIIdleWorking,
		},
		{
			name: "native herdr blocked state yields blocked",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "blocked",
			},
			want: TUIIdleBlocked,
		},
		{
			name: "OSC 7501 permission overrides stale herdr idle",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "idle",
			},
			vtChunk: "log...\x1b]7501;state=permission;summary=Approve git push\a",
			want:    TUIIdleBlocked,
		},
		{
			name: "OSC 7501 working overrides stale herdr idle",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "idle",
			},
			vtChunk: "\x1b]7501;state=working;progress=60\x1b\\",
			want:    TUIIdleWorking,
		},
		{
			name: "herdr working overrides stale OSC idle",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "working",
			},
			vtChunk: "\x1b]7501;state=idle\a",
			want:    TUIIdleWorking,
		},
		{
			name: "OSC 7501 idle promotes unknown herdr live state to ready-strong",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "live",
			},
			vtChunk: "\x1b]7501;state=idle;summary=Done\x1b\\",
			want:    TUIIdleReadyStrong,
		},
		{
			name: "explicit idle StatusTitle yields ready-strong",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "live",
				StatusTitle: "Claude Code — Ready",
			},
			want: TUIIdleReadyStrong,
		},
		{
			name: "working spinner in StatusTitle prevents false ready",
			live: HerdrTerminalSnapshot{
				State:          "live",
				StatusState:    "live",
				StatusTitle:    "⠋ Thinking...",
				CommandPainted: true,
			},
			quietFor: 3 * time.Second,
			want:     TUIIdleWorking,
		},
		{
			name: "approval prompt in StatusTitle yields blocked",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusTitle: "Approve command execution",
			},
			want: TUIIdleBlocked,
		},
		{
			name: "overlay blocking vetoes strong idle",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "idle",
			},
			overlayBlocking: true,
			want:            TUIIdlePending,
		},
		{
			name: "unsent user draft vetoes strong idle",
			live: HerdrTerminalSnapshot{
				State:       "live",
				StatusState: "idle",
			},
			holdsDraft: true,
			want:       TUIIdlePending,
		},
		{
			name: "silence alone without painted command UI remains pending",
			live: HerdrTerminalSnapshot{
				State:          "live",
				StatusState:    "live",
				StatusTitle:    "Claude Code",
				CommandPainted: false,
			},
			quietFor: 5 * time.Second,
			want:     TUIIdlePending,
		},
		{
			name: "painted command UI below min quiescence remains pending",
			live: HerdrTerminalSnapshot{
				State:          "live",
				StatusState:    "live",
				CommandPainted: true,
			},
			quietFor: 500 * time.Millisecond,
			want:     TUIIdlePending,
		},
		{
			name: "painted command UI meeting quiescence yields ready-weak",
			live: HerdrTerminalSnapshot{
				State:          "live",
				StatusState:    "live",
				CommandPainted: true,
			},
			quietFor: 2 * time.Second,
			want:     TUIIdleReadyWeak,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := EvaluateHerdrIdle(tc.live, tc.vtChunk, tc.quietFor, tc.overlayBlocking, tc.holdsDraft)
			if got != tc.want {
				t.Fatalf("EvaluateHerdrIdle() = %q, want %q", got, tc.want)
			}
		})
	}
}
