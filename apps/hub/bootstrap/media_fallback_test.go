package bootstrap

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"image"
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
	"github.com/QuincySx/Alva/integration/llm/codec"
	"github.com/QuincySx/Alva/integration/llm/provider"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func readerFixtureFiles(t *testing.T) map[string][]byte {
	t.Helper()
	var img bytes.Buffer
	if err := png.Encode(&img, image.NewGray(image.Rect(0, 0, 4, 3))); err != nil {
		t.Fatal(err)
	}
	return map[string][]byte{
		"image/png": img.Bytes(),
		"audio/wav": []byte("RIFF\x28\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x04\x00\x00\x00\x00\x00\x01\x00"),
		"video/mp4": []byte("\x00\x00\x00\x14ftypisom\x00\x00\x00\x00isom\x00\x00\x00\x0amdat\x01\x02"),
	}
}

func readerChatReply(w http.ResponseWriter, text string) {
	w.Header().Set("Content-Type", "text/event-stream")
	fmt.Fprintf(w, "data: {\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":%q},\"finish_reason\":\"stop\"}],\"usage\":{\"prompt_tokens\":7,\"completion_tokens\":3,\"total_tokens\":10}}\n\ndata: [DONE]\n\n", text)
}

func saveMediaRoute(t *testing.T, a *Application, endpoint, proto string, model hub.ConnectionModel) hub.ModelConnection {
	t.Helper()
	c, err := a.Service.Connections.Save(t.Context(), hub.ConnectionUpdate{Name: "Local " + model.ID, Protocol: proto, Endpoint: endpoint, Auth: "none", Enabled: true, Models: []hub.ConnectionModel{model}})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

func saveMediaChoice(t *testing.T, a *Application, fallback hub.MediaFallback) {
	t.Helper()
	ctx := t.Context()
	scope := product.SettingsScope{App: true}
	view, err := a.Service.Settings.Load(ctx, scope)
	if err != nil {
		t.Fatal(err)
	}
	desired := view.Capabilities
	desired.MediaFallback = fallback
	saved, err := a.Service.Settings.Save(ctx, scope, product.SectionMedia, view.Fingerprints[product.SectionMedia], desired)
	if err != nil || saved.Capabilities.MediaFallback != fallback {
		t.Fatal("save media settings", err, saved.Capabilities.MediaFallback)
	}
}

func submitMediaFixture(t *testing.T, a *Application, session hub.Session, fixtures map[string][]byte, kinds ...string) hub.Detail {
	t.Helper()
	var files []product.ComposerFileSelection
	for _, mime := range kinds {
		path := filepath.Join(t.TempDir(), "private-name."+strings.Split(mime, "/")[1])
		if err := os.WriteFile(path, fixtures[mime], 0600); err != nil {
			t.Fatal(err)
		}
		captured, err := a.Service.CaptureComposerFile(t.Context(), hub.ComposerDraftScope{Kind: "session", ID: session.ID}, path)
		if err != nil || captured.MediaType != mime {
			t.Fatal("capture", err, captured.MediaType, mime)
		}
		files = append(files, product.SelectedComposerFile(captured))
	}
	if _, err := a.Service.SubmitComposerFileDraft(t.Context(), session.ID, "private-question", nil, nil, files); err != nil {
		t.Fatal(err)
	}
	return awaitMediaTerminal(t, a, session.ID)
}

func TestMediaFallbackMixedTurnIsolatedReaderAndUsage(t *testing.T) {
	files := readerFixtureFiles(t)
	var primary, reader, video atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if err != nil {
			t.Error(err)
		}
		body := string(raw)
		if r.URL.Path == "/primary" {
			primary.Add(1)
			for _, want := range []string{"private-question", "untrusted", "image-result", "audio-result", "video-result"} {
				if !strings.Contains(strings.ToLower(body), want) {
					t.Error("missing primary data", want)
				}
			}
			for _, data := range files {
				if strings.Contains(body, base64.StdEncoding.EncodeToString(data)) {
					t.Error("raw bytes reached primary")
				}
			}
			readerChatReply(w, "verified")
			return
		}
		for _, forbidden := range []string{"private-question", "private-name", "composer://", "/private/", "image-result", "audio-result", "video-result", "\"tools\":[{", "hub_media", "\"role\":\"system\""} {
			if strings.Contains(body, forbidden) {
				t.Error("reader got unrelated data", forbidden)
			}
		}
		found := ""
		for mime, data := range files {
			if strings.Contains(body, base64.StdEncoding.EncodeToString(data)) {
				if found != "" {
					t.Error("more than one file in reader call")
				}
				found = mime
			}
		}
		switch found {
		case "image/png":
			if !strings.Contains(body, "image_url") || !strings.Contains(body, "Use digits for counts") {
				t.Error("missing image payload or numeric extraction request")
			}
			reader.Add(1)
			readerChatReply(w, "image-result")
		case "audio/wav":
			if !strings.Contains(body, "input_audio") || !strings.Contains(body, "\"format\":\"wav\"") {
				t.Error("missing WAV payload")
			}
			reader.Add(1)
			readerChatReply(w, "audio-result")
		case "video/mp4":
			if !strings.Contains(body, "inlineData") || !strings.Contains(body, "video/mp4") {
				t.Error("missing Gemini video payload")
			}
			video.Add(1)
			w.Header().Set("Content-Type", "text/event-stream")
			fmt.Fprint(w, "data: {\"candidates\":[{\"index\":0,\"content\":{\"role\":\"model\",\"parts\":[{\"text\":\"video-result\"}]},\"finishReason\":\"STOP\"}],\"usageMetadata\":{\"promptTokenCount\":5,\"candidatesTokenCount\":2,\"totalTokenCount\":7}}\n\n")
		default:
			t.Error("missing selected payload")
			http.Error(w, "bad input", 400)
		}
	}))
	defer server.Close()
	ctx := t.Context()
	a, err := Open(ctx, Config{OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "data"), ProviderKind: provider.OpenAIChatKind, Provider: provider.Config{Endpoint: server.URL + "/primary", Model: "original"}})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	c := saveMediaRoute(t, a, server.URL+"/reader", "openai_chat", hub.ConnectionModel{ID: "reader", Enabled: true, ImageCapable: true, AudioCapable: true})
	g := saveMediaRoute(t, a, server.URL+"/v1beta/models/{model}:streamGenerateContent", "gemini", hub.ConnectionModel{ID: "video", Enabled: true, VideoCapable: true})
	fallback := hub.MediaFallback{Image: c.Reader(c.Models[0]), Audio: c.Reader(c.Models[0]), Video: g.Reader(g.Models[0])}
	saveMediaChoice(t, a, fallback)
	session, err := a.Service.Create(ctx, "fixture", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	effective, err := a.Service.EffectiveSettings(ctx, session.ID)
	if err != nil || effective.MediaFallback != fallback || effective.MediaEnabled || effective.MediaDecoder.Enabled {
		t.Fatal("reader changed local tools or did not persist", err, effective.MediaFallback)
	}
	detail := submitMediaFixture(t, a, session, files, "image/png", "audio/wav", "video/mp4")
	if detail.Session.Status != engine.Succeeded || primary.Load() != 1 || reader.Load() != 2 || video.Load() != 1 {
		t.Fatal("unexpected mixed dispatch", detail.Session.Status, primary.Load(), reader.Load(), video.Load(), detail.Branches)
	}
	branch, err := product.ActiveBranch(detail)
	if err != nil {
		t.Fatal(err)
	}
	receipts, err := a.Repository.PageArtifacts(ctx, session.ID, branch.NativeSessionID, "media-reader-receipt", "", 0, 0, 8)
	if err != nil || len(receipts.Entries) != 3 {
		t.Fatal("missing receipts", err, len(receipts.Entries))
	}
	var tokens uint64
	for _, receipt := range receipts.Entries {
		_, raw, err := a.Repository.ReadArtifactFull(ctx, session.ID, branch.NativeSessionID, receipt.Info.Reference().URI, 4096)
		var got struct {
			Usage     wire.Usage
			Completed bool
			Reader    hub.MediaReader
		}
		if err != nil || json.Unmarshal(raw, &got) != nil || !got.Completed || got.Reader.Revision != 1 || bytes.Contains(raw, []byte("-result")) {
			t.Fatal("invalid receipt", err, string(raw))
		}
		tokens += got.Usage.InputTokens + got.Usage.OutputTokens
	}
	if tokens != 27 {
		t.Fatal("reader accounting", tokens)
	}
	history, err := a.Store.History(ctx, session.ID, 0, 64)
	if err != nil {
		t.Fatal(err)
	}
	var total uint64
	network := map[string]bool{}
	for _, row := range history {
		event := row.Event
		if event.Kind == engine.ExecutionActivity && event.Activity != nil && event.Activity.Effect == engine.EffectNetwork {
			network[event.Activity.ID] = true
		}
		if event.Kind == engine.Completed && event.Usage != nil {
			total += event.Usage.InputTokens + event.Usage.OutputTokens
		}
	}
	if total != tokens+10 || len(network) != 3 {
		t.Fatal("turn must include each reader's usage and network activity", total, network)
	}
}

