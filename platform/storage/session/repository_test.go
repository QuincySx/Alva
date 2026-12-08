package session

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/platform/storage"
	agentcontext "github.com/QuincySx/Alva/sdk/agent/context"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func conversation(text string) abi.SessionRecord {
	message := wire.TextMessage(wire.RoleUser, text)
	return abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordConversation, Message: &message})
}
func repoSession(t *testing.T) (*Repository, storage.Session) {
	t.Helper()
	r, err := Open(context.Background(), filepath.Join(t.TempDir(), "private"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := r.Close(); err != nil {
			t.Error(err)
		}
	})
	s, err := r.Create(context.Background(), "owner", "native", "")
	if err != nil {
		t.Fatal(err)
	}
	return r, s
}

func TestAtomicAppendReopenAndUnknownExtensions(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	r, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Create(ctx, "owner", "native", "")
	if err != nil {
		t.Fatal(err)
	}
	bad := conversation("bad")
	bad.SchemaVersion = 2
	if _, err = s.AppendRecords(ctx, []abi.SessionRecord{conversation("must rollback"), bad}); err == nil {
		t.Fatal("invalid batch accepted")
	}
	page, err := r.Page(ctx, "owner", "native", 0, 100, 0)
	if err != nil || len(page.Entries) != 0 {
		t.Fatalf("partial append: %+v %v", page, err)
	}
	ext := abi.SessionRecord{Kind: abi.RecordExtension, Namespace: "example.future", Type: "opaque", SchemaVersion: 37, Payload: json.RawMessage(`{"future":"原样🙂"}`)}
	committed, err := s.AppendRecords(ctx, []abi.SessionRecord{conversation("hello"), ext})
	if err != nil {
		t.Fatal(err)
	}
	if committed[0].Message.ID != committed[0].ID || committed[1].Parent.RecordID != committed[0].ID {
		t.Fatal("message/causal identities missing")
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	s, err = r.OpenSession(ctx, "owner", "native")
	if err != nil {
		t.Fatal(err)
	}
	records, err := s.Records(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	if len(records) != 2 || string(records[1].Payload) != string(ext.Payload) || records[1].SchemaVersion != 37 {
		t.Fatalf("facts changed: %#v", records)
	}
	page, err = r.Page(ctx, "owner", "native", 0, 1, 0)
	if err != nil || !page.Entries[0].Time.Equal(records[0].Time) || !page.HasMore {
		t.Fatalf("metadata differs: %+v %v", page, err)
	}
}

func TestDuplicateOutcomeRollsBackArtifactsAndAllFacts(t *testing.T) {
	t.Parallel()
	r, s := repoSession(t)
	ctx := context.Background()
	intent := abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "same"}})
	if _, err := s.AppendRecords(ctx, []abi.SessionRecord{intent, intent}); err == nil {
		t.Fatal("duplicate intent accepted")
	}
	var records, artifacts int
	r.db.QueryRow("SELECT count(*) FROM records").Scan(&records)
	r.db.QueryRow("SELECT count(*) FROM artifacts").Scan(&artifacts)
	if records != 0 || artifacts != 0 {
		t.Fatalf("rollback leaked facts/artifacts: %d %d", records, artifacts)
	}
	if _, err := s.AppendRecords(ctx, []abi.SessionRecord{abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "unknown", Status: abi.OutcomeSucceeded}})}); err == nil {
		t.Fatal("orphan outcome accepted")
	}
}

func TestMetadataInspectionDoesNotLoadCorruptRecordBody(t *testing.T) {
	t.Parallel()
	r, s := repoSession(t)
	ctx := context.Background()
	if _, err := s.AppendRecords(ctx, []abi.SessionRecord{conversation(strings.Repeat("日志🙂", 10000))}); err != nil {
		t.Fatal(err)
	}
	page, err := r.Page(ctx, "owner", "native", 0, 1, 0)
	if err != nil {
		t.Fatal(err)
	}
	key, _ := artifactID(page.Entries[0].Value.URI)
	if _, err = r.db.Exec("UPDATE artifact_chunks SET data=? WHERE artifact_id=? AND chunk_index=0", []byte("corrupt"), key); err != nil {
		t.Fatal(err)
	}
	if _, err = r.OpenSession(ctx, "owner", "native"); err != nil {
		t.Fatal("cold lookup loaded body", err)
	}
	if metadata, err := r.Page(ctx, "owner", "native", 0, 1, 0); err != nil || len(metadata.Entries) != 1 {
		t.Fatalf("metadata restored runtime: %v", err)
	}
	if _, err = s.Records(ctx, 0); err == nil {
		t.Fatal("corrupt body restored")
	}
	if _, err = r.ReadArtifact(ctx, "owner", "native", page.Entries[0].Value.URI, 0, 100); err == nil {
		t.Fatal("corrupt range delivered")
	}
}

