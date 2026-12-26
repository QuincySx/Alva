package artideck

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInitDemoListReadFeedbackAndDigest(t *testing.T) {
	root := t.TempDir()

	// Empty workspace has empty list and empty digest.
	if items, err := List(root); err != nil || len(items) != 0 {
		t.Fatalf("empty List = (%v, %v), want empty/nil", items, err)
	}
	if d, err := Digest(root); err != nil || d != "" {
		t.Fatalf("empty Digest = (%q, %v), want empty/nil", d, err)
	}

	items, err := InitDemo(root)
	if err != nil {
		t.Fatalf("InitDemo: %v", err)
	}
	if len(items) != 4 {
		t.Fatalf("InitDemo count = %d, want 4", len(items))
	}
	kinds := map[string]bool{}
	for _, it := range items {
		kinds[it.Kind] = true
		if it.Submitted || it.Revision != 1 || len(it.ContentSHA256) != 64 {
			t.Fatalf("unexpected fresh artifact summary: %+v", it)
		}
		got, err := Read(root, it.ID)
		if err != nil || got.ID != it.ID || got.Kind != it.Kind || got.Revision != 1 {
			t.Fatalf("Read(%q) = (%+v, %v)", it.ID, got, err)
		}
	}
	for _, want := range []string{KindArtboard, KindDecision, KindWhiteboard, KindReport} {
		if !kinds[want] {
			t.Fatalf("missing demo kind %q in %v", want, kinds)
		}
	}

	d1, err := Digest(root)
	if err != nil || d1 == "" {
		t.Fatalf("Digest after init = (%q, %v)", d1, err)
	}
	ad1, err := ArtifactDigest(root)
	if err != nil || ad1 == "" {
		t.Fatalf("ArtifactDigest after init = (%q, %v)", ad1, err)
	}
	fd0, err := FeedbackDigest(root)
	if err != nil || fd0 != "" {
		t.Fatalf("FeedbackDigest before feedback = (%q, %v)", fd0, err)
	}

	// Save feedback on decision artifact and verify split digests & event log.
	decision, err := Read(root, "plugin-decision")
	if err != nil {
		t.Fatal(err)
	}
	savedFB, err := SaveFeedback(root, Feedback{
		ArtifactID:  "plugin-decision",
		Choices:     map[string]string{"q1": "auto-open-no-resize", "q2": "persist-and-stage"},
		TextAnswers: map[string]string{"q1": "保持 432px"},
		SummaryNote: "整体同意",
	})
	if err != nil {
		t.Fatalf("SaveFeedback: %v", err)
	}
	if savedFB.SubmittedAt == "" || savedFB.Seq != 1 || savedFB.ArtifactRevision != 1 || savedFB.ArtifactSHA256 != decision.ContentSHA256 {
		t.Fatalf("unexpected saved feedback: %+v", savedFB)
	}

	gotFB, ok, err := ReadFeedback(root, "plugin-decision")
	if err != nil || !ok || gotFB.Choices["q1"] != "auto-open-no-resize" || gotFB.SummaryNote != "整体同意" || gotFB.Seq != 1 {
		t.Fatalf("ReadFeedback = (%+v, %v, %v)", gotFB, ok, err)
	}
	summary := FormatFeedbackSummary(decision, gotFB)
	for _, sub := range []string{"协作工件反馈（协作插件集成评审）", "q1 → 自动打开但不改动分栏宽度 (auto-open-no-resize)；保持 432px", "批注：整体同意"} {
		if !strings.Contains(summary, sub) {
			t.Fatalf("summary %q missing %q", summary, sub)
		}
	}

	// ArtifactDigest is unchanged by feedback; FeedbackDigest & Digest change.
	ad2, err := ArtifactDigest(root)
	if err != nil || ad2 != ad1 {
		t.Fatalf("ArtifactDigest changed on feedback: %q -> %q (err=%v)", ad1, ad2, err)
	}
	fd1, err := FeedbackDigest(root)
	if err != nil || fd1 == "" {
		t.Fatalf("FeedbackDigest after feedback = (%q, %v)", fd1, err)
	}
	d2, err := Digest(root)
	if err != nil || d2 == "" || d2 == d1 {
		t.Fatalf("Digest did not change after SaveFeedback: d1=%q d2=%q err=%v", d1, d2, err)
	}

	// Safe envelope excludes untrusted artifact titles/labels and bounds annotations.
	events, err := ListFeedbackEvents(root, "plugin-decision")
	if err != nil || len(events) != 1 || events[0].State != FeedbackStatePending {
		t.Fatalf("ListFeedbackEvents = (%+v, %v)", events, err)
	}
	envJSON, env := FormatFeedbackEnvelope(FeedbackEvent{
		Seq:         1,
		ArtifactID:  "plugin-decision",
		Choices:     map[string]string{"q1": "auto-open-no-resize"},
		SummaryNote: strings.Repeat("字", MaxFeedbackAnnotationLen+50),
		SubmittedAt: events[0].SubmittedAt,
	})
	if env.Schema != FeedbackEnvelopeSchema || strings.Contains(envJSON, decision.Title) || len([]rune(env.SummaryNote)) != MaxFeedbackAnnotationLen {
		t.Fatalf("unexpected envelope: %s", envJSON)
	}

	updatedList, err := List(root)
	if err != nil {
		t.Fatal(err)
	}
	foundSubmitted := false
	for _, it := range updatedList {
		if it.ID == "plugin-decision" {
			foundSubmitted = it.Submitted && it.LatestSeq == 1
		}
	}
	if !foundSubmitted {
		t.Fatal("List did not mark plugin-decision as submitted with LatestSeq=1")
	}
}

