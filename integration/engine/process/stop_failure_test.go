// INPUT: testing, the package's own vendor/app-server/Pi RPC fixture subprocesses and cancellable contexts
// OUTPUT: Regressions that a Stop is a cancelled outcome saying only 已停止, the adapter time limit says why it stopped, and a real failure is one short Chinese line with the exit code
// POS: [integration / native external-engine adapter tests] User-facing terminal wording for Codex/Claude/Pi without real CLIs or accounts
package process

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/integration/engine"
)

// developerWording are phrases the conversation must never show.
var developerWording = []string{"journal", "inspect", "failed or was stopped", "app-server", "RPC"}

func terminalPair(t *testing.T, events []engine.Event) (engine.Event, engine.Event) {
	t.Helper()
	if len(events) < 2 || events[len(events)-1].Kind != engine.Completed || events[len(events)-2].Kind != engine.Error {
		t.Fatal("run did not end with one fatal Error and Completed", events)
	}
	failure := events[len(events)-2]
	for _, phrase := range developerWording {
		if strings.Contains(failure.Text, phrase) {
			t.Fatalf("terminal line carries developer wording %q: %q", phrase, failure.Text)
		}
	}
	for _, event := range events {
		if event.Kind == engine.ToolEnd && strings.Contains(event.Text, "ended before") {
			t.Fatal("tool closed by the run kept developer wording", event.Text)
		}
	}
	return failure, events[len(events)-1]
}

