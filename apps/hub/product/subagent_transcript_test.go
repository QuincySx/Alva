// INPUT: Actual private product/native SQLite, the registered RepositoryInspector presenting events, typed child links written through the native repository and product Blocks/Interactions
// OUTPUT: Sub-agent conversation location (live link or bounded lookup), bounded Tail/Older paging, Newer streaming, tool displays across a page edge, pending requests bound inline, the live draft and its supersession, settled ends and unsupported engines
// POS: [L7 Hub product test] The child view is the shared Message Stream projection over the child's own native records, read in bounded pages without a model or Agent restore
package product

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

// childFixture is a parent Turn with one open agent call and its linked child.
type childFixture struct {
	*traceFixture
	child  storage.Session
	link   uint64
	call   string
	native string
}

func newChildFixture(t *testing.T) *childFixture {
	t.Helper()
	f := newTraceFixture(t)
	f.turn(t, traceTurn{tools: 1, open: true})
	child, err := f.s.Repository.CreateChild(t.Context(), f.session.ID, f.native, "native-child", "run-1", "call-0", "scope")
	if err != nil {
		t.Fatal(err)
	}
	return &childFixture{traceFixture: f, child: child.Session, link: child.Link.Sequence, call: "call-0", native: "native-child"}
}

func (f *childFixture) add(t *testing.T, records ...abi.SessionRecord) []abi.SessionRecord {
	t.Helper()
	for i := range records {
		records[i] = abi.BuiltinRecord(records[i])
	}
	committed, err := f.child.AppendRecords(t.Context(), records)
	if err != nil {
		t.Fatal(err)
	}
	return committed
}

func toolIntent(run, call, name, args string) abi.SessionRecord {
	return abi.SessionRecord{Kind: abi.RecordToolIntent, ToolIntent: &abi.ToolIntent{RunID: run, Call: wire.ToolCall{ID: call, Name: name, Arguments: json.RawMessage(args)}}}
}

func toolOutcome(run, call, text string, failed bool) abi.SessionRecord {
	status := abi.OutcomeSucceeded
	if failed {
		status = abi.OutcomeFailed
	}
	return abi.SessionRecord{Kind: abi.RecordToolOutcome, ToolOutcome: &abi.ToolOutcome{RunID: run, CallID: call, Status: status, Result: wire.ToolResult{CallID: call, IsError: failed, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: text}}}}}
}

func (f *childFixture) row() Subagent {
	return Subagent{Key: "k", CallID: f.call, ChildSessionID: f.native, Task: "子任务", State: SubagentRunning, Live: true}
}

func blockKinds(blocks []Block) string {
	var kinds []string
	for _, b := range blocks {
		kinds = append(kinds, string(b.Kind))
	}
	return strings.Join(kinds, ",")
}