func TestOwnerAndSessionBoundArtifactsCannotBeReadByHashOrURI(t *testing.T) {
	t.Parallel()
	r, _ := repoSession(t)
	ctx := context.Background()
	if _, err := r.Create(ctx, "other", "foreign", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Create(ctx, "owner", "sibling", ""); err != nil {
		t.Fatal(err)
	}
	backend, err := r.BoundReferences(ctx, "owner", "native")
	if err != nil {
		t.Fatal(err)
	}
	reference, err := backend.StoreText(ctx, "private source")
	if err != nil {
		t.Fatal(err)
	}
	for _, scope := range [][2]string{{"other", "native"}, {"other", "foreign"}, {"owner", "sibling"}} {
		if _, err := r.ReadArtifact(ctx, scope[0], scope[1], reference.URI, 0, 100); !errors.Is(err, storage.ErrNotFound) {
			t.Fatalf("foreign scope granted: %v", err)
		}
	}
	if _, err := r.ReadArtifact(ctx, "owner", "native", "alva-artifact://"+reference.SHA256, 0, 100); err == nil {
		t.Fatal("hash granted global read")
	}
	if _, err := r.OpenSession(ctx, "owner", "missing"); !errors.Is(err, storage.ErrNotFound) {
		t.Fatal(err)
	}
	list, _ := r.List(ctx, "owner", "", 100)
	if len(list.Sessions) != 2 {
		t.Fatal("unknown lookup created session")
	}
}

func TestReferenceToolsRecoverOnlyAuthorizedLookupMisses(t *testing.T) {
	r, log := repoSession(t)
	ctx := t.Context()
	refs, err := r.BoundReferences(ctx, "owner", log.ID())
	if err != nil {
		t.Fatal(err)
	}
	ref, err := refs.StoreText(ctx, "original")
	if err != nil {
		t.Fatal(err)
	}
	check := func(sessionID, uri string, wantRecoverable bool, wantCause error) {
		t.Helper()
		for _, tool := range []abi.Tool{agentcontext.NewReferenceReadTool(refs, log.ID()), agentcontext.NewReferenceSearchTool(refs, log.ID())} {
			args := map[string]string{"uri": uri}
			if tool.Name() == "context_search" {
				args["query"] = "original"
			}
			raw, _ := json.Marshal(args)
			_, err := tool.Execute(ctx, abi.ToolExecutionContext{SessionID: sessionID}, wire.ToolCall{ID: "check", Name: tool.Name(), Arguments: raw})
			if err == nil || errors.As(err, new(*abi.ToolFailedError)) != wantRecoverable || wantCause != nil && !errors.Is(err, wantCause) {
				t.Fatalf("%s session %q, uri %q: %v", tool.Name(), sessionID, uri, err)
			}
		}
	}
	missing := "alva-artifact://" + strings.Repeat("0", 32)
	check(log.ID(), missing, true, storage.ErrNotFound)
	check("foreign", missing, false, nil)

	if _, err := r.db.Exec("DELETE FROM artifact_chunks WHERE artifact_id=?", strings.TrimPrefix(ref.URI, "alva-artifact://")); err != nil {
		t.Fatal(err)
	}
	check(log.ID(), ref.URI, false, nil)
	if _, err := r.db.Exec("UPDATE sessions SET owner=? WHERE id=?", "another-owner", log.ID()); err != nil {
		t.Fatal(err)
	}
	check(log.ID(), missing, false, storage.ErrNotFound)
	if err := r.Close(); err != nil {
		t.Fatal(err)
	}
	check(log.ID(), missing, false, storage.ErrClosed)
}

func TestUnicodeReferencesBoundedReadsAndCrossChunkLiteralSearch(t *testing.T) {
	t.Parallel()
	r, _ := repoSession(t)
	ctx := context.Background()
	backend, _ := r.BoundReferences(ctx, "owner", "native")
	body := strings.Repeat("a", 4090) + "日志🙂跨块 needle" + strings.Repeat("尾🙂", 2000)
	reference, err := backend.StoreText(ctx, body)
	if err != nil {
		t.Fatal(err)
	}
	page, err := backend.ReadText(ctx, reference.URI, 4090, 4096)
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Text) > 4096 || !utf8.ValidString(page.Text) || page.NextOffset <= page.Offset || !page.Truncated {
		t.Fatalf("invalid bounded Unicode page: %+v", page)
	}
	if _, err = backend.ReadText(ctx, reference.URI, 4091, 100); err == nil {
		t.Fatal("mid-rune read accepted")
	}
	matches, err := backend.SearchText(ctx, reference.URI, "日志🙂跨块", 20)
	if err != nil {
		t.Fatal(err)
	}
	if len(matches) != 1 || matches[0].Offset != 4090 || len(matches[0].Text) > 256 {
		t.Fatalf("cross-boundary literal match lost: %+v", matches)
	}
	if _, err = backend.SearchText(ctx, reference.URI, "[", 1); err != nil {
		t.Fatal("literal search treated regex as expression", err)
	}
}

