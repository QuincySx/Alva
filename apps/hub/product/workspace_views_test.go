// INPUT: Explicit view-store fakes, real product/native SQLite and confined source fixtures.
// OUTPUT: Bounded resource reads/metadata index, root-source retention/partial pagination, Chinese pane notes (G2-18), whole-character text ranges and filekind classification (G2-21) and actual source/branch/cancellation isolation.
// POS: [L7 product tests] Observation never creates an execution, replays a tool or grants another owner evidence.
package product

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/projectfiles"
	"github.com/QuincySx/Alva/integration/engine"
)

func resourceService(t *testing.T) (*HubService, hub.Session) {
	t.Helper()
	s, _ := fixture(t)
	port, ok := s.Store.(hub.WorkspaceViewStore)
	if !ok {
		t.Fatal("fixture did not supply workspace view capability")
	}
	var err error
	s.WorkspaceViews, err = NewWorkspaceViewsService(port)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = s.WorkspaceViews.Close(context.Background()) })
	p, err := s.Create(t.Context(), "Resources", "")
	if err != nil {
		t.Fatal(err)
	}
	return s, p
}

func resourceFileTab(t *testing.T, s *HubService, p hub.Session, path string) hub.WorkspaceTab {
	t.Helper()
	f := selectReference(t, s, p, path)
	return hub.WorkspaceTab{ID: "file-tab", Kind: "file", Title: f.Name, BranchID: f.BranchID, File: &hub.WorkspaceFileSource{ID: f.ID, BranchID: f.BranchID, WorkspaceID: f.WorkspaceID, Path: f.Path, Name: f.Name, Kind: f.Kind, Revision: f.Revision, Bytes: f.Bytes}}
}

func TestWorkspaceResourceReadValidatesRestoredFileReceipt(t *testing.T) {
	s, project := resourceService(t)
	const content = "bounded preview"
	referenceFile(t, project, "notes.txt", content)
	tab, err := s.WorkspaceFileTab(t.Context(), project.ID, filepath.Join(project.Workspace, "notes.txt"))
	if err != nil || tab.File == nil {
		t.Fatalf("tool file tab: %+v, %v", tab, err)
	}
	selection := WorkspaceReferenceSelection(*tab.File)
	if page, err := s.ReadWorkspaceFile(t.Context(), project.ID, selection, 0); err != nil || string(page.Data) != content {
		t.Fatalf("restored tool file receipt: %+v, %v", page, err)
	}
	for name, change := range map[string]func(*WorkspaceReferenceSelection){
		"source ID": func(file *WorkspaceReferenceSelection) { file.ID = "other" },
		"workspace": func(file *WorkspaceReferenceSelection) { file.WorkspaceID = "other" },
		"branch":    func(file *WorkspaceReferenceSelection) { file.BranchID = "other" },
		"name":      func(file *WorkspaceReferenceSelection) { file.Name = "other" },
		"revision":  func(file *WorkspaceReferenceSelection) { file.Revision = "other" },
		"size":      func(file *WorkspaceReferenceSelection) { file.Bytes++ },
	} {
		t.Run(name, func(t *testing.T) {
			modified := selection
			change(&modified)
			page, err := s.ReadWorkspaceFile(t.Context(), project.ID, modified, 0)
			if len(page.Data) != 0 || !errors.Is(err, ErrWorkspaceReferenceChanged) {
				t.Fatalf("changed receipt: %+v, %v", page, err)
			}
		})
	}
}

