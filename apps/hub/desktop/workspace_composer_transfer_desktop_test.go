// INPUT: Real MyGo clipboard/drop events, generated PNG bytes and disposable file/catalog fixtures.
// OUTPUT: Explicit-only paste/drop, format priority, guarded providers and durable reference restore regressions.
// POS: [L7 Hub UI acceptance] Uses real controls and shared storage without windows, user files or model accounts.
//go:build desktop

package hubdesktop

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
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

func TestComposerPicturesSurviveNavigationPreviewAndSelectiveSend(t *testing.T) {
	app, err := bootstrap.Open(t.Context(), bootstrap.Config{Demo: true, DataDirectory: filepath.Join(t.TempDir(), "data"), OpenStores: bootstrap.LocalStores})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := app.Close(context.Background()); err != nil {
			t.Error(err)
		}
	})
	p := NewNativePage(app.Service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	first, err := app.Service.Create(t.Context(), "图像草稿", "")
	if err != nil {
		t.Fatal(err)
	}
	second, err := app.Service.Create(t.Context(), "另一个会话", "")
	if err != nil {
		t.Fatal(err)
	}
	selectSession := func(id string) {
		p.selectSession(id)
		waitWorkspace(t, p, tester, func() bool {
			return p.detail.Session.ID == id && p.workspaceDraftEntry(p.workspaceComposerDraftScope()).known && !p.polling
		})
	}
	selectSession(first.ID)
	if err := tester.Click("Message"); err != nil {
		t.Fatal(err)
	}
	tester.Type("看终端日志")
	tester.Key(0, ui.KeyLeft)
	tester.Key(0, ui.KeyLeft)
	paste := func(raw []byte, n int) {
		tester.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, raw))))
		tester.Command("paste")
		waitWorkspace(t, p, tester, func() bool {
			return !p.busy && len(p.composerFiles[p.selected]) == n && p.composerPictures.entries[p.composerFiles[p.selected][n-1]] != nil && p.composerPictures.entries[p.composerFiles[p.selected][n-1]].thumb != nil
		})
	}
	paste(workspaceTransferPNG(t), 1)
	var long bytes.Buffer
	if err := png.Encode(&long, image.NewGray(image.Rect(0, 0, 80, 9100))); err != nil {
		t.Fatal(err)
	}
	paste(long.Bytes(), 2)
	keep, remove := p.composerFiles[first.ID][0], p.composerFiles[first.ID][1]
	selectSession(second.ID)
	if len(p.composerFiles[second.ID]) != 0 || len(p.composerPictures.entries) != 0 {
		t.Fatal("another session inherited image previews")
	}
	selectSession(first.ID)
	waitWorkspace(t, p, tester, func() bool {
		return p.composerPictures.entries[remove] != nil && p.composerPictures.entries[remove].thumb != nil
	})
	if err := tester.Click("预览截图 2"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool { return len(p.composerPictures.tiles) > 0 })
	if p.composerPictures.open != remove || p.composerPictures.entries[remove].height != 9100 || len(p.composerPictures.tiles) < 2 {
		t.Fatal("wrong or truncated original preview")
	}
	if err := tester.Click("原始大小"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if !p.composerPictures.actual {
		t.Fatal("original pixels unavailable")
	}
	tester.Key(0, ui.KeyEscape)
	tester.Frame()
	if p.composerPictures.open.ID != "" || p.model.Draft != "看终端日志" {
		t.Fatal("dismiss lost the draft")
	}
	tester.Type("报错")
	tester.Frame()
	if p.model.Draft != "看终端报错日志" {
		t.Fatal("dismiss did not restore the draft caret", p.model.Draft)
	}
	if err := tester.Click("移除截图 2"); err != nil {
		t.Fatal(err)
	}
	tester.Frame()
	if len(p.composerFiles[first.ID]) != 1 || p.composerFiles[first.ID][0] != keep {
		t.Fatal("removed the wrong screenshot")
	}
	if err := tester.Click("Send"); err != nil {
		t.Fatal(err)
	}
	waitWorkspace(t, p, tester, func() bool {
		requests, err := app.Service.PendingApprovals(t.Context(), first.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, request := range requests {
			if err := app.Service.RespondApproval(t.Context(), first.ID, request.ID, true); err != nil {
				t.Fatal(err)
			}
		}
		return !p.busy && !app.Runtime.HasActive() && len(p.composerFiles[first.ID]) == 0
	})
	history, err := app.Store.History(t.Context(), first.ID, 0, 128)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range history {
		if entry.Input == "看终端报错日志" && len(entry.InputFiles) == 1 && entry.InputFiles[0].ID == keep.ID {
			return
		}
	}
	t.Fatal("sent message did not contain exactly the retained image")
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

func TestMixedAttachmentsRetainOriginalsInSendOrder(t *testing.T) {
	var second bytes.Buffer
	if err := png.Encode(&second, image.NewGray(image.Rect(0, 0, 24, 42))); err != nil {
		t.Fatal(err)
	}
	type attachment struct {
		name, mime string
		data       []byte
	}
	inputs := []attachment{{"first.png", "image/png", workspaceTransferPNG(t)}, {"second.png", "image/png", second.Bytes()}}
	for _, movie := range []attachment{{name: "preview.mp4", mime: "video/mp4"}, {name: "preview.mov", mime: "video/quicktime"}} {
		raw, err := os.ReadFile(filepath.Join("testdata", movie.name))
		if err != nil {
			t.Fatal(err)
		}
		movie.data = raw
		inputs = append(inputs, movie)
	}
	for _, name := range []string{"日志甲", "日志乙"} {
		inputs = append(inputs, attachment{name + ".txt", "text/plain", []byte(strings.Repeat(name+"\n", 4500))})
	}
	for _, mode := range []string{"paste and drop", "drop together"} {
		t.Run(mode, func(t *testing.T) {
			dir := t.TempDir()
			var paths []string
			for _, input := range inputs {
				path := filepath.Join(dir, input.name)
				if err := os.WriteFile(path, input.data, 0600); err != nil {
					t.Fatal(err)
				}
				paths = append(paths, path)
			}
			app, err := bootstrap.Open(t.Context(), bootstrap.Config{Demo: true, DataDirectory: filepath.Join(dir, "store"), OpenStores: bootstrap.LocalStores})
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() {
				if err := app.Close(context.Background()); err != nil {
					t.Error(err)
				}
			})
			page := NewNativePage(app.Service)
			tester := ui.NewTester(workspaceStaticView(page), 960, 680)
			session, err := app.Service.Create(t.Context(), "多附件", "")
			if err != nil {
				t.Fatal(err)
			}
			page.selectSession(session.ID)
			waitWorkspace(t, page, tester, func() bool {
				return page.detail.Session.ID == session.ID && page.workspaceDraftEntry(page.workspaceComposerDraftScope()).known && !page.polling
			})
			if err := tester.Click("Message"); err != nil {
				t.Fatal(err)
			}
			const prompt = "对照六份附件"
			tester.Type(prompt)
			waitCount := func(want int) {
				t.Helper()
				waitWorkspace(t, page, tester, func() bool { return !page.busy && len(page.composerFiles[session.ID]) == want })
			}
			drop := func(paths []string) {
				t.Helper()
				box, found := tester.Find("Message")
				if !found || !tester.DropFiles(box.X+box.W/2, box.Y+box.H/2, paths...) {
					t.Fatal("drop into composer failed")
				}
			}
			switch mode {
			case "paste and drop":
				for i, input := range inputs[:2] {
					tester.SetClipboardData(transfer.New(transfer.NewItem(transfer.Bytes(transfer.PNG, input.data))))
					tester.Command("paste")
					waitCount(i + 1)
				}
				drop(paths[2:4])
				waitCount(4)
				for i, input := range inputs[4:] {
					tester.SetClipboard(string(input.data))
					tester.Command("paste")
					waitCount(5 + i)
				}
			case "drop together":
				drop(paths)
				waitCount(6)
			}
			waitWorkspace(t, page, tester, func() bool {
				for _, sel := range page.composerFiles[session.ID][:2] {
					e := page.composerPictures.entries[sel]
					if e == nil || e.thumb == nil {
						return false
					}
				}
				return true
			})
			tester.Frame()
			removeLast := "移除文本片段 2"
			if mode == "drop together" {
				removeLast = "Remove captured file " + inputs[5].name
			}
			viewport, foundViewport := tester.Find("Composer attachments")
			last, foundLast := tester.Find(removeLast)
			if !foundViewport || !foundLast || last.H < workspaceIconControlSize || last.Y+last.H > viewport.Y+viewport.H || last.X+last.W > viewport.X+viewport.W {
				t.Fatalf("sixth remove button outside attachment viewport: %v in %v", last, viewport)
			}
			expected := append([]attachment(nil), inputs...)
			if mode == "paste and drop" {
				connectionClick(t, tester, "预览文本片段 2")
				v := page.draftPreviews.open
				waitWorkspace(t, page, tester, func() bool { return !v.loading })
				end := v.next
				connectionClick(t, tester, "编辑本段")
				tester.Key(ui.Cmd, ui.KeyA)
				tester.Type("修订日志")
				connectionClick(t, tester, "保存修改")
				waitWorkspace(t, page, tester, func() bool { return page.draftPreviews.open == nil })
				expected[5].data = append([]byte("修订日志"), inputs[5].data[end:]...)
			}
			for _, path := range paths {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			}
			if page.model.Draft != prompt {
				t.Fatal("attachments changed the message body")
			}
			if err := tester.Click("Send"); err != nil {
				t.Fatal(err)
			}
			waitWorkspace(t, page, tester, func() bool {
				requests, err := app.Service.PendingApprovals(t.Context(), session.ID)
				if err != nil {
					t.Fatal(err)
				}
				for _, r := range requests {
					if err := app.Service.RespondApproval(t.Context(), session.ID, r.ID, true); err != nil {
						t.Fatal(err)
					}
				}
				return !page.busy && !app.Runtime.HasActive() && len(page.composerFiles[session.ID]) == 0
			})
			history, err := app.Store.History(t.Context(), session.ID, 0, 128)
			if err != nil {
				t.Fatal(err)
			}
			for _, entry := range history {
				if entry.Input != prompt {
					continue
				}
				if len(entry.InputFiles) != len(inputs) {
					t.Fatalf("received %d of %d files", len(entry.InputFiles), len(inputs))
				}
				seen := map[string]bool{}
				for i, file := range entry.InputFiles {
					want := expected[i]
					if file.ID == "" || seen[file.ID] || !strings.EqualFold(strings.Split(file.MediaType, ";")[0], want.mime) || file.SHA256 != fmt.Sprintf("%x", sha256.Sum256(want.data)) {
						t.Fatalf("receipt %d (%s) does not match %s: %#v", i, file.Name, want.name, file)
					}
					seen[file.ID] = true
				}
				return
			}
			t.Fatal("six-file submission missing from session history")
		})
	}
}