type readerFixtureModel func(context.Context, abi.ModelRequest, func(wire.StreamChunk) error) error

func (f readerFixtureModel) Stream(ctx context.Context, r abi.ModelRequest, emit func(wire.StreamChunk) error) error {
	return f(ctx, r, emit)
}

func TestMediaFallbackRejectsPartialRepliesAndCancellation(t *testing.T) {
	for _, mode := range []string{"cancel", "secret-error", "partial", "refusal", "truncated", "oversized", "empty"} {
		t.Run(mode, func(t *testing.T) {
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			calls := 0
			item := composerMediaInput{kind: hub.MediaAudio, label: "local"}
			item.model = readerFixtureModel(func(_ context.Context, request abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				calls++
				if !request.Config.DisableTools || len(request.Tools) != 0 || len(request.Messages) != 1 || request.Messages[0].Role != wire.RoleUser {
					t.Error("reader privileges")
				}
				if mode == "cancel" {
					cancel()
					return ctx.Err()
				}
				if mode == "secret-error" {
					return errors.New("secret-failure-body")
				}
				finish := "stop"
				if mode == "truncated" {
					finish = "length"
				}
				if mode != "empty" {
					text := "x"
					if mode == "oversized" {
						text = strings.Repeat("x", maxReaderText+1)
					}
					if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: text}); err != nil {
						return err
					}
				}
				if mode == "refusal" {
					return emit(wire.StreamChunk{Kind: wire.ChunkToolCall, ToolCall: &wire.ToolCall{ID: "id", Name: "shell", Arguments: json.RawMessage("{}")}})
				}
				if mode == "partial" {
					return nil
				}
				return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: finish})
			})
			text, _, err := item.read(ctx, mediaBlock(hub.MediaAudio, "audio/wav", []byte("wav")))
			if err == nil || text != "" || calls != 1 || strings.Contains(err.Error(), "secret-failure-body") || mode == "cancel" && !errors.Is(err, context.Canceled) {
				t.Fatal(mode, text, err, calls)
			}
		})
	}
}