func TestRevisionCASAndFeedbackAckApplyIdempotency(t *testing.T) {
	root := t.TempDir()
	a := Artifact{ID: "rev-test", Kind: KindReport, Title: "v1", Metrics: []ReportMetric{{Label: "ok", Value: "1"}}}
	w1, err := Write(root, a)
	if err != nil || w1.Revision != 1 || w1.ContentSHA256 == "" {
		t.Fatalf("Write v1 = (%+v, %v)", w1, err)
	}
	// Re-writing with matching ExpectedRevision succeeds and bumps revision.
	w1.Title = "v2"
	w1.ExpectedRevision = 1
	w2, err := Write(root, w1)
	if err != nil || w2.Revision != 2 || w2.ContentSHA256 == w1.ContentSHA256 {
		t.Fatalf("Write v2 = (%+v, %v)", w2, err)
	}
	// Stale ExpectedRevision fails with ErrRevisionConflict.
	w2.Title = "stale"
	w2.ExpectedRevision = 1
	if _, err := Write(root, w2); !errors.Is(err, ErrRevisionConflict) {
		t.Fatalf("expected ErrRevisionConflict, got %v", err)
	}

	fb1, err := SaveFeedback(root, Feedback{ArtifactID: "rev-test", SummaryNote: "first"})
	if err != nil || fb1.Seq != 1 {
		t.Fatalf("SaveFeedback 1 = (%+v, %v)", fb1, err)
	}
	fb2, err := SaveFeedback(root, Feedback{ArtifactID: "rev-test", SummaryNote: "second"})
	if err != nil || fb2.Seq != 2 {
		t.Fatalf("SaveFeedback 2 = (%+v, %v)", fb2, err)
	}
	events, err := ListFeedbackEvents(root, "rev-test")
	if err != nil || len(events) != 2 {
		t.Fatalf("events = (%+v, %v)", events, err)
	}
	if events[0].State != FeedbackStateSuperseded || events[1].State != FeedbackStatePending {
		t.Fatalf("unexpected states before ack: %+v", events)
	}

	// Ack seq 2, then verify idempotent ack of seq 1 does not regress.
	if _, err := AckFeedback(root, "rev-test", 99, "agent"); !errors.Is(err, ErrInvalidSeq) {
		t.Fatalf("expected ErrInvalidSeq for seq 99, got %v", err)
	}
	st, err := AckFeedback(root, "rev-test", 2, "agent-a")
	if err != nil || st.AckedSeq != 2 || st.AckedBy != "agent-a" {
		t.Fatalf("AckFeedback 2 = (%+v, %v)", st, err)
	}
	stAgain, err := AckFeedback(root, "rev-test", 1, "agent-b")
	if err != nil || stAgain.AckedSeq != 2 || stAgain.AckedBy != "agent-a" {
		t.Fatalf("idempotent AckFeedback regressed: %+v %v", stAgain, err)
	}
	// Apply seq 2 and verify idempotency.
	app, err := ApplyFeedback(root, "rev-test", 2, "agent-a")
	if err != nil || app.AppliedSeq != 2 || app.AckedSeq != 2 {
		t.Fatalf("ApplyFeedback = (%+v, %v)", app, err)
	}
	events, _ = ListFeedbackEvents(root, "rev-test")
	if events[1].State != FeedbackStateApplied {
		t.Fatalf("expected applied state, got %+v", events[1])
	}
}

