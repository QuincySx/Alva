// INPUT: Explicit captured PNG, local HTTP model fixture and production Alva media assembly
// OUTPUT: Reference-only admission, delayed region selection, native receipts and no history replay
// POS: [L7 Hub assembly tests] No external model, decoder, installed CLI or account is executed
package bootstrap

import (
	"bytes"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/platform/storage"
)

func TestComposerImagesAreReadOnlyWhenTheAgentRequestsPixels(t *testing.T) {
	for _, capable := range []bool{false, true} {
		t.Run(fmt.Sprint(capable), func(t *testing.T) {
			var calls atomic.Int32
			var selectedURI atomic.Value
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
				if err != nil {
					t.Error(err)
				}
				round := calls.Add(1)
				want := 0
				if capable && round == 3 {
					want = 1
				}
				if count := bytes.Count(body, []byte(`"type":"image_url"`)); count != want {
					t.Errorf("round %d got %d images want %d", round, count, want)
				}
				if bytes.Contains(body, []byte(`"name":"hub_media"`)) || bytes.Contains(body, []byte(`"name":"view_attachment"`)) != capable {
					t.Error("unexpected attachment tool scope")
				}
				if round == 1 && (!bytes.Contains(body, []byte(selectedURI.Load().(string))) || bytes.Contains(body, []byte("data:image"))) {
					t.Error("first request did not contain only the attachment reference")
				}
				delta := map[string]any{"content": "done"}
				finish := "stop"
				if capable && round == 2 {
					args, _ := json.Marshal(map[string]any{"action": "view_image", "source_uri": selectedURI.Load(), "region": []int{0, 10000, 120, 50}})
					delta = map[string]any{"tool_calls": []any{map[string]any{"index": 0, "id": "read-bottom", "type": "function", "function": map[string]any{"name": "view_attachment", "arguments": string(args)}}}}
					finish = "tool_calls"
				}
				if want == 1 {
					const prefix = "data:image/png;base64,"
					i := bytes.Index(body, []byte(prefix))
					if i < 0 {
						t.Error("lossless region missing")
					} else {
						raw := body[i+len(prefix):]
						end := bytes.IndexByte(raw, '"')
						var pixels image.Image
						if end >= 0 {
							pixels, err = png.Decode(base64.NewDecoder(base64.StdEncoding, bytes.NewReader(raw[:end])))
						}
						if pixels == nil || err != nil || pixels.Bounds() != image.Rect(0, 0, 120, 50) || color.GrayModel.Convert(pixels.At(1, 1)).(color.Gray).Y != 196 {
							t.Error("wrong pixels from long screenshot", err)
						}
					}
					if !bytes.Contains(body, []byte(`"detail":"high"`)) {
						t.Error("detail view was downsampled by request policy")
					}
				}
				data, _ := json.Marshal(map[string]any{"choices": []any{map[string]any{"index": 0, "delta": delta, "finish_reason": finish}}})
				w.Header().Set("Content-Type", "text/event-stream")
				fmt.Fprintf(w, "data: %s\n\ndata: [DONE]\n\n", data)
			}))
			defer server.Close()
			a, err := Open(t.Context(), Config{OpenStores: testStores, OpenMemory: LocalMemory, OpenBindings: LocalBindings, DataDirectory: filepath.Join(t.TempDir(), "data"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL, Model: "selected-image-route"}, ImageCapable: capable})
			if err != nil {
				t.Fatal(err)
			}
			defer closeApp(t, a)
			workspace := t.TempDir()
			picture := image.NewGray(image.Rect(0, 0, 120, 10100))
			picture.SetGray(1, 10001, color.Gray{Y: 196})
			var encoded bytes.Buffer
			if err := png.Encode(&encoded, picture); err != nil {
				t.Fatal(err)
			}
			captured, err := a.Service.CaptureComposerImage(t.Context(), hub.ComposerDraftScope{Kind: "home", ID: "selected-images"}, encoded.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			selectedURI.Store("composer://" + captured.ID)
			draft, err := a.Service.ComposerDrafts.Save(t.Context(), hub.ComposerDraft{Scope: captured.Scope, Text: "Inspect the explicitly selected image", References: []hub.ComposerDraftReference{product.SelectedComposerFile(captured).DraftSelection()}}, 0)
			if err != nil {
				t.Fatal(err)
			}
			owner, _, err := a.Service.CreateComposerSession(t.Context(), draft, "selected images", workspace)
			if err != nil {
				t.Fatal(err)
			}
			settings, err := a.Store.Settings(t.Context(), owner.ID)
			if err != nil || settings.MediaEnabled {
				t.Fatal("media tools were enabled before selection", err)
			}
			if _, err := a.Service.SubmitComposerFileDraft(t.Context(), owner.ID, "Inspect the explicitly selected image", nil, nil, []product.ComposerFileSelection{product.SelectedComposerFile(captured)}); err != nil {
				t.Fatal(err)
			}
			detail := awaitMediaTerminal(t, a, owner.ID)
			if detail.Session.Status != engine.Succeeded || calls.Load() != 1 {
				t.Fatal("reference-only turn failed", detail.Session.Status, calls.Load())
			}
			branch, err := product.ActiveBranch(detail)
			if err != nil {
				t.Fatal(err)
			}
			sources, err := a.Repository.PageArtifacts(t.Context(), owner.ID, branch.NativeSessionID, "input-attachment", "", 0, 0, 4)
			if err != nil || len(sources.Entries) != 0 {
				t.Fatal("unrequested image was opened", err)
			}
			unsent, err := a.Service.CaptureComposerImage(t.Context(), hub.ComposerDraftScope{Kind: "session", ID: owner.ID}, encoded.Bytes())
			if err != nil {
				t.Fatal(err)
			}
			if _, err = a.resolveComposerMedia(t.Context(), owner.ID, branch.NativeSessionID, "composer://"+unsent.ID); !errors.Is(err, storage.ErrNotFound) {
				t.Fatal("unsent attachment became readable", err)
			}
			if _, err := a.Service.Submit(t.Context(), owner.ID, "read the bottom of my previous screenshot", nil); err != nil {
				t.Fatal(err)
			}
			if after := awaitMediaTerminal(t, a, owner.ID); after.Session.Status != engine.Succeeded {
				h, _ := a.Store.History(t.Context(), owner.ID, 0, 128)
				t.Fatalf("follow-up failed: %+v", h)
			}
			if !capable {
				if calls.Load() != 2 {
					t.Fatal("text-only route received image")
				}
				return
			}
			sources, err = a.Repository.PageArtifacts(t.Context(), owner.ID, branch.NativeSessionID, "input-attachment", "", 0, 0, 4)
			if err != nil || len(sources.Entries) != 1 || sources.Entries[0].Info.SHA256 != captured.SHA256 {
				t.Fatal("selected original provenance missing", err)
			}
			selections, err := a.Repository.PageArtifacts(t.Context(), owner.ID, branch.NativeSessionID, "media-selection", "", 0, 0, 4)
			if err != nil || len(selections.Entries) != 1 {
				t.Fatal("selected image evidence missing", err)
			}
			receipts, err := a.Repository.PageArtifacts(t.Context(), owner.ID, branch.NativeSessionID, "media-receipt", selections.Entries[0].Info.Name, 0, 0, 4)
			if err != nil || len(receipts.Entries) != 3 {
				t.Fatal("selected image receipt chain missing", err)
			}
			settings, _ = a.Store.Settings(t.Context(), owner.ID)
			if settings.MediaEnabled {
				t.Fatal("selected image persisted broad media enablement")
			}
			if _, err := a.Service.Submit(t.Context(), owner.ID, "ordinary later text", nil); err != nil {
				t.Fatal(err)
			}
			if after := awaitMediaTerminal(t, a, owner.ID); after.Session.Status != engine.Succeeded || calls.Load() != 4 {
				t.Fatal("ordinary continuation replayed or failed", calls.Load())
			}
			privatePath, err := a.Service.ComposerFilePrivatePath(t.Context(), product.SelectedComposerFile(captured), false)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(privatePath, []byte("changed captured bytes"), 0600); err != nil {
				t.Fatal(err)
			}
			if _, err := a.Service.SubmitComposerFileDraft(t.Context(), owner.ID, "changed source must fail", nil, nil, []product.ComposerFileSelection{product.SelectedComposerFile(captured)}); err == nil || !strings.Contains(err.Error(), "changed") {
				t.Fatal("changed source was admitted", err)
			}
			if calls.Load() != 4 {
				t.Fatal("changed source triggered model request")
			}
		})
	}
}