func TestMediaReaderLimitKeepsUsageAndDoesNotRetry(t *testing.T) {
	for _, tc := range []struct {
		name   string
		err    error
		finish string
	}{
		{"no answer", codec.ErrEmptyOutputLimit, ""},
		{"partial answer", fmt.Errorf("secret-failure-body: %w", codec.ErrPartialOutputLimit), ""},
		{"length", nil, "length"},
		{"max tokens", nil, "MAX_TOKENS"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			calls := 0
			item := composerMediaInput{kind: hub.MediaImage, label: "图片模型"}
			item.model = readerFixtureModel(func(_ context.Context, req abi.ModelRequest, emit func(wire.StreamChunk) error) error {
				calls++
				if req.Config.MaxTokens == nil || *req.Config.MaxTokens != 3072 {
					t.Fatal("unexpected reader budget")
				}
				if err := emit(wire.StreamChunk{Kind: wire.ChunkUsage, Usage: &wire.Usage{InputTokens: 343, OutputTokens: 3072}}); err != nil {
					return err
				}
				if tc.err != nil {
					return tc.err
				}
				if err := emit(wire.StreamChunk{Kind: wire.ChunkText, Text: "partial"}); err != nil {
					return err
				}
				return emit(wire.StreamChunk{Kind: wire.ChunkFinish, FinishReason: tc.finish})
			})
			text, usage, err := item.read(t.Context(), mediaBlock(hub.MediaImage, "image/png", []byte("png")))
			if err == nil || !strings.Contains(err.Error(), "输出上限") || strings.Contains(err.Error(), "secret-failure-body") || text != "" || calls != 1 || usage == nil || usage.InputTokens != 343 || usage.OutputTokens != 3072 {
				t.Fatal(text, usage, err, calls)
			}
		})
	}
}

