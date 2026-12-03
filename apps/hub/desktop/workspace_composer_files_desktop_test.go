// INPUT: Disposable project/external files, shared product catalogs and MyGo headless keyboard/control events.
// OUTPUT: Pre-first-Send @ capture, external-engine attachment parity and visible retry/remove ownership regressions.
// POS: [L7 Hub UI acceptance] No real windows, user files, accounts or model calls are required for file selection.
//go:build desktop

package hubdesktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	view "github.com/QuincySx/Alva/apps/ui/chat"
	"github.com/egoist/mygo/ui"
)

func TestDraftPastedSnippetsHaveIndependentLabelsPagesAndRemoval(t *testing.T) {
	p := NewNativePage(durableWorkspaceService(t))
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.loadWorkspaceDraft()
	waitWorkspace(t, p, tester, func() bool { return p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known })
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	inputs := []string{"服务日志\n" + strings.Repeat("资", 12000), "发布记录\n" + strings.Repeat("版", 14000)}
	for i, input := range inputs {
		tester.SetClipboard(input)
		tester.Command("paste")
		waitWorkspace(t, p, tester, func() bool {
			return !p.busy && len(p.composerFiles[""]) == i+1 && tester.HasText(strings.SplitN(input, "\n", 2)[0])
		})
	}
	if err := tester.Click("预览文本片段 2"); err != nil {
		t.Fatal(err)
	}
	v := p.draftPreviews.open
	waitWorkspace(t, p, tester, func() bool { return v != nil && !v.loading })
	first := v.body
	if !strings.HasPrefix(first, "发布记录") {
		t.Fatal("wrong source")
	}
	if err := tester.Click("下一段"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !v.loading && len(v.offsets) == 2 })
	if !strings.HasPrefix(inputs[1], first+v.body) {
		t.Fatal("page boundary changed UTF-8")
	}
	original := append([]product.ComposerFileSelection(nil), p.composerFiles[""]...)
	pageEnd := v.next
	if err := tester.Click("编辑本段"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	tester.Key(ui.Cmd, ui.KeyA)
	tester.Type("新的发布说明")
	tester.Frame()
	if err := tester.Click("保存修改"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return p.draftPreviews.open == nil })
	files := p.composerFiles[""]
	if files[0] != original[0] || files[1] == original[1] {
		t.Fatal("edit replaced the wrong reference")
	}
	expected := first + "新的发布说明" + inputs[1][pageEnd:]
	raw, err := readComposerPreviewBytes(t.Context(), p.Service, files[1], int64(len(expected)))
	if err != nil || string(raw) != expected {
		t.Fatal("replacement damaged untouched UTF-8 pages", err)
	}
	raw, err = readComposerPreviewBytes(t.Context(), p.Service, original[1], int64(len(inputs[1])))
	if err != nil || string(raw) != inputs[1] {
		t.Fatal("old original changed", err)
	}
	tester.Type("继续")
	if p.model.Draft != "继续" {
		t.Fatal("focus lost after preview")
	}
	if err := tester.Click("移除文本片段 2"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return len(p.composerFiles[""]) == 1 && !tester.HasText("发布记录") })
}

func TestWorkspaceLongPasteBecomesDurableSearchableAttachment(t *testing.T) {
	service := durableWorkspaceService(t)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.loadWorkspaceDraft()
	waitWorkspace(t, p, tester, func() bool { return p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known })
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("请分析附件，保留这段说明")
	want := p.model.Draft
	text := strings.Repeat("代码与说明🙂\n", 3000) + "paste-search-marker\n"
	tester.SetClipboard(text)
	tester.Command("paste")
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 })
	if p.model.Draft != want || p.problem != "" || p.selected != "" || service.Runtime.HasActive() {
		t.Fatal("paste changed the prompt, created a session or executed", p.model.Draft, p.problem)
	}
	selection := p.composerFiles[""][0]
	page, err := service.ReadComposerFile(t.Context(), selection, false, 0, 64<<10)
	if err != nil || string(page.Data) != text {
		t.Fatal("clipboard bytes were not retained", err)
	}
	found, err := service.SearchComposerFile(t.Context(), selection, false, "paste-search-marker", 0, 10)
	if err != nil || len(found.Matches) != 1 {
		t.Fatal("clipboard attachment cannot be searched", found, err)
	}
	p.flushWorkspaceDraft()
	scope := p.workspaceComposerDraftScope()
	waitWorkspace(t, p, tester, func() bool {
		e := p.workspaceDraftEntry(scope)
		return !e.dirty && !e.saving && len(e.queue) == 0
	})
	cold := NewNativePage(service)
	coldTester := ui.NewTester(workspaceStaticView(cold), 1240, 850)
	cold.loadWorkspaceDraft()
	waitWorkspace(t, cold, coldTester, func() bool { return len(cold.composerFiles[""]) == 1 && !cold.workspaceDraftEntry(scope).loading })
	if cold.model.Draft != want || cold.composerFiles[""][0] != selection {
		t.Fatal("draft reload lost pasted attachment or prompt")
	}
	sessions, err := service.Conversations.Page(t.Context(), "", hub.SessionCursor{}, 8)
	if err != nil || len(sessions.Sessions) != 0 {
		t.Fatal("paste created a conversation", sessions, err)
	}
}

