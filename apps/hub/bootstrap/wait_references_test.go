// INPUT: Private session SQLite, the journal durable Backend wrapped by claimedWaitBackend and a local model fixture.
// OUTPUT: Regression that large durable deliveries stay reference-projected through the Hub lease wrapper.
// POS: [L7 composition testing] The wrapper must not hide the journal's References from the durable Controller.
package bootstrap

import (
	"context"
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/harness/durable"
	"github.com/QuincySx/Alva/harness/durable/journal"
	"github.com/QuincySx/Alva/platform/storage/session"
	"github.com/QuincySx/Alva/sdk/agent/core"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

type waitModelFunc func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error

func (fn waitModelFunc) Stream(ctx context.Context, r abi.ModelRequest, e func(wire.StreamChunk) error) error {
	return fn(ctx, r, e)
}

func TestClaimedWaitBackendKeepsLargeDeliveryReferenced(t *testing.T) {
	for _, explicit := range []bool{false, true} {
		repo, err := session.Open(t.Context(), filepath.Join(t.TempDir(), "facts"))
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { repo.Close() })
		if _, err := repo.Create(t.Context(), "owner", "native", ""); err != nil {
			t.Fatal(err)
		}
		backend, err := journal.Open(t.Context(), repo, "owner", "native")
		if err != nil {
			t.Fatal(err)
		}
		wrapped := claimedWaitBackend{backend, &ownedRunner{release: func() {}}}
		if wrapped.References() == nil {
			t.Fatal("wrapper hid the journal reference store")
		}
		config := durable.Config{Backend: wrapped, TTL: time.Hour}
		if explicit {
			config.References = backend.References()
		}
		controller, err := durable.New(config)
		if err != nil {
			t.Fatal(err)
		}
		large := strings.Repeat("delivery-data", 600)
		models := 0
		model := waitModelFunc(func(_ context.Context, _ abi.ModelRequest, emit func(wire.StreamChunk) error) error {
			models++
			if models == 1 {
				if err := emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: "ext", Name: "await_external", Arguments: json.RawMessage(`{"request":{"job":"large"}}`)}}); err != nil {
					return err
				}
			}
			return emit(wire.StreamChunk{Kind: wire.ChunkFinish})
		})
		agent, err := core.NewBuilder(model, backend.Log()).Plugin(controller).Build(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		discard := func(abi.Event) error { return nil }
		out, err := controller.Start(t.Context(), agent, []wire.Message{wire.TextMessage(wire.RoleUser, "go")}, discard)
		if err != nil || !out.Suspended || len(out.Requests) != 1 {
			t.Fatal(out, err)
		}
		result, _ := json.Marshal(map[string]string{"data": large})
		if err := controller.Resolve(t.Context(), durable.Resolution{RequestID: out.Requests[0].ID, Binding: out.Requests[0].Binding, Result: result}); err != nil {
			t.Fatal(err)
		}
		if out, err = controller.Resume(t.Context(), agent, discard); err != nil || out.Suspended || models != 2 {
			t.Fatal(out, err, models)
		}
		messages, err := backend.Log().Messages(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		referenced := false
		for _, message := range messages {
			if strings.Contains(message.Text(), large) {
				t.Fatalf("explicit=%v: >4 KiB delivery stayed inline", explicit)
			}
			for _, block := range message.Content {
				referenced = referenced || block.Kind == wire.ContentReference && block.Reference != nil
			}
		}
		if !referenced {
			t.Fatalf("explicit=%v: delivery was not projected to a reference", explicit)
		}
	}
}
