// INPUT: Real MyGo clipboard/drop events, generated PNG bytes and disposable file/catalog fixtures.
// OUTPUT: Explicit-only paste/drop, format priority, guarded providers and durable reference restore regressions.
// POS: [L7 Hub UI acceptance] Uses real controls and shared storage without windows, user files or model accounts.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/egoist/mygo/transfer"
	"github.com/egoist/mygo/ui"
)

func workspaceTransferPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 12, 8))
	picture.Set(1, 1, color.RGBA{R: 220, B: 80, A: 255})
	var buffer bytes.Buffer
	if err := png.Encode(&buffer, picture); err != nil {
		t.Fatal(err)
	}
	return buffer.Bytes()
}

func TestWorkspacePNGClipboardPreservesDraftAndColdReference(t *testing.T) {
	service := durableWorkspaceService(t)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	p.loadWorkspaceDraft()
	scope := p.workspaceComposerDraftScope()
	waitWorkspace(t, p, tester, func() bool { return p.workspaceDraftEntry(scope).known })
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("分析图片，保留这段说明")
	want := p.model.Draft
	raw := workspaceTransferPNG(t)
	tester.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.PNG, raw),
		transfer.Bytes(transfer.Text, []byte("alternative text must not enter the message")),
	)))
	tester.Command("paste")
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 })
	selection := p.composerFiles[""][0]
	page, err := service.ReadComposerFile(t.Context(), selection, false, 0, 64<<10)
	if err != nil || !bytes.Equal(page.Data, raw) || page.Info.MediaType != "image/png" {
		t.Fatal("paste did not retain the exact PNG", err)
	}
	if p.model.Draft != want || p.problem != "" || p.selected != "" || service.Runtime.HasActive() {
		t.Fatal("image paste changed the message or executed", p.problem, p.model.Draft)
	}
	p.flushWorkspaceDraft()
	waitWorkspace(t, p, tester, func() bool {
		e := p.workspaceDraftEntry(scope)
		return !e.dirty && !e.saving && len(e.queue) == 0
	})
	cold := NewNativePage(service)
	coldTester := ui.NewTester(workspaceStaticView(cold), 1240, 850)
	cold.loadWorkspaceDraft()
	waitWorkspace(t, cold, coldTester, func() bool { return len(cold.composerFiles[""]) == 1 && !cold.workspaceDraftEntry(scope).loading })
	if cold.model.Draft != want || cold.composerFiles[""][0] != selection {
		t.Fatal("cold draft lost original PNG selection")
	}
	sessions, err := service.Conversations.Page(t.Context(), "", hub.SessionCursor{}, 8)
	if err != nil || len(sessions.Sessions) != 0 {
		t.Fatal("paste created a session", err)
	}
}

func TestWorkspaceClipboardImageProviderStaysColdUntilAllowedPaste(t *testing.T) {
	service, _ := fixture(t)
	p := NewNativePage(service)
	p.model.Draft = "keep draft"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	reads := 0
	tester.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Lazy(transfer.PNG, func() ([]byte, error) { reads++; return workspaceTransferPNG(t), nil }),
		transfer.Bytes(transfer.Text, []byte("fallback")),
	)))
	tester.Frame()
	tester.Frame()
	if reads != 0 {
		t.Fatal("Build read image clipboard data")
	}
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	p.busy = true
	tester.Frame()
	tester.Command("paste")
	if reads != 0 || p.model.Draft != "keep draft" || len(p.composerFiles[""]) != 0 {
		t.Fatal("blocked paste materialized an image or changed the draft")
	}
	p.busy = false
	p.problem = ""
	tester.Frame()
	tester.Command("paste")
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 })
	if reads != 1 || p.model.Draft != "keep draft" {
		t.Fatal("allowed image paste did not read exactly once", reads)
	}
}

func TestWorkspaceFileListPasteAndComposerDropCaptureOnce(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	p.model.Draft = "keep description"
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	directory := t.TempDir()
	first, second := filepath.Join(directory, "first.txt"), filepath.Join(directory, "second.txt")
	for _, path := range []string{first, second} {
		if err := os.WriteFile(path, []byte("explicit file "+filepath.Base(path)), 0600); err != nil {
			t.Fatal(err)
		}
	}
	files, err := transfer.FileData(first)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := files.Read(transfer.FileList)
	if err != nil {
		t.Fatal(err)
	}
	imageReads := 0
	tester.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.FileList, raw),
		transfer.Lazy(transfer.PNG, func() ([]byte, error) { imageReads++; return workspaceTransferPNG(t), nil }),
		transfer.Bytes(transfer.Text, []byte("filename alternative")),
	)))
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Command("paste")
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 1 })
	if imageReads != 0 || p.model.Draft != "keep description" {
		t.Fatal("file list lost priority over image/text")
	}
	if tester.DropFiles(0, 0, second) {
		t.Fatal("drop outside Composer was accepted")
	}
	message, ok := tester.Find("Message")
	if !ok {
		t.Fatal("missing Composer editor")
	}
	if !tester.DropFiles(message.X+message.W/2, message.Y+message.H/2, second) {
		t.Fatal("Composer refused an explicit file drop")
	}
	waitWorkspace(t, p, tester, func() bool { return !p.busy && len(p.composerFiles[""]) == 2 })
	for i := 0; i < 4; i++ {
		tester.Frame()
	}
	if len(p.composerFiles[""]) != 2 || len(requests) != 0 || service.Runtime.HasActive() || p.selected != "" || p.model.Draft != "keep description" {
		t.Fatal("drop repeated, executed or changed the manual draft")
	}
	tester.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, []byte("invalid PNG payload")))))
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Command("paste")
	waitWorkspace(t, p, tester, func() bool { return !p.busy })
	if len(p.composerFiles[""]) != 2 || p.model.Draft != "keep description" || !strings.Contains(p.problem, "重新粘贴") || len(p.composerFilePending[""]) != 0 {
		t.Fatal("bad pasted image damaged earlier references", p.problem)
	}
}

func TestWorkspacePlainURLPasteDoesNotGrantLocalFileCapture(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	tester.SetClipboardData(transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.URIList, []byte("file:///tmp/unselected.txt")),
		transfer.Bytes(transfer.Text, []byte("ordinary link text")),
	)))
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Command("paste")
	if p.model.Draft != "ordinary link text" || len(p.composerFiles[""]) != 0 || p.busy || len(requests) != 0 {
		t.Fatal("ordinary text/URL paste was treated as selected files", p.model.Draft, p.problem)
	}
}