func TestWaitFeedbackWakeupTimeoutCancelAndPanelView(t *testing.T) {
	root := t.TempDir()
	if _, err := Write(root, Artifact{
		ID:     "wait-art",
		Kind:   KindDecision,
		Title:  "Wait Decision",
		Questions: []Question{{ID: "q1", Prompt: "Pick", Options: []QuestionOption{{ID: "a", Label: "A"}}}},
	}); err != nil {
		t.Fatal(err)
	}

	// Nonblocking poll (timeout_ms: 0) returns timeout immediately.
	res0, err := WaitFeedback(t.Context(), WaitRequest{Root: root, ArtifactID: "wait-art", TimeoutMS: 0})
	if err != nil || res0.Status != "timeout" || res0.LatestSeq != 0 {
		t.Fatalf("nonblocking wait = (%+v, %v)", res0, err)
	}

	// Blocking wait wakes up immediately when feedback is saved, and auto-acks.
	fdBefore, _ := FeedbackDigest(root)
	waitCtx, waitCancel := context.WithCancel(t.Context())
	defer waitCancel()
	waitDone := make(chan WaitResult, 1)
	waitErr := make(chan error, 1)
	go func() {
		r, wErr := WaitFeedback(waitCtx, WaitRequest{
			Root:       root,
			ArtifactID: "wait-art",
			TimeoutMS:  5000,
			AutoAck:    true,
			WaiterID:   "w-test",
			By:         "codex",
		})
		waitDone <- r
		waitErr <- wErr
	}()
	// Wait until lease appears.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		st, _ := ReadAgentState(root, "wait-art")
		if st.Waiter != nil && st.Waiter.WaiterID == "w-test" {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	// Waiter lease heartbeat must NOT churn FeedbackDigest.
	if fdDuring, _ := FeedbackDigest(root); fdDuring != fdBefore {
		t.Fatalf("waiter lease churned FeedbackDigest: %q -> %q", fdBefore, fdDuring)
	}
	if _, err := SaveFeedback(root, Feedback{ArtifactID: "wait-art", Choices: map[string]string{"q1": "a"}, SummaryNote: "go"}); err != nil {
		t.Fatal(err)
	}
	select {
	case r := <-waitDone:
		if err := <-waitErr; err != nil {
			t.Fatalf("WaitFeedback err: %v", err)
		}
		if r.Status != "submitted" || r.Event == nil || r.Event.Seq != 1 || r.AckedSeq != 1 || r.Envelope == nil || r.Envelope.Schema != FeedbackEnvelopeSchema {
			t.Fatalf("unexpected wait result: %+v", r)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("WaitFeedback did not wake up")
	}
	// Lease must be cleaned up on return.
	if st, _ := ReadAgentState(root, "wait-art"); st.Waiter != nil {
		t.Fatalf("expected waiter lease cleared, got %+v", st.Waiter)
	}

	// Canceled wait cleans up lease and returns context.Canceled.
	cancelCtx, cancel := context.WithCancel(t.Context())
	go func() {
		time.Sleep(60 * time.Millisecond)
		cancel()
	}()
	if _, err := WaitFeedback(cancelCtx, WaitRequest{Root: root, ArtifactID: "wait-art", MinSeq: 2, TimeoutMS: 5000, WaiterID: "w-cancel"}); !errors.Is(err, context.Canceled) {
		t.Fatalf("expected context.Canceled, got %v", err)
	}
	if st, _ := ReadAgentState(root, "wait-art"); st.Waiter != nil {
		t.Fatalf("expected canceled waiter lease cleared, got %+v", st.Waiter)
	}

	// PanelView returns alva.panel.v1 schema.
	pv, err := PanelView(root)
	if err != nil || pv.Schema != DeclarativePanelSchema || pv.SelectedID != "wait-art" || len(pv.Items) != 1 || len(pv.Sections) == 0 || len(pv.Actions) != 3 {
		t.Fatalf("PanelView = (%+v, %v)", pv, err)
	}
}

func TestValidationAndPathTraversalRejection(t *testing.T) {
	root := t.TempDir()

	for _, badID := range []string{"", ".", "..", "../escape", "a/b", "a\\b", ".hidden", "bad id", "foo.agent", "FOO.AGENT"} {
		if ValidID(badID) {
			t.Fatalf("ValidID(%q) = true, want false", badID)
		}
		if _, err := Read(root, badID); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("Read(%q) err = %v, want ErrInvalidID", badID, err)
		}
		if _, err := Write(root, Artifact{ID: badID, Kind: KindReport, Title: "x", Metrics: []ReportMetric{{Label: "a", Value: "1"}}}); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("Write(%q) err = %v, want ErrInvalidID", badID, err)
		}
		if _, err := SaveFeedback(root, Feedback{ArtifactID: badID}); !errors.Is(err, ErrInvalidID) {
			t.Fatalf("SaveFeedback(%q) err = %v, want ErrInvalidID", badID, err)
		}
	}

	// Oversized serialized artifact write must be rejected.
	if _, err := Write(root, Artifact{
		ID:      "too-big",
		Kind:    KindReport,
		Title:   strings.Repeat("x", MaxFileSize),
		Metrics: []ReportMetric{{Label: "m", Value: "1"}},
	}); err == nil {
		t.Fatal("expected Write to reject >2 MiB serialized artifact")
	}

	// Mismatched embedded ID inside candidate filename must not be returned.
	deckDir := filepath.Join(root, DeckDir)
	if err := os.MkdirAll(deckDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(deckDir, "alpha.json"), []byte(`{"id":"beta","kind":"report","title":"mismatch","metrics":[{"label":"m","value":"1"}]}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(root, "alpha"); !errors.Is(err, ErrNotFound) {
		t.Fatalf("expected ErrNotFound for mismatched embedded ID, got %v", err)
	}

	// O_EXCL must refuse overwriting an existing immutable event file.
	r, err := os.OpenRoot(deckDir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	if err := writeExclusiveJSONInRoot(r, "000001.json", map[string]int{"seq": 1}); err != nil {
		t.Fatalf("first exclusive write: %v", err)
	}
	if err := writeExclusiveJSONInRoot(r, "000001.json", map[string]int{"seq": 2}); err == nil {
		t.Fatal("expected writeExclusiveJSONInRoot to refuse overwrite")
	}
	_ = os.Remove(filepath.Join(deckDir, "alpha.json"))
	_ = os.Remove(filepath.Join(deckDir, "000001.json"))

	badArtifacts := []Artifact{
		{ID: "x1", Kind: "unknown", Title: "bad kind"},
		{ID: "x2", Kind: KindArtboard, Title: "no groups"},
		{ID: "x3", Kind: KindDecision, Title: "empty decision"},
		{ID: "x4", Kind: KindWhiteboard, Title: "no nodes"},
		{ID: "x5", Kind: KindReport, Title: "bad status", Checks: []ReportCheck{{ID: "c1", Name: "n", Status: "maybe"}}},
	}
	for _, a := range badArtifacts {
		if err := a.Validate(); err == nil {
			t.Fatalf("Validate(%+v) = nil, want error", a)
		}
	}

	// Symlink inside .alva-deck/ must be rejected on Read and skipped on List.
	outside := filepath.Join(t.TempDir(), "secret.json")
	if err := os.WriteFile(outside, []byte(`{"id":"sym","kind":"report","title":"secret","metrics":[{"label":"m","value":"1"}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	deck := filepath.Join(root, DeckDir)
	if err := os.MkdirAll(deck, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, filepath.Join(deck, "sym.json")); err != nil {
		t.Fatal(err)
	}
	if _, err := Read(root, "sym"); err == nil {
		t.Fatal("Read accepted symlink artifact")
	}
	if items, err := List(root); err != nil || len(items) != 0 {
		t.Fatalf("List included symlink artifact: %+v %v", items, err)
	}

	// Symlinked feedback directory must be rejected via *os.Root.
	outsideFB := t.TempDir()
	if err := os.Symlink(outsideFB, filepath.Join(deck, FeedbackDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := SaveFeedback(root, Feedback{ArtifactID: "sym", SummaryNote: "escape"}); !errors.Is(err, ErrSymlink) {
		t.Fatalf("SaveFeedback into symlink dir err = %v, want ErrSymlink", err)
	}

	// Symlinked .alva-deck directory itself must be rejected.
	root2 := t.TempDir()
	if err := os.Symlink(outsideFB, filepath.Join(root2, DeckDir)); err != nil {
		t.Fatal(err)
	}
	if _, err := List(root2); !errors.Is(err, ErrSymlink) {
		t.Fatalf("List on symlink .alva-deck err = %v, want ErrSymlink", err)
	}
}

func TestServeMCPRoundTripAndConcurrentCancellation(t *testing.T) {
	root := t.TempDir()
	// Phase 1: initialize + write artifact sequentially (so later concurrent reads see it).
	reqs1 := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"ping"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":6,"method":"tools/call","params":{"name":"deck_write","arguments":{"artifact":{"id":"custom-rep","kind":"report","title":"自检","metrics":[{"label":"项","value":"1"}]}}}}`,
	}, "\n") + "\n"
	var out1 bytes.Buffer
	if err := ServeMCP(t.Context(), root, strings.NewReader(reqs1), &out1); err != nil {
		t.Fatalf("ServeMCP phase 1: %v", err)
	}

	// Phase 2: concurrent read/list/init/panel-view/wait(0)/bad-path batch.
	reqs2 := strings.Join([]string{
		`{"jsonrpc":"2.0","id":4,"method":"tools/call","params":{"name":"deck_init_demo","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":5,"method":"tools/call","params":{"name":"deck_list","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"deck_read","arguments":{"id":"custom-rep"}}}`,
		`{"jsonrpc":"2.0","id":8,"method":"tools/call","params":{"name":"deck_get_feedback","arguments":{"id":"custom-rep"}}}`,
		`{"jsonrpc":"2.0","id":9,"method":"tools/call","params":{"name":"deck_read","arguments":{"id":"../bad"}}}`,
		`{"jsonrpc":"2.0","id":10,"method":"tools/call","params":{"name":"deck_panel_view","arguments":{}}}`,
		`{"jsonrpc":"2.0","id":11,"method":"tools/call","params":{"name":"deck_wait_feedback","arguments":{"id":"custom-rep","timeout_ms":0}}}`,
	}, "\n") + "\n"

	var out2 bytes.Buffer
	if err := ServeMCP(t.Context(), root, strings.NewReader(reqs2), &out2); err != nil {
		t.Fatalf("ServeMCP phase 2: %v", err)
	}
	lines := append(
		strings.Split(strings.TrimSpace(out1.String()), "\n"),
		strings.Split(strings.TrimSpace(out2.String()), "\n")...,
	)
	if len(lines) != 11 {
		t.Fatalf("got %d responses, want 11 (notification must not respond):\n%s\n%s", len(lines), out1.String(), out2.String())
	}

	byID := map[int]map[string]any{}
	for _, line := range lines {
		var m map[string]any
		if err := json.Unmarshal([]byte(line), &m); err != nil {
			t.Fatalf("invalid json response %q: %v", line, err)
		}
		id := int(m["id"].(float64))
		byID[id] = m
	}

	initRes := byID[1]["result"].(map[string]any)
	if initRes["protocolVersion"] != mcpProtocolVersion {
		t.Fatalf("protocolVersion = %v", initRes["protocolVersion"])
	}
	tools := byID[3]["result"].(map[string]any)["tools"].([]any)
	if len(tools) != 9 {
		t.Fatalf("tools/list len = %d, want 9", len(tools))
	}
	if isErr, _ := byID[7]["result"].(map[string]any)["isError"].(bool); isErr {
		t.Fatalf("deck_read failed: %v", byID[7])
	}
	if isErr, _ := byID[9]["result"].(map[string]any)["isError"].(bool); !isErr {
		t.Fatalf("path traversal should return isError=true: %v", byID[9])
	}
	pvText := byID[10]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(pvText, DeclarativePanelSchema) {
		t.Fatalf("deck_panel_view missing schema: %s", pvText)
	}
	waitText := byID[11]["result"].(map[string]any)["content"].([]any)[0].(map[string]any)["text"].(string)
	if !strings.Contains(waitText, `"status": "timeout"`) {
		t.Fatalf("deck_wait_feedback(0) unexpected: %s", waitText)
	}

	// Concurrent cancellation via notifications/cancelled: blocking wait must NOT
	// block subsequent ping, and cancelling the wait must omit its response.
	inR, inW := io.Pipe()
	var concOut bytes.Buffer
	done := make(chan error, 1)
	go func() {
		done <- ServeMCP(t.Context(), root, inR, &concOut)
	}()
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":100,"method":"tools/call","params":{"name":"deck_wait_feedback","arguments":{"id":"custom-rep","timeout_ms":10000,"waiter_id":"w-mcp"}}}`+"\n")
	// Wait until waiter lease is registered.
	deadline := time.Now().Add(2 * time.Second)
	for time.Now().Before(deadline) {
		if st, _ := ReadAgentState(root, "custom-rep"); st.Waiter != nil {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","id":101,"method":"ping"}`+"\n")
	_, _ = io.WriteString(inW, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":100}}`+"\n")
	_ = inW.Close()
	if err := <-done; err != nil {
		t.Fatalf("concurrent ServeMCP: %v", err)
	}
	concLines := strings.Split(strings.TrimSpace(concOut.String()), "\n")
	if len(concLines) != 1 || !strings.Contains(concLines[0], `"id":101`) {
		t.Fatalf("expected only ping response 101 after cancelling 100, got: %q", concOut.String())
	}
	if st, _ := ReadAgentState(root, "custom-rep"); st.Waiter != nil {
		t.Fatalf("expected cancelled MCP waiter lease cleaned up, got %+v", st.Waiter)
	}

	// Verify WaitFeedback(auto_ack=false) records DeliveredSeq even after waiter lease clears.
	if _, err := SaveFeedback(root, Feedback{ArtifactID: "custom-rep", SummaryNote: "deliver me"}); err != nil {
		t.Fatal(err)
	}
	wRes, err := WaitFeedback(t.Context(), WaitRequest{Root: root, ArtifactID: "custom-rep", TimeoutMS: 1000, AutoAck: false})
	if err != nil || wRes.Status != "submitted" || wRes.LatestSeq == 0 {
		t.Fatalf("WaitFeedback(auto_ack=false) failed: %+v err=%v", wRes, err)
	}
	if st, err := ReadAgentState(root, "custom-rep"); err != nil || st.DeliveredSeq < wRes.LatestSeq || st.AckedSeq != 0 {
		t.Fatalf("expected DeliveredSeq >= %d with AckedSeq=0, got %+v err=%v", wRes.LatestSeq, st, err)
	}

	// Verify ping stays responsive even when all 16 MCP concurrency slots are saturated.
	satR, satW := io.Pipe()
	var satOut bytes.Buffer
	satDone := make(chan error, 1)
	go func() {
		satDone <- ServeMCP(t.Context(), root, satR, &satOut)
	}()
	for i := 1; i <= maxConcurrentMCPCalls; i++ {
		_, _ = fmt.Fprintf(satW, `{"jsonrpc":"2.0","id":%d,"method":"tools/call","params":{"name":"deck_wait_feedback","arguments":{"id":"custom-rep","min_seq":999,"timeout_ms":10000,"waiter_id":"sat-%d"}}}`+"\n", 200+i, i)
	}
	time.Sleep(40 * time.Millisecond)
	// Send ping while all 16 slots are busy; must succeed immediately without -32000.
	_, _ = io.WriteString(satW, `{"jsonrpc":"2.0","id":999,"method":"ping"}`+"\n")
	// Cancel all 16 waits and close input.
	for i := 1; i <= maxConcurrentMCPCalls; i++ {
		_, _ = fmt.Fprintf(satW, `{"jsonrpc":"2.0","method":"notifications/cancelled","params":{"requestId":%d}}`+"\n", 200+i)
	}
	_ = satW.Close()
	if err := <-satDone; err != nil {
		t.Fatalf("saturated ServeMCP: %v", err)
	}
	if !strings.Contains(satOut.String(), `"id":999,"result":{}`) {
		t.Fatalf("expected ping 999 to succeed under 16-slot saturation, got: %q", satOut.String())
	}
}