func TestWorkspacePasteFailureKeepsOtherPendingFilesAndCanBeRetried(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	p.model.Draft = "keep manual draft"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	missing := filepath.Join(t.TempDir(), "not-created.txt")
	p.captureWorkspaceFilePaths([]string{missing})
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFilePending[""]) == 1 })
	if !p.captureWorkspacePastedText(strings.Repeat("x", view.MaxDraftBytes) + "\x00") {
		t.Fatal("long clipboard input was not handled")
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy })
	if p.model.Draft != "keep manual draft" || len(p.composerFilePending[""]) != 1 || p.composerFilePending[""][0].path != missing || !strings.Contains(p.problem, "重新粘贴") {
		t.Fatal("failed paste lost another pending file or the draft", p.composerFilePending, p.problem)
	}
	p.captureWorkspacePastedText(strings.Repeat("x", view.MaxDraftBytes+1))
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 })
	if len(p.composerFilePending[""]) != 1 || p.composerFilePending[""][0].path != missing || len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("retry lost an unrelated pending source or executed")
	}
}

func TestWorkspacePasteThresholdAndMemoryBudget(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.model.Draft = "keep draft"
	if p.captureWorkspacePastedText(strings.Repeat("x", view.MaxDraftBytes)) {
		t.Fatal("ordinary paste was diverted into an attachment")
	}
	if !p.captureWorkspacePastedText(strings.Repeat("x", maxWorkspacePastedTextBytes+1)) || p.busy || len(p.composerFiles[""]) != 0 || p.model.Draft != "keep draft" {
		t.Fatal("oversized clipboard input was captured or changed the prompt")
	}
}

func TestWorkspaceLatePasteFailureDoesNotOverwriteNewView(t *testing.T) {
	service, _ := fixture(t)
	gate := workspaceDelayedComposerFileReceipt{ServiceStore: service.Store, files: service.Store.(hub.ComposerFileStore), entered: make(chan hub.ComposerFile, 1), release: make(chan struct{}), err: errors.New("late capture receipt failure")}
	t.Cleanup(func() {
		select {
		case <-gate.release:
		default:
			close(gate.release)
		}
	})
	service.Store = gate
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.captureWorkspacePastedText(strings.Repeat("x", view.MaxDraftBytes+1))
	select {
	case <-gate.entered:
	case <-time.After(time.Second):
		t.Fatal("capture did not reach the catalog")
	}
	p.generation++
	p.problem, p.model.Draft = "new view problem", "new view draft"
	close(gate.release)
	deadline := time.Now().Add(time.Second)
	for p.busy && time.Now().Before(deadline) {
		tester.Frame()
		time.Sleep(time.Millisecond)
	}
	if p.busy || p.problem != "new view problem" || p.model.Draft != "new view draft" || len(p.composerFilePending[""]) != 0 {
		t.Fatal("late paste changed a newer view or retained clipboard text", p.problem, p.model.Draft)
	}
}