func TestRecoveryMarksUnknownWithoutReplayingOrImplicitReads(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	r, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	s, _ := r.Create(ctx, "owner", "native", "")
	call := wire.ToolCall{ID: "call", Name: "external_side_effect", Arguments: []byte(`{}`)}
	message := wire.Message{Role: wire.RoleAssistant, Content: []wire.ContentBlock{{Kind: wire.ContentToolCall, ToolCall: &call}}}
	batch := []abi.SessionRecord{abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "unresolved-model"}}), abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordConversation, Message: &message}), abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "interrupted-run", Call: call}})}
	if _, err = s.AppendRecords(ctx, batch); err != nil {
		t.Fatal(err)
	}
	r.Close()
	r, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	before, _ := r.Page(ctx, "owner", "native", 0, 100, 0)
	if before.HighWater != 3 {
		t.Fatal("Open replayed/recovered implicitly")
	}
	report, err := r.Recover(ctx, "owner", "native")
	if err != nil {
		t.Fatal(err)
	}
	if report.ModelIntents != 1 || report.UnknownToolExecutions != 1 {
		t.Fatalf("wrong recovery: %+v", report)
	}
	s, _ = r.OpenSession(ctx, "owner", "native")
	records, err := s.Records(ctx, 0)
	if err != nil {
		t.Fatal(err)
	}
	unknown := false
	outcome := false
	for _, record := range records {
		if record.Namespace == "alva.native.recovery" {
			unknown = strings.Contains(string(record.Payload), "unknown")
		}
		if record.ToolOutcome != nil {
			outcome = record.ToolOutcome.Status == abi.OutcomeCancelled && strings.Contains(record.ToolOutcome.Error, "unknown")
		}
	}
	if !unknown || !outcome {
		t.Fatal("interruption pretended to be success/not-executed")
	}
	again, err := r.Recover(ctx, "owner", "native")
	if err != nil || again != (storage.RecoveryReport{}) {
		t.Fatalf("recovery repeated work: %+v %v", again, err)
	}
}

func TestRunClaimPreventsRecoveryAndConcurrentExecution(t *testing.T) {
	t.Parallel()
	r, _ := repoSession(t)
	ctx := context.Background()
	_, release, err := r.BeginRun(ctx, "owner", "native")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = r.Recover(ctx, "owner", "native"); !errors.Is(err, storage.ErrActive) {
		t.Fatalf("live recovery allowed: %v", err)
	}
	if _, _, err = r.BeginRun(ctx, "owner", "native"); !errors.Is(err, storage.ErrActive) {
		t.Fatal("parallel run claim granted")
	}
	if err = r.Close(); err == nil {
		t.Fatal("live repo closed")
	}
	release()
	release()
}