func TestWorkspaceResourcesActualBoundedFileReadAndChangedSourceRejection(t *testing.T) {
	s, p := resourceService(t)
	line := "actual source bytes\n"
	content := strings.Repeat(line, 4000)
	referenceFile(t, p, "nested/original.txt", content)
	tab := resourceFileTab(t, s, p, "nested/original.txt")
	page, err := s.WorkspaceResource(t.Context(), p.ID, tab)
	// One read is 64 KiB, ending after its last whole line.
	first := WorkspaceFilePageBytes / len(line) * len(line)
	if err != nil || len(page.Body.Data) != first || !page.Body.HasMore || string(page.Body.Data) != content[:first] {
		t.Fatal("actual range was not read", len(page.Body.Data), err)
	}
	tab.Offset = page.Body.NextOffset
	next, err := s.WorkspaceResource(t.Context(), p.ID, tab)
	if err != nil || next.Body.HasMore || !bytes.Equal(next.Body.Data, []byte(content[tab.Offset:])) {
		t.Fatal("wrong next source range", err)
	}
	other, err := s.Create(t.Context(), "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.WorkspaceResource(t.Context(), other.ID, tab); err == nil {
		t.Fatal("foreign session read source")
	}
	referenceFile(t, p, "nested/original.txt", "replacement")
	if _, err = s.WorkspaceResource(t.Context(), p.ID, tab); !errors.Is(err, ErrWorkspaceReferenceChanged) {
		t.Fatal("changed source was displayed as same selection", err)
	}
	if s.Runtime.HasActive() {
		t.Fatal("file observation executed")
	}
	detail, err := s.Store.Detail(t.Context(), p.ID)
	branch, branchErr := ActiveBranch(detail)
	if err != nil || branchErr != nil || branch.NativeSessionID != "" {
		t.Fatal("file observation created native records", err, branchErr)
	}
}

func TestWorkspaceResourcesRootFilesSurvivePartialMetadataBudgetAndPageHonestly(t *testing.T) {
	s, p := resourceService(t)
	referenceFile(t, p, "README.md", "root original")
	referenceFile(t, p, "README.extra.md", "another root original")
	for i := 0; i < maxWorkspaceIndexNodes; i++ {
		referenceFile(t, p, fmt.Sprintf(".hidden/deep/child-%04d.txt", i), "body is not an index entry")
	}
	first, err := s.SearchWorkspaceReferences(t.Context(), p.ID, "README", "", 1)
	if err != nil || len(first.Entries) != 1 || !first.HasMore || first.Next == "" || !first.Truncated || !first.Limited || first.Scanned != maxWorkspaceIndexNodes {
		t.Fatal("root files were displaced or the bounded index overclaimed completeness", first, err)
	}
	next, err := s.SearchWorkspaceReferences(t.Context(), p.ID, "README", first.Next, 1)
	if err != nil || len(next.Entries) != 1 || next.HasMore || next.Next != "" || !next.Truncated || next.Scanned != maxWorkspaceIndexNodes || first.Entries[0].ID == next.Entries[0].ID {
		t.Fatal("partial-index pagination lost a root source or implied an unscanned continuation", next, err)
	}
	paths := map[string]bool{first.Entries[0].Path: true, next.Entries[0].Path: true}
	if !paths["README.md"] || !paths["README.extra.md"] {
		t.Fatal("shallow root files did not retain the metadata budget", paths)
	}
	page, err := s.WorkspaceResource(t.Context(), p.ID, hub.WorkspaceTab{ID: "files", Kind: "files", Title: "Files", BranchID: p.ActiveBranchID, Query: "README.md"})
	if err != nil || len(page.Entries) != 1 || page.Entries[0].Detail != "README.md" || page.HasMore || page.After != "" || len(page.Body.Data) != 0 || page.Processing != fmt.Sprintf("项目文件较多，只查找了前 %d 项，有些文件可能不在列表里。", maxWorkspaceIndexNodes) {
		t.Fatal("Files did not preserve the real root source or say in Chinese that the bounded scan was partial", page, err)
	}
	if s.Runtime.HasActive() {
		t.Fatal("metadata indexing started execution")
	}
}