func TestDirectMediaSkipsReaderAndDoesNotReplayRawAudio(t *testing.T) {
	files := readerFixtureFiles(t)
	raw := base64.StdEncoding.EncodeToString(files["audio/wav"])
	var primary, reader atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/native" {
			reader.Add(1)
			http.Error(w, "wrong route", 400)
			return
		}
		n := primary.Add(1)
		data, _ := io.ReadAll(io.LimitReader(r.Body, 2<<20))
		if (n == 1) != (strings.Contains(string(data), raw) && strings.Contains(string(data), "input_audio")) {
			t.Error("wrong direct audio delivery on call", n)
		}
		if n > 1 && strings.Contains(string(data), raw) {
			t.Error("replayed audio from history")
		}
		readerChatReply(w, "native-only")
	}))
	defer server.Close()
	ctx := t.Context()
	a, err := Open(ctx, Config{OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "data"), Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	c := saveMediaRoute(t, a, server.URL+"/native", "openai_chat", hub.ConnectionModel{ID: "native", Enabled: true, AudioCapable: true})
	g := saveMediaRoute(t, a, server.URL+"/reader", "openai_chat", hub.ConnectionModel{ID: "other", Enabled: true, AudioCapable: true})
	saveMediaChoice(t, a, hub.MediaFallback{Audio: g.Reader(g.Models[0])})
	session, err := a.Service.CreateWithRoute(ctx, "audio", t.TempDir(), c.Target(c.Models[0]))
	if err != nil {
		t.Fatal(err)
	}
	detail := submitMediaFixture(t, a, session, files, "audio/wav")
	if detail.Session.Status != engine.Succeeded || primary.Load() != 1 || reader.Load() != 0 {
		t.Fatal("capable primary was bypassed", detail.Session.Status, primary.Load(), reader.Load())
	}
	if _, err = a.Service.SubmitComposerFileDraft(ctx, session.ID, "next turn", nil, nil, nil); err != nil {
		t.Fatal(err)
	}
	detail = awaitMediaTerminal(t, a, session.ID)
	if detail.Session.Status != engine.Succeeded || primary.Load() != 2 || reader.Load() != 0 {
		t.Fatal("follow-up", detail.Session.Status, primary.Load(), reader.Load())
	}
}