func TestTenThousandMetadataRowsUseStableHighWaterAndBoundedPages(t *testing.T) {
	t.Parallel()
	if testing.Short() {
		t.Skip("10k durable stress fixture")
	}
	r, s := repoSession(t)
	ctx := context.Background()
	for batch := 0; batch < 40; batch++ {
		records := make([]abi.SessionRecord, 250)
		for index := range records {
			records[index] = abi.SessionRecord{Kind: abi.RecordExtension, Namespace: "fixture", Type: "event", SchemaVersion: 1, Payload: []byte(`{"message":"needle [literal] 日志"}`)}
		}
		if _, err := s.AppendRecords(ctx, records); err != nil {
			t.Fatal(err)
		}
	}
	first, err := r.Page(ctx, "owner", "native", 0, 100, 0)
	if err != nil || first.HighWater != 10000 || len(first.Entries) != 100 || !first.HasMore {
		t.Fatalf("first page %+v %v", first, err)
	}
	if _, err = s.AppendRecords(ctx, []abi.SessionRecord{conversation("new after snapshot")}); err != nil {
		t.Fatal(err)
	}
	count := len(first.Entries)
	cursor := first.Next
	for cursor < first.HighWater {
		page, err := r.Page(ctx, "owner", "native", cursor, 100, first.HighWater)
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Entries) > 100 {
			t.Fatal("unbounded page")
		}
		count += len(page.Entries)
		cursor = page.Next
	}
	if count != 10000 {
		t.Fatalf("snapshot drifted: %d", count)
	}
	search, err := r.Search(ctx, "owner", "native", "[literal]", 0, 20, first.HighWater)
	if err != nil || len(search.Matches) != 20 || !search.HasMore {
		t.Fatalf("literal bounded search: %+v %v", search, err)
	}
	if _, err = s.Records(ctx, 0); err == nil {
		t.Fatal("full runtime restore silently exceeded hard budget")
	}
}

// A schema v3 database (before tool-time columns) is upgraded in place: its
// rows stay readable with zero instants and nothing is backfilled or rewritten.
func TestSchemaV3RowsReadZeroToolInstantsAfterUpgrade(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	r, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	s, err := r.Create(ctx, "owner", "native", "")
	if err != nil {
		t.Fatal(err)
	}
	started := time.Date(2026, 11, 7, 9, 0, 0, 0, time.UTC)
	intent := abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "old", Name: "echo", Arguments: json.RawMessage(`{}`)}}})
	outcome := abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run", CallID: "old", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "old"}, StartedAt: started, EndedAt: started.Add(time.Second)}})
	if _, err = s.AppendRecords(ctx, []abi.SessionRecord{intent}); err != nil {
		t.Fatal(err)
	}
	if _, err = s.AppendRecords(ctx, []abi.SessionRecord{outcome}); err != nil {
		t.Fatal(err)
	}
	// Recreate the v3 layout: the observation columns did not exist yet.
	if _, err = r.db.ExecContext(ctx, `ALTER TABLE records DROP COLUMN started_ns; ALTER TABLE records DROP COLUMN ended_ns; PRAGMA user_version=3;`); err != nil {
		t.Fatal(err)
	}
	if err = r.Close(); err != nil {
		t.Fatal(err)
	}
	r, err = Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var version int
	if err = r.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 4 {
		t.Fatal("v3 database was not upgraded to v4", version, err)
	}
	page, err := r.PageBefore(ctx, "owner", "native", 0, 10, 0)
	if err != nil || len(page.Entries) != 2 {
		t.Fatal("upgraded rows unreadable", page, err)
	}
	old := page.Entries[1]
	if old.CallID != "old" || old.Status != abi.OutcomeSucceeded || !old.StartedAt.IsZero() || !old.EndedAt.IsZero() {
		t.Fatal("pre-upgrade row lost pairing or gained backfilled instants", old)
	}
	s, err = r.OpenSession(ctx, "owner", "native")
	if err != nil {
		t.Fatal(err)
	}
	fresh := intent
	fresh.ToolIntent = &abi.ToolIntent{RunID: "run", Call: wire.ToolCall{ID: "new", Name: "echo", Arguments: json.RawMessage(`{}`)}}
	if _, err = s.AppendRecords(ctx, []abi.SessionRecord{fresh}); err != nil {
		t.Fatal(err)
	}
	next := outcome
	next.ToolOutcome = &abi.ToolOutcome{RunID: "run", CallID: "new", Status: abi.OutcomeSucceeded, Result: wire.ToolResult{CallID: "new"}, StartedAt: started, EndedAt: started.Add(2 * time.Second)}
	if _, err = s.AppendRecords(ctx, []abi.SessionRecord{next}); err != nil {
		t.Fatal(err)
	}
	page, err = r.Page(ctx, "owner", "native", 2, 10, 0)
	if err != nil || len(page.Entries) != 2 || !page.Entries[1].StartedAt.Equal(started) || !page.Entries[1].EndedAt.Equal(started.Add(2*time.Second)) {
		t.Fatal("post-upgrade tool outcome lost its instants", page, err)
	}
}