// G2-18: the files list showed English developer text above every list. It
// now says something, in Chinese, only when the bounded scan may have missed
// files; skipping .git and node_modules is not a partial list. Directory
// manifests, which models read, keep their exact bytes.
func TestWorkspaceResourcesFilesNoteOnlyWhenScanMissedFiles(t *testing.T) {
	s, p := resourceService(t)
	referenceFile(t, p, "main.go", "package main\n")
	referenceFile(t, p, ".git/HEAD", "ref: refs/heads/main\n")
	referenceFile(t, p, "web/node_modules/left-pad/index.js", "module.exports = 1\n")
	index, err := s.SearchWorkspaceReferences(t.Context(), p.ID, "", "", 16)
	if err != nil || !index.Truncated || index.Limited {
		t.Fatal("skipped .git/node_modules must stay truncated for records but not a partial list", index, err)
	}
	page, err := s.WorkspaceResource(t.Context(), p.ID, hub.WorkspaceTab{ID: "files", Kind: "files", Title: "项目文件", BranchID: p.ActiveBranchID})
	if err != nil || page.Processing != "" || len(page.Entries) == 0 {
		t.Fatal("a complete project list showed a note", page.Processing, err)
	}
	encoded, err := json.Marshal(WorkspaceReferencePage{Truncated: true, Limited: true, Scanned: 1})
	if err != nil || string(encoded) != `{"entries":null,"next":"","has_more":false,"truncated":true,"scanned":1}` {
		t.Fatal("the presentation-only flag changed the serialized manifest", string(encoded), err)
	}
	file := resourceFileTab(t, s, p, "main.go")
	body, err := s.WorkspaceResource(t.Context(), p.ID, file)
	if err != nil || !strings.HasPrefix(body.Body.Processing, "从文件开头起每次读取最多 64 KiB") {
		t.Fatal("file read note is not the pane's Chinese note", body.Body.Processing, err)
	}
	for status, want := range map[engine.Outcome]string{hub.TaskQueued: "排队中", hub.Running: "进行中", engine.Succeeded: "已完成", engine.Failed: "失败", "custom": "custom"} {
		if got := workspaceTaskLabel(status); got != want {
			t.Fatal("task state label", status, got)
		}
	}
	if workspaceWorkerLabel(hub.WorkerHibernated) != "休眠" {
		t.Fatal("worker state label")
	}
}

