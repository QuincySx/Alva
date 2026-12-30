package product

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestBotRequestCheckUsesOnlyTheNextLiveBoundary(t *testing.T) {
	for _, mode := range []string{"answer", "cancel", "exit", "exit-before", "timeout", "close"} {
		t.Run(mode, func(t *testing.T) {
			var h botSplitChat
			defer h.close()
			key := reviewTeam{lead: "lead", team: "team"}
			owner := reviewOwner{key, "red", "session", "task", "turn", "exec"}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			ready := make(chan struct{})
			done := make(chan struct{})
			wait := 3 * time.Second
			if mode == "timeout" {
				wait = 10 * time.Millisecond
			}
			var page reviewPage
			var err error
			go func() {
				defer close(done)
				page, err = h.request(ctx, owner, "which code?", wait, func() bool { close(ready); return mode != "exit-before" })
			}()
			<-ready
			if h.nextQuestion("other", "session", "exec") != "" || h.nextQuestion("team", "other", "exec") != "" || h.nextQuestion("team", "session", "new") != "" {
				t.Error("question crossed execution boundary")
			}
			switch mode {
			case "close":
				h.close()
			case "cancel":
				cancel()
			case "exit":
				h.workerExited(owner.execution)
			case "answer":
				if _, e := h.request(ctx, owner, "new", time.Second, func() bool { return true }); e == nil {
					t.Error("overwrote question")
				}
				worker := workerReview{native: "n", session: "session", team: "team", execution: "exec", split: &h}
				rt := abi.RuntimeContext{InvocationSessionID: "n"}
				req := abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "read sheet")}}
				if e := worker.BeforeModel(ctx, rt, &req); e != nil || len(req.Messages) != 2 || req.Messages[0].Text() != "read sheet" || req.Messages[1].Role != wire.RoleSystem || !strings.Contains(req.Messages[1].Text(), "which code?") {
					t.Fatal("wrong prompt", e, req.Messages)
				}
				answer := make(chan workerGuidance, 1)
				go func() { a, _ := h.checkIn(ctx, owner, "red", "sample-71", time.Second, nil); answer <- a }()
				<-done
				if err != nil || len(page.Checks) != 1 || page.Checks[0].Body != "sample-71" || page.Status != "pending" {
					t.Fatal(page, err)
				}
				live, e := h.request(ctx, owner, "second", time.Second, func() bool { return true })
				if e != nil || len(live.Checks) != 1 || live.Checks[0] != page.Checks[0] {
					t.Fatal("live brief lost")
				}
				if e = h.guide(ctx, owner, page.Checks[0].CheckID, "revise", "use 82"); e != nil {
					t.Fatal(e)
				}
				a := workerReceive(t, answer)
				worker.resolved(a)
				var next abi.ModelRequest
				if e = worker.BeforeModel(ctx, rt, &next); e != nil || len(next.Messages) != 0 || a.Body != "use 82" {
					t.Fatal("request replayed", next, e, a)
				}
			}
			<-done
			switch mode {
			case "exit", "exit-before":
				if err != nil || page.Status != "ended" {
					t.Fatal(page, err)
				}
			case "timeout":
				if err != nil || page.Status != "timeout" {
					t.Fatal(page, err)
				}
			case "cancel":
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			case "close":
				if !errors.Is(err, storage.ErrClosed) {
					t.Fatal(err)
				}
			}
			if h.nextQuestion(owner.team, owner.session, owner.execution) != "" || len(h.queries) != 0 {
				t.Fatal("orphaned question")
			}
		})
	}
}