func TestFreshRepositoryV4AndLeftJoinCorruptArtifactMismatch(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	dir := filepath.Join(t.TempDir(), "private")
	r, err := Open(ctx, dir)
	if err != nil {
		t.Fatal(err)
	}
	defer r.Close()
	var version int
	if err := r.db.QueryRowContext(ctx, "PRAGMA user_version").Scan(&version); err != nil || version != 4 {
		t.Fatalf("fresh user_version = %d, %v (want 4)", version, err)
	}
	s1, err := r.Create(ctx, "owner", "s1", "")
	if err != nil {
		t.Fatal(err)
	}
	s2, err := r.Create(ctx, "owner", "s2", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s1.AppendRecords(ctx, []abi.SessionRecord{conversation("one")}); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.AppendRecords(ctx, []abi.SessionRecord{conversation("two")}); err != nil {
		t.Fatal(err)
	}
	var otherArtID string
	if err := r.db.QueryRowContext(ctx, "SELECT artifact_id FROM records WHERE session_id='s2'").Scan(&otherArtID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.db.ExecContext(ctx, "UPDATE records SET artifact_id=? WHERE session_id='s1'", otherArtID); err != nil {
		t.Fatal(err)
	}
	if _, err := r.Page(ctx, "owner", "s1", 0, 10, 0); err == nil {
		t.Fatal("Page silently dropped record with cross-session artifact")
	}
	if _, err := r.PageBefore(ctx, "owner", "s1", 0, 10, 0); err == nil {
		t.Fatal("PageBefore silently dropped record with cross-session artifact")
	}
}

func TestAppendRecordsSameBatchParentAndIntentOutcomeLinksAndPageChildLinks(t *testing.T) {
	t.Parallel()
	r, s := repoSession(t)
	ctx := context.Background()
	call := wire.ToolCall{ID: "c1", Name: "agent", Arguments: json.RawMessage(`{"task":"run"}`)}
	res := wire.ToolResult{CallID: "c1", Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "done"}}}
	batch := []abi.SessionRecord{
		abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "req-1"}}),
		abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "req-1", Status: abi.OutcomeSucceeded}}),
		abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run-1", Call: call}}),
		abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: "run-1", CallID: "c1", Status: abi.OutcomeSucceeded, Result: res}}),
	}
	committed, err := s.AppendRecords(ctx, batch)
	if err != nil {
		t.Fatal(err)
	}
	if len(committed) != 4 || committed[1].Parent.RecordID != committed[0].ID || committed[2].Parent.RecordID != committed[1].ID || committed[3].Parent.RecordID != committed[2].ID {
		t.Fatalf("unexpected same-batch causal chain: %+v", committed)
	}
	// Verify second batch picks up committed previous record ID and PageChildLinks verifies children.
	call2 := wire.ToolCall{ID: "c2", Name: "agent", Arguments: json.RawMessage(`{"task":"sub"}`)}
	committed2, err := s.AppendRecords(ctx, []abi.SessionRecord{
		abi.BuiltinRecord(abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: "run-2", Call: call2}}),
	})
	if err != nil || committed2[0].Parent.RecordID != committed[3].ID {
		t.Fatalf("second batch parent mismatch: %+v %v", committed2, err)
	}
	if _, err := r.CreateChild(ctx, "owner", s.ID(), "child-1", "run-1", "c1", "scope-1"); err != nil {
		t.Fatal(err)
	}
	if _, err := r.CreateChild(ctx, "owner", s.ID(), "child-2", "run-2", "c2", "scope-2"); err != nil {
		t.Fatal(err)
	}
	links, err := r.PageChildLinks(ctx, "owner", s.ID(), 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	if len(links) != 2 || links[0].ChildID != "child-1" || links[0].OutcomeSequence != 4 || links[1].ChildID != "child-2" || links[1].OutcomeSequence != 0 {
		t.Fatalf("PageChildLinks mismatch: %+v", links)
	}
}