func TestWorkspaceResourcesRejectSymlinkSensitiveMissingAndForgedFiles(t *testing.T) {
	s, p := resourceService(t)
	referenceFile(t, p, "readable.txt", "original")
	tab := resourceFileTab(t, s, p, "readable.txt")
	out := filepath.Join(t.TempDir(), "outside.txt")
	if err := os.WriteFile(out, []byte("outside"), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(p.Workspace, "readable.txt")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(out, filepath.Join(p.Workspace, "readable.txt")); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WorkspaceResource(t.Context(), p.ID, tab); err == nil {
		t.Fatal("retargeted symlink read")
	}
	tab.File.Path = "../outside.txt"
	if _, err := s.WorkspaceResource(t.Context(), p.ID, tab); err == nil {
		t.Fatal("traversal read")
	}
	tab.File.Path = ".env"
	if err := os.WriteFile(filepath.Join(p.Workspace, ".env"), []byte("private"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, err := s.WorkspaceResource(t.Context(), p.ID, tab); err == nil {
		t.Fatal("sensitive file read")
	}
	tab.File.Path = "missing.txt"
	if _, err := s.WorkspaceResource(t.Context(), p.ID, tab); err == nil {
		t.Fatal("missing file became fake preview")
	}
}

func TestWorkspaceResourcesOriginalArtifactAndTaskAreActualOwnedFacts(t *testing.T) {
	s, p := resourceService(t)
	attachment, err := s.UploadReader(t.Context(), p.ID, "original.txt", strings.NewReader("actual immutable original"))
	if err != nil {
		t.Fatal(err)
	}
	detail, err := s.Store.Detail(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	tab := hub.WorkspaceTab{ID: "artifact", Kind: "artifact", Title: "original.txt", BranchID: detail.Session.ActiveBranchID, URI: attachment.Reference.URI}
	page, err := s.WorkspaceResource(t.Context(), p.ID, tab)
	if err != nil || string(page.Body.Data) != "actual immutable original" || page.Body.SHA256 != attachment.Info.SHA256 {
		t.Fatal(page, err)
	}
	other, err := s.Create(t.Context(), "Other", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.WorkspaceResource(t.Context(), other.ID, tab); err == nil {
		t.Fatal("foreign artifact read")
	}
	team, err := s.Teams.Store.CreateTeam(t.Context(), p.ID)
	if err != nil {
		t.Fatal(err)
	}
	worker, err := s.Teams.Store.AddWorker(t.Context(), p.ID, team.Team.ID, "Observer task worker", s.DefaultTarget)
	if err != nil {
		t.Fatal(err)
	}
	task, err := s.Teams.Store.EnqueueWorker(t.Context(), p.ID, team.Team.ID, worker.ID, "Actual committed queued scope", nil)
	if err != nil {
		t.Fatal(err)
	}
	taskTab := hub.WorkspaceTab{ID: "task", Kind: "task", Title: "Task", BranchID: p.ActiveBranchID, TeamID: team.Team.ID, WorkerID: worker.ID, TaskID: task.ID, TaskSequence: task.Sequence}
	page, err = s.WorkspaceResource(t.Context(), p.ID, taskTab)
	if err != nil || !strings.Contains(string(page.Body.Data), task.Scope) {
		t.Fatal("committed task not read", page, err)
	}
	taskTab.TaskID = "another-task"
	if _, err = s.WorkspaceResource(t.Context(), p.ID, taskTab); !errors.Is(err, hub.ErrNotFound) {
		t.Fatal("forged task accepted", err)
	}
	if s.Runtime.HasActive() || s.Teams.Status(worker.ID).Active {
		t.Fatal("observation dispatched queue")
	}
}

type blockingWorkspaceViewStore struct {
	started, release chan struct{}
}

func (s blockingWorkspaceViewStore) WorkspaceView(ctx context.Context, id string) (hub.WorkspaceView, error) {
	close(s.started)
	<-ctx.Done()
	<-s.release
	return hub.WorkspaceView{}, ctx.Err()
}
func (s blockingWorkspaceViewStore) SaveWorkspaceView(context.Context, hub.WorkspaceView, uint64) (hub.WorkspaceView, error) {
	panic("unexpected save")
}

func TestWorkspaceViewsCloseWaitsForActualReadCleanup(t *testing.T) {
	store := blockingWorkspaceViewStore{started: make(chan struct{}), release: make(chan struct{})}
	owner, err := NewWorkspaceViewsService(store)
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { _, err := owner.Read(context.Background(), "session"); done <- err }()
	<-store.started
	ctx, cancel := context.WithTimeout(t.Context(), 10*time.Millisecond)
	defer cancel()
	if err = owner.Close(ctx); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatal("claimed cleanup before actual reader exit", err)
	}
	if _, err = owner.Read(t.Context(), "another"); err == nil {
		t.Fatal("closed owner admitted another read")
	}
	close(store.release)
	if err = <-done; !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	if err = owner.Close(t.Context()); err != nil {
		t.Fatal(err)
	}
}

type workspaceReceiptStore struct{ read, saved hub.WorkspaceView }

func (s *workspaceReceiptStore) WorkspaceView(context.Context, string) (hub.WorkspaceView, error) {
	return s.read, nil
}
func (s *workspaceReceiptStore) SaveWorkspaceView(context.Context, hub.WorkspaceView, uint64) (hub.WorkspaceView, error) {
	return s.saved, nil
}

func TestWorkspaceViewsRejectForeignNoopAndMalformedStoreReceipts(t *testing.T) {
	view := hub.WorkspaceView{SessionID: "owner", Revision: 7, Active: "files", Tabs: []hub.WorkspaceTab{{ID: "files", Kind: "files", Title: "Files", BranchID: "branch", ScrollY: 70}}}
	for _, test := range []struct {
		name   string
		change func(*hub.WorkspaceView)
	}{
		{"foreign", func(v *hub.WorkspaceView) { v.SessionID = "another-session" }},
		{"noop", func(v *hub.WorkspaceView) { v.Revision = 7 }},
		{"skipped-revision", func(v *hub.WorkspaceView) { v.Revision = 9 }},
		{"changed-position", func(v *hub.WorkspaceView) { v.Tabs[0].ScrollY = 0 }},
		{"changed-title", func(v *hub.WorkspaceView) { v.Tabs[0].Title = "Other" }},
		{"changed-width", func(v *hub.WorkspaceView) { v.Width = 640 }},
		{"invalid", func(v *hub.WorkspaceView) { v.Tabs[0].Kind = "unsupported" }},
	} {
		t.Run(test.name, func(t *testing.T) {
			receipt := hub.CloneWorkspaceView(view)
			receipt.Revision++
			test.change(&receipt)
			store := &workspaceReceiptStore{read: hub.CloneWorkspaceView(view), saved: receipt}
			owner, err := NewWorkspaceViewsService(store)
			if err != nil {
				t.Fatal(err)
			}
			defer owner.Close(t.Context())
			if got, err := owner.Save(t.Context(), view, view.Revision); err == nil || got.Revision != 0 {
				t.Fatal("bad save receipt was published", got, err)
			}
			if view.Tabs[0].Title != "Files" || view.Tabs[0].ScrollY != 70 {
				t.Fatal("store mutated caller's view")
			}
		})
	}
	for _, bad := range []hub.WorkspaceView{{SessionID: "foreign"}, {SessionID: "owner", Active: "missing"}, {SessionID: "owner", Tabs: []hub.WorkspaceTab{{ID: "bad", Kind: "unknown"}}}} {
		owner, err := NewWorkspaceViewsService(&workspaceReceiptStore{read: bad})
		if err != nil {
			t.Fatal(err)
		}
		if got, err := owner.Read(t.Context(), "owner"); err == nil || got.SessionID != "" {
			t.Fatal("invalid/foreign read receipt published", got, err)
		}
		if err = owner.Close(t.Context()); err != nil {
			t.Fatal(err)
		}
	}
	good := hub.CloneWorkspaceView(view)
	good.Revision++
	store := &workspaceReceiptStore{read: view, saved: good}
	owner, err := NewWorkspaceViewsService(store)
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close(t.Context())
	got, err := owner.Read(t.Context(), "owner")
	if err != nil {
		t.Fatal(err)
	}
	got.Tabs[0].Title = "caller edit"
	if store.read.Tabs[0].Title != "Files" {
		t.Fatal("read returned store-owned mutable slice")
	}
	got, err = owner.Save(t.Context(), view, 7)
	if err != nil || got.Revision != 8 {
		t.Fatal("valid exact receipt rejected", got, err)
	}
	got.Tabs[0].Title = "caller edit"
	if store.saved.Tabs[0].Title != "Files" {
		t.Fatal("save returned store-owned mutable slice")
	}
}

func TestWorkspaceViewWidthBoundsRemainExplicit(t *testing.T) {
	for _, width := range []float32{-1, 319, 961, float32(math.NaN()), float32(math.Inf(1)), float32(math.Inf(-1))} {
		view := hub.WorkspaceView{SessionID: "owner", Width: width}
		if err := view.Validate(); err == nil {
			t.Fatal("invalid preferred resource width accepted", width)
		}
	}
	for _, width := range []float32{0, 320, 432, 960} {
		view := hub.WorkspaceView{SessionID: "owner", Width: width}
		if err := view.Validate(); err != nil {
			t.Fatal("valid resource width rejected", width, err)
		}
	}
}

// G2-21: ranges were cut at exactly 4 KiB, often inside a multi-byte
// character, and the pane then showed the whole range as bytes. A text
// range with more to read now ends on a whole character and the next one
// starts at the cut character; text or bytes is decided as mojian's filekind
// does, never by whether a cut range happens to be valid UTF-8.
func TestWorkspaceResourcesTextRangesEndOnWholeCharacters(t *testing.T) {
	s, p := resourceService(t)
	// One paragraph longer than a read, so a read ends inside a line and
	// must stop before the character the 64 KiB boundary cuts.
	var doc strings.Builder
	doc.WriteString("# 中文说明\n\n")
	for i := 0; doc.Len() < 2*WorkspaceFilePageBytes+400; i++ {
		fmt.Fprintf(&doc, "第%03d段：资料、执行与成果各有位置。", i)
	}
	doc.WriteString("\n")
	referenceFile(t, p, "说明.md", doc.String())
	tab := resourceFileTab(t, s, p, "说明.md")
	var read bytes.Buffer
	cut := false
	for pages := 0; ; pages++ {
		page, err := s.WorkspaceResource(t.Context(), p.ID, tab)
		if err != nil {
			t.Fatal(err)
		}
		body := page.Body
		if body.Binary || body.MediaType != "text/markdown" || !utf8.Valid(body.Data) || body.Offset != tab.Offset || body.NextOffset != body.Offset+int64(len(body.Data)) {
			t.Fatalf("range %d is not whole Markdown text: binary=%v media=%q valid=%v offsets=%d..%d len=%d", pages, body.Binary, body.MediaType, utf8.Valid(body.Data), body.Offset, body.NextOffset, len(body.Data))
		}
		cut = cut || body.HasMore && len(body.Data) < WorkspaceFilePageBytes
		read.Write(body.Data)
		if !body.HasMore {
			break
		}
		tab.Offset = body.NextOffset
	}
	if read.String() != doc.String() || !cut {
		t.Fatal("ranges lost or repeated characters, or no boundary fell inside a character", cut)
	}
	for _, item := range []struct {
		name, media string
		data        []byte
		binary      bool
	}{
		{"server", "", []byte("\x7fELF\x00\x01"), true},
		{"logo.png", "", []byte("plain looking prefix"), true},
		{"main.go", "", []byte("package main\n\x01\x02\x03"), false},
		{"data.bin", "", append(bytes.Repeat([]byte("a"), 90), bytes.Repeat([]byte{1}, 10)...), true},
		{"LICENSE", "", []byte("Permission is hereby granted\tfree of charge\n"), false},
		{"upload", "image/png", []byte("text-looking"), true},
		{"upload", "text/plain; charset=utf-8", []byte("a\x00b"), false},
	} {
		if got := projectfiles.IsBinary(item.name, item.media, item.data); got != item.binary {
			t.Fatalf("%s (%s) classified as binary=%v", item.name, item.media, got)
		}
	}
	// A binary range keeps its exact bytes; a source that ends inside a
	// character is shown as it is rather than never finishing.
	png := append([]byte("\x89PNG\r\n\x1a\n"), bytes.Repeat([]byte{0xe4, '\n'}, WorkspaceFilePageBytes)...)
	referenceFile(t, p, "logo.png", string(png))
	page, err := s.WorkspaceResource(t.Context(), p.ID, resourceFileTab(t, s, p, "logo.png"))
	if err != nil || !page.Body.Binary || page.Body.MediaType != "image/png" || len(page.Body.Data) != 0 || page.Body.NextOffset != 0 {
		t.Fatal("binary range was trimmed or misclassified", page.Body.MediaType, len(page.Body.Data), err)
	}

	pinned := resourceFileTab(t, s, p, "logo.png").File
	raw, err := s.ReadWorkspaceFileBytes(t.Context(), p.ID, WorkspaceReferenceSelection{ID: pinned.ID, BranchID: pinned.BranchID, WorkspaceID: pinned.WorkspaceID, Path: pinned.Path, Name: pinned.Name, Kind: pinned.Kind, Revision: pinned.Revision, Bytes: pinned.Bytes}, 0)
	if err != nil || !raw.Binary || len(raw.Data) != WorkspaceFilePageBytes || raw.NextOffset != WorkspaceFilePageBytes {
		t.Fatal("explicit binary read lost bytes", len(raw.Data), err)
	}
	end := workspaceResourceRange(WorkspaceResourceBody{Data: []byte("ab\xe4\xb8"), NextOffset: 4, TotalBytes: 4}, "tail.txt")
	if len(end.Data) != 4 || end.NextOffset != 4 {
		t.Fatal("the last range of a source was trimmed", end)
	}
}