func TestSubagentConversationProjectsTheChildsOwnRecords(t *testing.T) {
	f := newChildFixture(t)
	f.add(t,
		abi.SessionRecord{Kind: abi.RecordConversation, Message: message(wire.RoleUser, "调查失败的测试")},
		abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "c-1"}},
		abi.SessionRecord{Kind: abi.RecordConversation, Message: message(wire.RoleAssistant, "我先看看测试文件。")},
		toolIntent("c-run", "read-1", "read_file", `{"path":"main_test.go"}`),
		toolIntent("c-run", "sh-1", "execute_shell", `{"command":"go test ./..."}`),
	)
	f.add(t, filler(25)...) // the outcome lands a page after its intent
	f.add(t, toolOutcome("c-run", "read-1", "package main", false), abi.SessionRecord{Kind: abi.RecordConversation, Message: &wire.Message{Role: wire.RoleTool, Content: []wire.ContentBlock{{Kind: wire.ContentText, Text: "package main"}}}})
	svc := f.s.SubagentTranscripts
	parent := f.target()
	// The live link names the child directly; a block-only row finds it.
	target, err := svc.Locate(t.Context(), parent, Subagent{ChildLink: f.link, ChildSessionID: f.native}, 0)
	if err != nil || len(target.Path) != 1 || target.Path[0].LinkSequence != f.link {
		t.Fatal("live link", target, err)
	}
	found, err := svc.Locate(t.Context(), parent, Subagent{CallID: f.call, ChildSessionID: f.native}, 0)
	if err != nil || len(found.Path) != 1 || found.Path[0].LinkSequence != f.link {
		t.Fatal("bounded link lookup", found, err)
	}
	byCall, err := svc.Locate(t.Context(), parent, Subagent{CallID: f.call}, 0)
	if err != nil || byCall.Path[0].LinkSequence != f.link {
		t.Fatal("lookup by the call's intent", byCall, err)
	}
	if _, err = svc.Locate(t.Context(), parent, Subagent{CallID: "other", ChildSessionID: "native-other"}, 0); err == nil {
		t.Fatal("another child's link was accepted")
	}
	chunk, err := svc.Tail(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	w := NewTranscriptWindow(0)
	w.Reset(chunk)
	blocks := w.Blocks()
	if got := blockKinds(blocks); got != "user,reply,tool,tool" {
		t.Fatalf("blocks %s: %+v", got, blocks)
	}
	user, reply, read, shell := blocks[0], blocks[1], blocks[2], blocks[3]
	attempt := subagentAttemptID(f.native)
	if user.Text != "调查失败的测试" || reply.Text != "我先看看测试文件。" || reply.Status != BlockStatusCompleted || reply.Ref == nil || reply.Ref.SessionID != f.native {
		t.Fatalf("messages: %+v %+v", user, reply)
	}
	if read.ID != attempt+"/read-1" || read.NativeSessionID != f.native || read.Status != BlockStatusCompleted || read.Text != "package main" ||
		read.Tool == nil || read.Tool.Kind != engine.ToolRead || read.Tool.Path != "main_test.go" {
		t.Fatalf("read across a page edge: %+v %+v", read, read.Tool)
	}
	if shell.Status != BlockStatusRunning || shell.Tool == nil || shell.Tool.Kind != engine.ToolCommand || shell.Tool.Command != "go test ./..." {
		t.Fatalf("open command: %+v %+v", shell, shell.Tool)
	}
	// The window covers what it read, filler records included, so following
	// does not read them again.
	if w.Last() != chunk.Last || w.MoreBefore() {
		t.Fatalf("window cursors: last %d of %d, more %v", w.Last(), chunk.Last, w.MoreBefore())
	}

	// A pending request of this child sits after the call that asks; another
	// child's request is not shown here.
	pending := []Interaction{
		{NativeSessionID: f.native, CallID: "sh-1", View: InteractionView{Kind: InteractionKindPermission, State: InteractionWaiting}, request: "a-1", path: pathApproval},
		{NativeSessionID: "native-other", CallID: "x", View: InteractionView{Kind: InteractionKindPermission, State: InteractionWaiting}, request: "a-2", path: pathApproval},
	}
	row := f.row()
	bound, actions := ProjectSubagentConversation(blocks, row, pending)
	if got := blockKinds(bound); got != "user,reply,tool,tool,interaction" || len(actions) != 1 {
		t.Fatalf("bound %s, actions %d", got, len(actions))
	}
	if bound[3].Status != BlockStatusWaiting || actions[bound[4].ID].Key() != pending[0].Key() || bound[4].Interaction.Tool == nil || bound[4].Interaction.Tool.Command != "go test ./..." {
		t.Fatalf("request not inline: %+v %+v", bound[3], bound[4])
	}

	// The streaming reply shows as a running block until its commit is read.
	row.Reply, row.ReplyAfter = "测试失败的原因是", reply.Ref.Sequence
	drafted, _ := ProjectSubagentConversation(blocks, row, nil)
	if last := drafted[len(drafted)-1]; last.Kind != BlockKindReply || last.Status != BlockStatusRunning || last.Text != row.Reply || last.ID != attempt+subagentDraftID {
		t.Fatalf("draft: %+v", last)
	}
	committed := f.add(t,
		toolOutcome("c-run", "sh-1", "FAIL main_test.go:12", true),
		abi.SessionRecord{Kind: abi.RecordModelIntent, ModelIntent: &abi.ModelIntent{RequestID: "c-2"}},
		abi.SessionRecord{Kind: abi.RecordConversation, Message: message(wire.RoleAssistant, "测试失败的原因是断言写反了。")},
		abi.SessionRecord{Kind: abi.RecordModelOutcome, ModelOutcome: &abi.ModelOutcome{RequestID: "c-2", Status: abi.OutcomeSucceeded}},
	)
	newer, err := svc.Newer(t.Context(), target, w.Last())
	if err != nil {
		t.Fatal(err)
	}
	w.ApplyNewer(newer)
	blocks = w.Blocks()
	if got := blockKinds(blocks); got != "user,reply,tool,tool,reply" || blocks[3].Status != BlockStatusFailed || blocks[4].Text != "测试失败的原因是断言写反了。" {
		t.Fatalf("newer %s: %+v", got, blocks)
	}
	if w.Last() != committed[3].Sequence {
		t.Fatal("newer cursor", w.Last(), committed[3].Sequence)
	}
	if superseded, _ := ProjectSubagentConversation(blocks, row, nil); len(superseded) != len(blocks) {
		t.Fatal("the committed reply did not replace its draft", blockKinds(superseded))
	}
	// A stopped child's calls without a result end with it; no draft remains.
	f.add(t, toolIntent("c-run", "late", "search_files", `{"query":"assert"}`))
	newer, err = svc.Newer(t.Context(), target, w.Last())
	if err != nil {
		t.Fatal(err)
	}
	w.ApplyNewer(newer)
	row.Live, row.State = false, SubagentStopped
	ended, _ := ProjectSubagentConversation(w.Blocks(), row, nil)
	if last := ended[len(ended)-1]; last.Tool == nil || last.Tool.Kind != engine.ToolSearch || last.Status != BlockStatusCancelled {
		t.Fatalf("stopped child's open call: %+v", last)
	}
	if f.s.Runtime.HasActive() {
		t.Fatal("reading a child conversation started execution")
	}
}