func TestWorkspaceComposerFilesAtBeforeSessionCapturesOnlyAndKeepsText(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	workspace, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p.workspace = workspace
	source := filepath.Join(workspace, "composer_notes.odd")
	if err = os.WriteFile(source, []byte("captured before first Send"), 0600); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err = tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("keep task ")
	tester.Type("@")
	waitWorkspace(t, p, tester, func() bool { return p.picker.open && !p.picker.loading && len(p.picker.rows) > 0 })
	if err = tester.Click("Select @composer_notes.odd"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.picker.open && len(p.composerFiles[""]) == 1 })
	if p.model.Draft != "keep task " || p.selected != "" || len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("@ capture sent or replaced the manual draft", p.model.Draft, p.problem)
	}
	selection := p.composerFiles[""][0]
	record := p.composerFileRecords[selection.ID]
	if record.SourcePath != source || selection.SHA256 == "" {
		t.Fatal("missing frozen source receipt", record)
	}
	if err = os.Remove(source); err != nil {
		t.Fatal(err)
	}
	page, err := service.ReadComposerFile(t.Context(), selection, false, 0, 4096)
	if err != nil || string(page.Data) != "captured before first Send" {
		t.Fatal("selected source did not become durable immediately", page, err)
	}
	if err = tester.Click("Remove captured file composer_notes.odd"); err != nil {
		t.Fatal(err)
	}
	if len(p.composerFiles[""]) != 0 || p.model.Draft != "keep task " {
		t.Fatal("removal cleared text or retained selection")
	}
	if _, err = service.ComposerFilePrivatePath(t.Context(), selection, false); err != nil {
		t.Fatal("removing a draft deleted the retained original", err)
	}
}
func TestWorkspaceComposerFilesExternalPathDirectoryEnterSelection(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	external, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	source := filepath.Join(external, "external.pdf")
	if err = os.WriteFile(source, []byte("%PDF-1.7\nfixture"), 0600); err != nil {
		t.Fatal(err)
	}
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.openWorkspacePicker("references")
	p.picker.query = external + string(filepath.Separator)
	p.queryWorkspacePicker(false)
	waitWorkspace(t, p, tester, func() bool { return !p.picker.loading && len(p.picker.rows) == 1 })
	tester.Key(ui.Cmd, ui.KeyEnter)
	if !p.picker.open || p.selected != "" {
		t.Fatal("send shortcut bypassed picker")
	}
	p.picker.active = 0
	if err = tester.Click("Search composer items"); err != nil {
		t.Fatal(err)
	}
	tester.Compose("输入", 2)
	tester.Key(0, ui.KeyEnter)
	if !p.picker.open || len(p.composerFiles[""]) != 0 {
		t.Fatal("IME Enter selected or sent an unfinished file query")
	}
	tester.Compose("", 0)
	tester.Key(0, ui.KeyEnter)
	waitWorkspace(t, p, tester, func() bool { return !p.picker.open && len(p.composerFiles[""]) == 1 })
	record := p.composerFileRecords[p.composerFiles[""][0].ID]
	if record.Text || record.TextKey != "" || !strings.Contains(record.Processing, "no trusted PDF extractor") {
		t.Fatal("ASCII PDF was falsely sent as plain text", record)
	}
	if len(requests) != 0 || service.Runtime.HasActive() {
		t.Fatal("external path selection executed an engine")
	}
}
func TestWorkspaceComposerFilesAllEnginesNativeSelectionRetriesWithoutLosingDraft(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	p.composer.target = service.DefaultTarget
	p.composer.target.EngineID = "codex"
	p.model.Draft = "keep this draft while capturing"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	source := filepath.Join(t.TempDir(), "not-created.yet")
	p.captureWorkspaceFilePaths([]string{source})
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFilePending[""]) == 1 })
	if p.model.Draft != "keep this draft while capturing" || p.workspaceCapturedFileProblem() == "" {
		t.Fatal("failed capture lost text or source intention", p.problem)
	}
	if _, ok := tester.Find("Retry captured files"); !ok {
		t.Fatal("capture failure had no visible retry")
	}
	if err := os.WriteFile(source, []byte{0, 1, 2, 255}, 0600); err != nil {
		t.Fatal(err)
	}
	if err := tester.Click("Retry captured files"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 && len(p.composerFilePending[""]) == 0 })
	if p.workspaceAttachmentProblem() != "" || p.composerFileRecords[p.composerFiles[""][0].ID].Text || len(requests) != 0 || p.selected != "" {
		t.Fatal("Codex file capture borrowed Alva upload or falsely parsed bytes", p.problem)
	}
	before := p.captureWorkspaceComposerFiles()
	p.consumeWorkspaceComposerFiles("", []product.ComposerFileSelection{{ID: "unrelated"}})
	if len(p.composerFiles[""]) != 1 {
		t.Fatal("old receipt consumed a different captured file")
	}
	p.consumeWorkspaceComposerFiles("", before)
	if len(p.composerFiles[""]) != 0 || p.model.Draft != "keep this draft while capturing" {
		t.Fatal("captured file consumption changed text")
	}
}

type workspaceDelayedComposerFileReceipt struct {
	product.ServiceStore
	files   hub.ComposerFileStore
	entered chan hub.ComposerFile
	release chan struct{}
	err     error
}

func (s workspaceDelayedComposerFileReceipt) SaveComposerFile(ctx context.Context, f hub.ComposerFile) (hub.ComposerFile, error) {
	receipt, err := s.files.SaveComposerFile(ctx, f)
	if err == nil {
		s.entered <- receipt
		<-s.release
	}
	if err != nil {
		return receipt, err
	}
	return receipt, s.err
}
func (s workspaceDelayedComposerFileReceipt) ComposerFile(ctx context.Context, id string) (hub.ComposerFile, error) {
	return s.files.ComposerFile(ctx, id)
}
func (s workspaceDelayedComposerFileReceipt) ListComposerFiles(ctx context.Context, scope hub.ComposerDraftScope, limit int) ([]hub.ComposerFile, error) {
	return s.files.ListComposerFiles(ctx, scope, limit)
}