func TestPrintAdaptersStopIsCancelledAndRealExitSaysWhy(t *testing.T) {
	names := map[string]string{"codex": "Codex", "claude": "Claude Code", "pi": "Pi"}
	for vendor, name := range names {
		t.Run(vendor+"/stop", func(t *testing.T) {
			a, _ := fixtureAdapter(t, vendor, "hang")
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			var events []engine.Event
			var contract engine.StreamContract
			err := a.Execute(ctx, engine.Request{OwnerID: "fixture-owner", Prompt: "fixture", Workspace: t.TempDir()}, func(event engine.Event) error {
				events = append(events, event)
				if event.Kind == engine.Message {
					// The person presses Stop while the process is still alive.
					cancel()
				}
				return contract.Accept(event)
			})
			if err != nil {
				t.Fatal(err)
			}
			failure, completed := terminalPair(t, events)
			if failure.Failure != engine.FailureCancelled || failure.Text != "已停止" || completed.Outcome != engine.Cancelled {
				t.Fatal("a Stop was not a plain cancelled outcome", failure, completed)
			}
		})
		t.Run(vendor+"/exit", func(t *testing.T) {
			a, _ := fixtureAdapter(t, vendor, "nonzero")
			var events []engine.Event
			var contract engine.StreamContract
			err := a.Execute(t.Context(), engine.Request{OwnerID: "fixture-owner", Prompt: "fixture", Workspace: t.TempDir()}, func(event engine.Event) error {
				events = append(events, event)
				return contract.Accept(event)
			})
			if err != nil {
				t.Fatal(err)
			}
			failure, completed := terminalPair(t, events)
			if want := name + " 异常退出（退出码 9）"; failure.Text != want || failure.Failure != engine.FailureExecution || completed.Outcome != engine.Failed {
				t.Fatalf("real exit failure: want %q, got %+v / %+v", want, failure, completed)
			}
			if failure.Reference == nil || !strings.HasPrefix(failure.Reference.URI, "engine-journal://") {
				t.Fatal("failure lost its private journal reference", failure)
			}
		})
	}
	t.Run("codex/native-failure", func(t *testing.T) {
		a, _ := fixtureAdapter(t, "codex", "fatal")
		var events []engine.Event
		if err := a.Execute(t.Context(), engine.Request{OwnerID: "fixture-owner", Prompt: "fixture", Workspace: t.TempDir()}, func(event engine.Event) error {
			events = append(events, event)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		failure, completed := terminalPair(t, events)
		if failure.Text != "Codex 报告这一轮执行失败" || completed.Outcome != engine.Failed {
			t.Fatal("native failure line", failure, completed)
		}
	})
}

func TestAdapterTimeLimitSaysWhyItStopped(t *testing.T) {
	a, _ := fixtureAdapter(t, "codex", "hang")
	a.config.Timeout = time.Second
	var events []engine.Event
	if err := a.Execute(t.Context(), engine.Request{OwnerID: "fixture-owner", Prompt: "fixture", Workspace: t.TempDir()}, func(event engine.Event) error {
		events = append(events, event)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	failure, completed := terminalPair(t, events)
	// Stopped by the limit, not by the person: the line says why and stays
	// visible (it is not a cancellation failure the conversation hides).
	if failure.Text != "Codex 运行超过 1 秒，已自动停止" || failure.Failure != engine.FailureExecution || completed.Outcome != engine.Cancelled {
		t.Fatal("time limit wording", failure, completed)
	}
}

func TestCodexAppServerStopAndExitWording(t *testing.T) {
	t.Run("stop", func(t *testing.T) {
		a, _ := codexAppServerFixture(t, "cancel")
		ready := make(chan struct{})
		finished := make(chan error, 1)
		var events []engine.Event
		go func() {
			finished <- a.Execute(t.Context(), engine.Request{OwnerID: "owner", Workspace: t.TempDir(), Prompt: "prompt"}, func(event engine.Event) error {
				events = append(events, event)
				if event.Kind == engine.PermissionRequest {
					close(ready)
				}
				return nil
			})
		}()
		select {
		case <-ready:
		case <-time.After(3 * time.Second):
			t.Fatal("no native callback")
		}
		if err := a.Cancel(t.Context(), "rpc-native"); err != nil {
			t.Fatal(err)
		}
		if err := <-finished; err != nil {
			t.Fatal(err)
		}
		failure, completed := terminalPair(t, events)
		if failure.Failure != engine.FailureCancelled || failure.Text != "已停止" || completed.Outcome != engine.Cancelled {
			t.Fatal("Codex Stop rendered as a failure", failure, completed)
		}
	})
	t.Run("exit", func(t *testing.T) {
		a, _ := codexAppServerFixture(t, "nonzero")
		var events []engine.Event
		if err := a.Execute(t.Context(), engine.Request{OwnerID: "owner", Workspace: t.TempDir(), Prompt: "prompt"}, func(event engine.Event) error {
			events = append(events, event)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		failure, completed := terminalPair(t, events)
		if failure.Text != "Codex 异常退出（退出码 9）" || failure.Failure != engine.FailureExecution || completed.Outcome != engine.Failed {
			t.Fatal("Codex real exit wording", failure, completed)
		}
	})
}

func TestPiRPCStopSaysOnlyStopped(t *testing.T) {
	a, _, _ := piRPCFixture(t, "approval")
	permission := make(chan string, 1)
	finished := make(chan error, 1)
	var events []engine.Event
	go func() {
		finished <- a.Execute(t.Context(), engine.Request{OwnerID: "owner", Workspace: t.TempDir(), Prompt: "wait for permission"}, func(event engine.Event) error {
			events = append(events, event)
			if event.Kind == engine.PermissionRequest {
				permission <- event.SessionID
			}
			return nil
		})
	}()
	var session string
	select {
	case session = <-permission:
	case <-time.After(5 * time.Second):
		t.Fatal("Pi did not request native permission")
	}
	if err := a.Cancel(t.Context(), session); err != nil {
		t.Fatal(err)
	}
	select {
	case err := <-finished:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Stop did not join")
	}
	failure, completed := terminalPair(t, events)
	if failure.Failure != engine.FailureCancelled || failure.Text != "已停止" || completed.Outcome != engine.Cancelled {
		t.Fatal("Pi Stop rendered as a failure", failure, completed)
	}
}