func TestSubagentConversationPagesAreBounded(t *testing.T) {
	f := newChildFixture(t)
	f.add(t, abi.SessionRecord{Kind: abi.RecordConversation, Message: message(wire.RoleUser, "长任务")})
	for i := range 100 {
		f.add(t, abi.SessionRecord{Kind: abi.RecordConversation, Message: message(wire.RoleAssistant, fmt.Sprintf("进展 %d", i))})
	}
	svc := f.s.SubagentTranscripts
	target, err := svc.Locate(t.Context(), f.target(), Subagent{ChildLink: f.link}, 0)
	if err != nil {
		t.Fatal(err)
	}
	chunk, err := svc.Tail(t.Context(), target)
	if err != nil {
		t.Fatal(err)
	}
	// Two 20-record pages hold the 32 messages a first screen needs.
	if chunk.First != 62 || chunk.Last != 101 || !chunk.More {
		t.Fatalf("tail read records %d..%d more=%v", chunk.First, chunk.Last, chunk.More)
	}
	w := NewTranscriptWindow(0)
	w.Reset(chunk)
	if n := len(w.Blocks()); n != 40 || w.Blocks()[39].Text != "进展 99" {
		t.Fatalf("tail blocks %d", n)
	}
	older, err := svc.Older(t.Context(), target, w.First())
	if err != nil || older.First != 22 || older.Last != 61 || !older.More {
		t.Fatalf("older read %d..%d more=%v err=%v", older.First, older.Last, older.More, err)
	}
	w.ApplyOlder(older)
	older, err = svc.Older(t.Context(), target, w.First())
	if err != nil || older.First != 1 || older.More {
		t.Fatalf("oldest read %d..%d more=%v err=%v", older.First, older.Last, older.More, err)
	}
	w.ApplyOlder(older)
	if blocks := w.Blocks(); len(blocks) != 101 || blocks[0].Kind != BlockKindUser || blocks[0].Text != "长任务" || w.MoreBefore() {
		t.Fatalf("paged back to the task: %d blocks", len(blocks))
	}
	// Records without a presentation still bound a tail: 16 pages at most.
	quiet := newChildFixture(t)
	quiet.add(t, abi.SessionRecord{Kind: abi.RecordConversation, Message: message(wire.RoleUser, "安静")})
	for range 2 {
		quiet.add(t, filler(200)...)
	}
	qt, err := quiet.s.SubagentTranscripts.Locate(t.Context(), quiet.target(), Subagent{ChildLink: quiet.link}, 0)
	if err != nil {
		t.Fatal(err)
	}
	if chunk, err = quiet.s.SubagentTranscripts.Tail(t.Context(), qt); err != nil || chunk.Last != 401 || chunk.First != 401-16*traceInspectorPage+1 || !chunk.More {
		t.Fatalf("quiet tail %d..%d more=%v err=%v", chunk.First, chunk.Last, chunk.More, err)
	}
}

func TestSubagentConversationUnsupportedEngine(t *testing.T) {
	f := newTraceFixture(t)
	if err := f.s.Runtime.RegisterDescriptor("foreign", engine.Descriptor{Runtime: traceForeignRuntime{}, Config: engine.ConfigSurface{ProviderProtocol: "native"}}); err != nil {
		t.Fatal(err)
	}
	target := f.s.DefaultTarget
	target.EngineID = "foreign"
	branch, err := f.s.Store.Switch(t.Context(), f.session.ID, target, "foreign engine branch")
	if err != nil {
		t.Fatal(err)
	}
	if err = f.s.Store.BindNative(t.Context(), f.session.ID, branch.ID, "foreign-native"); err != nil {
		t.Fatal(err)
	}
	row := Subagent{CallID: "spawn", Task: "外部引擎的子任务", State: SubagentCompleted}
	if _, err = f.s.SubagentTranscripts.Locate(t.Context(), TraceTarget{SessionID: f.session.ID, BranchID: branch.ID}, row, 0); !errors.Is(err, ErrSubagentTranscriptUnsupported) {
		t.Fatal("engine without records", err)
	}
	if _, err = f.s.SubagentTranscripts.Tail(t.Context(), TraceTarget{SessionID: f.session.ID, BranchID: branch.ID, Path: []ChildHop{{LinkSequence: 3}}}); !errors.Is(err, ErrSubagentTranscriptUnsupported) {
		t.Fatal("engine without records", err)
	}
	if _, err = f.s.SubagentTranscripts.Tail(t.Context(), TraceTarget{SessionID: f.session.ID, BranchID: f.branch}); err == nil {
		t.Fatal("a parent branch was read as a sub-agent conversation")
	}
}