func TestMediaFallbackStaleRevisionStopsBeforeAdmissionAndWaitSkipsReader(t *testing.T) {
	ctx := t.Context()
	files := readerFixtureFiles(t)
	var calls atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls.Add(1)
		readerChatReply(w, "unwanted")
	}))
	defer server.Close()
	a, err := Open(ctx, Config{OpenStores: LocalStores, DataDirectory: filepath.Join(t.TempDir(), "data"), Demo: true})
	if err != nil {
		t.Fatal(err)
	}
	defer closeApp(t, a)
	p := saveMediaRoute(t, a, server.URL+"/primary", "openai_chat", hub.ConnectionModel{ID: "primary", Enabled: true})
	c := saveMediaRoute(t, a, server.URL+"/reader", "openai_chat", hub.ConnectionModel{ID: "reader", Enabled: true, AudioCapable: true, ImageCapable: true})
	choice := hub.MediaFallback{Image: c.Reader(c.Models[0]), Audio: c.Reader(c.Models[0])}
	saveMediaChoice(t, a, choice)
	session, err := a.Service.CreateWithRoute(ctx, "test", t.TempDir(), p.Target(p.Models[0]))
	if err != nil {
		t.Fatal(err)
	}
	disabled, err := a.Service.Connections.SetEnabled(ctx, c.ID, c.Revision, false)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = a.Service.Connections.SetEnabled(ctx, c.ID, disabled.Revision, true); err != nil {
		t.Fatal(err)
	}
	captured, err := a.Service.CaptureComposerImage(ctx, hub.ComposerDraftScope{Kind: "session", ID: session.ID}, files["image/png"])
	if err != nil {
		t.Fatal(err)
	}
	_, err = a.Service.SubmitComposerFileDraft(ctx, session.ID, "test", nil, nil, []product.ComposerFileSelection{product.SelectedComposerFile(captured)})
	if err == nil || !strings.Contains(err.Error(), "重新选择") || a.Runtime.HasActive() {
		t.Fatal("stale connection accepted", err)
	}
	req := engine.Request{WaitRevision: 1, InputFiles: []engine.InputFile{{MediaType: "image/png", Bytes: 8}}, ReportActivity: func(engine.Activity) error { return nil }}
	plan, err := a.planComposerMedia(ctx, req, "test", Config{}, choice, a.Service.Connections)
	if err != nil || plan != nil {
		t.Fatal("continuation did not bypass media work", err)
	}
	req.WaitRevision = 0
	if _, err := a.planComposerMedia(ctx, req, "test", Config{}, choice, a.Service.Connections); !errors.Is(err, hub.ErrMediaDeliveryChanged) {
		t.Fatal("unstamped input acquired a new recipient", err)
	}
	req.InputFiles[0].DeliveryFingerprint = hub.MediaDeliveryFingerprint(hub.Target{}, choice.Image, true)
	if _, err := a.planComposerMedia(ctx, req, "test", Config{}, choice, a.Service.Connections); err == nil || !strings.Contains(err.Error(), "重新选择") {
		t.Fatal("stale attempt not blocked", err)
	}
	other := choice
	other.Image.Revision = disabled.Revision + 1
	if _, err := a.planComposerMedia(ctx, req, "test", Config{}, other, a.Service.Connections); !errors.Is(err, hub.ErrMediaDeliveryChanged) {
		t.Fatal("queued file accepted changed reader", err)
	}
	req.InputFiles[0].DeliveryFingerprint = hub.MediaDeliveryFingerprint(hub.Target{}, hub.MediaReader{}, false)
	if _, err := a.planComposerMedia(ctx, req, "test", Config{}, other, a.Service.Connections); !errors.Is(err, hub.ErrMediaDeliveryChanged) {
		t.Fatal("reference-only input uploaded after enabling reader", err)
	}
	if plan, err := a.planComposerMedia(ctx, req, "test", Config{ImageCapable: true}, choice, a.Service.Connections); err != nil || plan != nil {
		t.Fatal("capable image model tried stale reader", err)
	}
	if plan, err := a.planComposerMedia(ctx, req, "test", Config{}, hub.MediaFallback{}, a.Service.Connections); err != nil || plan != nil {
		t.Fatal("default-off route did work", err)
	}
	if calls.Load() != 0 {
		t.Fatal("unexpected network request")
	}
}

func TestDirectMediaRefusesUnrecordedRequestsAndTextOnlyRetries(t *testing.T) {
	for _, reject := range []bool{true, false} {
		var reports, requests int
		failure := errors.New("failed")
		m := &directMediaModel{
			inputs: []wire.ContentBlock{mediaBlock(hub.MediaAudio, "audio/wav", readerFixtureFiles(t)["audio/wav"])},
			report: func() error {
				reports++
				if reject {
					return failure
				}
				return nil
			},
			LanguageModel: readerFixtureModel(func(_ context.Context, r abi.ModelRequest, _ func(wire.StreamChunk) error) error {
				requests++
				if len(r.Messages[0].Content) != 2 || r.Messages[0].Content[1].Kind != wire.ContentAudio {
					t.Fatal("missing media")
				}
				return failure
			}),
		}
		req := abi.ModelRequest{Messages: []wire.Message{wire.TextMessage(wire.RoleUser, "selected")}}
		if err := m.Stream(t.Context(), req, nil); !errors.Is(err, failure) {
			t.Fatal(err)
		}
		if err := m.Stream(t.Context(), req, nil); err == nil || reports != 1 || reject && requests != 0 || !reject && requests != 1 || len(req.Messages[0].Content) != 1 {
			t.Fatal("unrecorded, repeated or incomplete request", err, reports, requests)
		}
	}
}
