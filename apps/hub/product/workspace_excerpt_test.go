package product

import (
	"errors"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func TestWorkspaceExcerptRestoresAndSendsOnlyItsCapturedSelection(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := fixture(t)
	requests := make(chan engine.Request, 1)
	if err := s.Runtime.Register("excerpt-fixture", composerFileRecordingRuntime{calls: requests}); err != nil {
		t.Fatal(err)
	}
	target := s.DefaultTarget
	target.EngineID = "excerpt-fixture"
	s.Targets = append(s.Targets, target)
	session, err := s.Create(ctx, "review", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	branch, err := s.Store.Switch(ctx, session.ID, target, "file input test")
	if err != nil {
		t.Fatal(err)
	}
	session.ActiveBranchID = branch.ID
	// A deleted path is still a valid label for an observed snippet.
	excerpt := WorkspaceExcerpt{Path: "src/文件.go", Label: "L4–5", Text: "func first() {\n\treturn"}
	file, err := s.CaptureWorkspaceExcerpt(ctx, session, excerpt)
	if err != nil || file.WorkspaceBinding == "" || !file.Text || file.Name != "文件.go L4–5.txt" || strings.HasPrefix(file.SourcePath, session.Workspace+"/") {
		t.Fatalf("capture %+v %v", file, err)
	}
	drafts := s.Store.(hub.ComposerDraftStore)
	saved, err := drafts.SaveComposerDraft(ctx, hub.ComposerDraft{Scope: file.Scope, Text: "review this", References: []hub.ComposerDraftReference{SelectedComposerFile(file).DraftSelection()}}, 0)
	if err != nil {
		t.Fatal(err)
	}
	restored, receipts, err := s.RestoreComposerFileSelections(ctx, saved)
	if err != nil || len(restored) != 1 || receipts[file.ID].WorkspaceBinding != file.WorkspaceBinding {
		t.Fatal("draft lost selection", err)
	}
	page, err := s.ReadComposerFile(ctx, restored[0], false, 0, 4096)
	if err != nil || string(page.Data) != "Workspace snapshot \"src/文件.go\" (L4–5)\n"+excerpt.Text {
		t.Fatalf("body %q, %v", page.Data, err)
	}
	if len(requests) != 0 {
		t.Fatal("capturing or restoring started a turn")
	}
	if _, err = s.SubmitComposerFileDraft(ctx, session.ID, saved.Text, nil, nil, restored); err != nil {
		t.Fatal(err)
	}
	waitIdle(t, s, session.ID)
	if len(requests) != 1 {
		t.Fatalf("expected exactly one request, got %d", len(requests))
	}
	request := <-requests
	if len(request.InputFiles) != 1 || request.InputFiles[0].SHA256 != file.SHA256 || !strings.Contains(request.Prompt, file.Name) ||
		strings.Contains(request.Prompt, file.WorkspaceBinding) || strings.Contains(request.Prompt, "func first") || strings.Contains(request.Prompt, session.Workspace) {
		t.Fatal("unexpected model input", request.Prompt)
	}
}

func TestWorkspaceExcerptRejectsStaleOrInvalidCaptureAndLateBranchSwitch(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	s, _ := fixture(t)
	observed, err := s.Create(ctx, "review", t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	excerpt := WorkspaceExcerpt{Path: "a.go", Label: "L1", Text: "first"}
	for _, path := range []string{"", ".", "../a", "/absolute", "a\nb", "a/../b"} {
		bad := excerpt
		bad.Path = path
		if _, err := s.CaptureWorkspaceExcerpt(ctx, observed, bad); err == nil {
			t.Fatal("invalid label accepted", path)
		}
	}
	for _, body := range []string{"", "a\x00b", "\xff", strings.Repeat("a", MaxWorkspaceExcerptBytes+1)} {
		bad := excerpt
		bad.Text = body
		if _, err := s.CaptureWorkspaceExcerpt(ctx, observed, bad); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	stale := observed
	stale.Workspace = t.TempDir()
	if _, err = s.CaptureWorkspaceExcerpt(ctx, stale, excerpt); !errors.Is(err, ErrExcerptScope) {
		t.Fatal("stale directory", err)
	}
	file, err := s.CaptureWorkspaceExcerpt(ctx, observed, excerpt)
	if err != nil {
		t.Fatal(err)
	}
	calls := make(chan engine.Request, 1)
	if err = s.Runtime.Register("another-file-engine", composerFileRecordingRuntime{calls: calls}); err != nil {
		t.Fatal(err)
	}
	target := s.DefaultTarget
	target.EngineID = "another-file-engine"
	s.Targets = append(s.Targets, target)
	if _, err = s.Store.Switch(ctx, observed.ID, target, "switch before sending"); err != nil {
		t.Fatal(err)
	}
	if _, err = s.CaptureWorkspaceExcerpt(ctx, observed, excerpt); !errors.Is(err, ErrExcerptScope) {
		t.Fatal("stale branch", err)
	}
	if _, err = s.SubmitComposerFileDraft(ctx, observed.ID, "review", nil, nil, []ComposerFileSelection{SelectedComposerFile(file)}); !errors.Is(err, ErrExcerptScope) || len(calls) != 0 {
		t.Fatal("sent a stale excerpt", err)
	}
	if page, err := s.ReadComposerFile(ctx, SelectedComposerFile(file), false, 0, 4096); err != nil || !strings.Contains(string(page.Data), "first") {
		t.Fatal("rejection lost the original", err)
	}
}
