// INPUT: Real product/native SQLite fixtures, confined project folders with skipped, protected, symlinked, special and very wide entries.
// OUTPUT: One-level listing bounds/sort/skip/guard/symlink rules, the files-tab search index and name-first matches, and 64 KiB appended file reads (Chinese across the boundary, line ends, binary, 1 MiB limit, changed file).
// POS: [L7 product tests] Listing reads names only; nothing recurses, follows a link, reads a body it should not, or executes.
package product

import (
	"bytes"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/projectfiles"
)

func TestWorkspaceFileImageUsesCurrentSessionFilePin(t *testing.T) {
	s, session := resourceService(t)
	src := image.NewNRGBA(image.Rect(0, 0, 9, 6))
	src.SetNRGBA(2, 3, color.NRGBA{R: 231, G: 17, B: 49, A: 255})
	var encoded bytes.Buffer
	if err := png.Encode(&encoded, src); err != nil {
		t.Fatal(err)
	}
	referenceFile(t, session, "preview.png", encoded.String())
	pin := selectReference(t, s, session, "preview.png")
	bitmap, err := s.ReadWorkspaceFileImage(t.Context(), session.ID, pin)
	if err != nil {
		t.Fatal(err)
	}
	if bitmap.Bounds() != src.Bounds() || color.NRGBAModel.Convert(bitmap.At(2, 3)) != src.At(2, 3) {
		t.Fatalf("unexpected preview bitmap: %v %v", bitmap.Bounds(), bitmap.At(2, 3))
	}
	foreign := pin
	foreign.BranchID = "another-branch"
	if _, err := s.ReadWorkspaceFileImage(t.Context(), session.ID, foreign); !errors.Is(err, ErrWorkspaceReferenceChanged) {
		t.Fatalf("foreign branch accepted: %v", err)
	}
	referenceFile(t, session, "preview.png", encoded.String()+"changed")
	if _, err := s.ReadWorkspaceFileImage(t.Context(), session.ID, pin); !errors.Is(err, ErrWorkspaceReferenceChanged) {
		t.Fatalf("replaced file accepted: %v", err)
	}
}

func TestWorkspaceMediaSnapshotStaysBoundToSelection(t *testing.T) {
	s, session := resourceService(t)
	const name = "intro.wav"
	const wave = "RIFF\x26\x00\x00\x00WAVEfmt \x10\x00\x00\x00\x01\x00\x01\x00\x40\x1f\x00\x00\x80\x3e\x00\x00\x02\x00\x10\x00data\x02\x00\x00\x00\x00\x00"
	referenceFile(t, session, name, wave)
	pin := selectReference(t, s, session, name)
	snapshot, err := s.ReadWorkspaceMedia(t.Context(), session.ID, pin)
	if err != nil || string(snapshot) != wave {
		t.Fatalf("read media snapshot: len=%d, err=%v", len(snapshot), err)
	}
	referenceFile(t, session, name, "replacement")
	if _, err := s.ReadWorkspaceMedia(t.Context(), session.ID, pin); !errors.Is(err, ErrWorkspaceReferenceChanged) {
		t.Fatalf("unexpected read for old pin: %v", err)
	}
	if string(snapshot) != wave {
		t.Fatal("playback snapshot changed along with its source")
	}
}

func listingNames(listing WorkspaceDirectoryListing) []string {
	names := make([]string, 0, len(listing.Entries))
	for _, entry := range listing.Entries {
		name := entry.Name
		if entry.Unavailable != "" {
			name += "|" + entry.Unavailable
		}
		names = append(names, name)
	}
	return names
}

func TestWorkspaceDirectoryListsOneSortedLevelWithSkippedProtectedAndLinks(t *testing.T) {
	s, p := resourceService(t)
	for _, path := range []string{
		"b.txt", "a.go", "Zeta/inner/deep.txt", "alpha/x.txt", ".git/HEAD", "node_modules/pad/index.js",
		"dist/app.js", "build/out.o", ".cache/c", ".idea/workspace.xml", "Pods/p", ".env", "keys/server.pem", ".hidden",
	} {
		referenceFile(t, p, path, "body of "+path)
	}
	if err := os.Symlink(filepath.Join(p.Workspace, "alpha"), filepath.Join(p.Workspace, "link-to-alpha")); err != nil {
		t.Fatal(err)
	}
	listing, err := s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, ".")
	if err != nil {
		t.Fatal(err)
	}
	got := strings.Join(listingNames(listing), ",")
	want := ".cache|已跳过 · 缓存,.git|已跳过 · 版本库,.idea|已跳过 · 编辑器配置,alpha,build|已跳过 · 构建输出,dist|已跳过 · 构建输出,keys,node_modules|已跳过 · 依赖目录,Pods|已跳过 · 依赖目录,Zeta," +
		".env|受保护,.hidden,a.go,b.txt,link-to-alpha|符号链接"
	if got != want || listing.Truncated || listing.Path != "." {
		t.Fatalf("root level:\n got %s\nwant %s", got, want)
	}
	for _, entry := range listing.Entries {
		if strings.Contains(entry.Path, "/") {
			t.Fatal("listing recursed below the root", entry)
		}
		if entry.Name == "link-to-alpha" && entry.Directory {
			t.Fatal("a symlink was followed to its folder", entry)
		}
	}
	keys, err := s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, "keys")
	if err != nil || strings.Join(listingNames(keys), ",") != "server.pem|受保护" || keys.Entries[0].Path != "keys/server.pem" {
		t.Fatal("a sensitive name was not shown as protected", keys, err)
	}
	zeta, err := s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, "Zeta")
	if err != nil || len(zeta.Entries) != 1 || zeta.Entries[0].Path != "Zeta/inner" || !zeta.Entries[0].Directory {
		t.Fatal("a nested level was not exactly one level", zeta, err)
	}
	for _, refused := range []string{".git", "node_modules", "link-to-alpha", "link-to-alpha/inner", "a.go", "missing", "../outside", "/abs", "alpha/"} {
		if _, err = s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, refused); err == nil {
			t.Fatalf("listing %q was not refused", refused)
		}
	}
	if _, err = s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, ".env"); err == nil {
		t.Fatal("a protected path was listed")
	}
	if _, err = s.ListWorkspaceDirectory(t.Context(), p.ID, "other-branch", "."); !errors.Is(err, ErrWorkspaceReferenceChanged) {
		t.Fatal("a stale branch listed the workspace", err)
	}
	if s.Runtime.HasActive() {
		t.Fatal("listing executed")
	}
}

func TestWorkspaceDirectoryReadsAtMostFiveThousandNames(t *testing.T) {
	s, p := resourceService(t)
	wide := filepath.Join(p.Workspace, "wide")
	if err := os.MkdirAll(wide, 0o700); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < WorkspaceDirectoryReadLimit+3; i++ {
		if err := os.WriteFile(filepath.Join(wide, fmt.Sprintf("f%05d", i)), nil, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	listing, err := s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, "wide")
	if err != nil || len(listing.Entries) != WorkspaceDirectoryReadLimit || !listing.Truncated {
		t.Fatal("a wide folder was not bounded and marked", len(listing.Entries), listing.Truncated, err)
	}
	for i := 1; i < len(listing.Entries); i++ {
		if strings.ToLower(listing.Entries[i-1].Name) > strings.ToLower(listing.Entries[i].Name) {
			t.Fatal("the names read were not sorted", listing.Entries[i-1], listing.Entries[i])
		}
	}
	small, err := s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, ".")
	if err != nil || small.Truncated || len(small.Entries) != 1 {
		t.Fatal("a small folder claimed truncation", small, err)
	}
}

func TestWorkspaceDirectoryMissingProjectSaysWhy(t *testing.T) {
	s, p := resourceService(t)
	if err := os.RemoveAll(p.Workspace); err != nil {
		t.Fatal(err)
	}
	if _, err := s.ListWorkspaceDirectory(t.Context(), p.ID, p.ActiveBranchID, "."); !errors.Is(err, fs.ErrNotExist) {
		t.Fatal("a deleted project did not report that it is gone", err)
	}
}

func TestWorkspaceFileIndexSkipsAndRanksNamesBeforePaths(t *testing.T) {
	s, p := resourceService(t)
	for _, path := range []string{
		"docs/design/login-flow.md", "e2e/login.spec.ts", "src/hooks/useLogin.ts", "src/login/LoginForm.tsx", "src/login/validate.ts",
		"src/login/login.css", "dist/login.js", "node_modules/login/index.js", ".env.login", "中文/登录说明.md",
	} {
		referenceFile(t, p, path, "body")
	}
	index, err := s.WorkspaceFileIndex(t.Context(), p.ID, p.ActiveBranchID)
	if err != nil || index.Limited {
		t.Fatal(index, err)
	}
	for _, entry := range index.Entries {
		if strings.HasPrefix(entry.Path, "dist/") || strings.HasPrefix(entry.Path, "node_modules/") || entry.Name == ".env.login" || entry.Path == "." {
			t.Fatal("index kept a skipped, protected or root entry", entry)
		}
	}
	matches := MatchWorkspaceFiles(index, "LOGIN")
	var order []string
	for _, match := range matches {
		order = append(order, match.Path)
	}
	want := "docs/design/login-flow.md,e2e/login.spec.ts,src/hooks/useLogin.ts,src/login,src/login/LoginForm.tsx,src/login/login.css,src/login/validate.ts"
	if strings.Join(order, ",") != want {
		t.Fatalf("matches not name-first then path:\n got %s\nwant %s", strings.Join(order, ","), want)
	}
	byPath := map[string]WorkspaceFileMatch{}
	for _, match := range matches {
		byPath[match.Path] = match
	}
	if m := byPath["src/hooks/useLogin.ts"]; !m.NameMatch || m.Name[m.NameHit[0]:m.NameHit[1]] != "Login" || m.Parent != "src/hooks" {
		t.Fatal("name hit range wrong", m)
	}
	if m := byPath["src/login/validate.ts"]; m.NameMatch || m.Parent[m.ParentHit[0]:m.ParentHit[1]] != "login" {
		t.Fatal("path-only hit range wrong", m)
	}
	if m := byPath["src/login"]; !m.Directory || !m.NameMatch {
		t.Fatal("a folder was not a result", m)
	}
	chinese := MatchWorkspaceFiles(index, "登录")
	if len(chinese) != 1 || chinese[0].Name[chinese[0].NameHit[0]:chinese[0].NameHit[1]] != "登录" {
		t.Fatal("a Chinese name was not matched by its characters", chinese)
	}
	if MatchWorkspaceFiles(index, "") != nil || len(MatchWorkspaceFiles(index, "nothing-here")) != 0 {
		t.Fatal("empty or missing queries matched")
	}
	for i := 0; i < WorkspaceFileIndexNodes; i++ {
		referenceFile(t, p, fmt.Sprintf("many/f%04d.txt", i), "")
	}
	index, err = s.WorkspaceFileIndex(t.Context(), p.ID, p.ActiveBranchID)
	if err != nil || !index.Limited || len(index.Entries) >= WorkspaceFileIndexNodes {
		t.Fatal("index over budget was not limited", len(index.Entries), index.Limited, err)
	}
}

func TestWorkspaceFileReadsAppendWholeLinesAndCharacters(t *testing.T) {
	s, p := resourceService(t)
	// One long Chinese line crosses the 64 KiB boundary: the read ends on a
	// whole character; then lines end the later reads.
	var doc strings.Builder
	for doc.Len() < WorkspaceFilePageBytes+100 {
		doc.WriteString("资料执行与成果")
	}
	doc.WriteString("\n")
	for i := 0; doc.Len() < 3*WorkspaceFilePageBytes; i++ {
		fmt.Fprintf(&doc, "第%05d行：继续读取会接在已显示内容后面。\n", i)
	}
	referenceFile(t, p, "说明.txt", doc.String())
	tab := resourceFileTab(t, s, p, "说明.txt")
	var read bytes.Buffer
	for reads := 0; ; reads++ {
		page, err := s.WorkspaceResource(t.Context(), p.ID, tab)
		if err != nil {
			t.Fatal(err)
		}
		body := page.Body
		if body.Binary || !utf8.Valid(body.Data) || body.Offset != int64(read.Len()) || len(body.Data) > WorkspaceFilePageBytes || body.Limited {
			t.Fatalf("read %d: binary=%v valid=%v offset=%d len=%d", reads, body.Binary, utf8.Valid(body.Data), body.Offset, len(body.Data))
		}
		if reads == 0 && (len(body.Data) < WorkspaceFilePageBytes-3 || bytes.HasSuffix(body.Data, []byte("\n"))) {
			t.Fatal("the first read did not end on the character before the boundary", len(body.Data))
		}
		if reads > 0 && body.HasMore && !bytes.HasSuffix(body.Data, []byte("\n")) {
			t.Fatal("a later read did not end after its last line break", reads)
		}
		read.Write(body.Data)
		if !body.HasMore {
			break
		}
		tab.Offset = body.NextOffset
	}
	if read.String() != doc.String() {
		t.Fatal("appended reads lost or repeated bytes")
	}
	// A file changed between two reads is not appended to.
	tab.Offset = 0
	first, err := s.WorkspaceResource(t.Context(), p.ID, tab)
	if err != nil {
		t.Fatal(err)
	}
	referenceFile(t, p, "说明.txt", doc.String()+"more\n")
	tab.Offset = first.Body.NextOffset
	if _, err = s.WorkspaceResource(t.Context(), p.ID, tab); !errors.Is(err, ErrWorkspaceReferenceChanged) {
		t.Fatal("a changed file was appended to", err)
	}
}

func TestWorkspaceFileReadsStopAtOneMebibyte(t *testing.T) {
	s, p := resourceService(t)
	line := strings.Repeat("x", 99) + "\n"
	referenceFile(t, p, "big.json", strings.Repeat(line, 2*WorkspaceFilePreviewBytes/len(line)))
	tab := resourceFileTab(t, s, p, "big.json")
	var page WorkspaceResourcePage
	var err error
	for reads := 0; reads < 40; reads++ {
		page, err = s.WorkspaceResource(t.Context(), p.ID, tab)
		if err != nil {
			t.Fatal(err)
		}
		if page.Body.Limited {
			break
		}
		tab.Offset = page.Body.NextOffset
	}
	if !page.Body.Limited || !page.Body.HasMore || page.Body.NextOffset > WorkspaceFilePreviewBytes || page.Body.NextOffset < WorkspaceFilePreviewBytes-int64(len(line)) {
		t.Fatal("the preview limit was not reached and marked", page.Body.NextOffset, page.Body.Limited)
	}
	tab.Offset = WorkspaceFilePreviewBytes
	if _, err = s.WorkspaceResource(t.Context(), p.ID, tab); err == nil {
		t.Fatal("a read past the preview limit was allowed")
	}
}

func TestWorkspaceFileBinaryIsDecidedByTheFirstRead(t *testing.T) {
	s, p := resourceService(t)
	latin := []byte("caf\xe9 au lait, cr\xe8me br\xfbl\xe9e\n")
	referenceFile(t, p, "notes.dat", string(latin))
	referenceFile(t, p, "db.sqlite", "SQLite format 3\x00")
	referenceFile(t, p, "cut.txt", "末尾"[:4])
	for _, item := range []struct {
		path   string
		binary bool
	}{{"notes.dat", true}, {"db.sqlite", true}, {"cut.txt", false}} {
		page, err := s.WorkspaceResource(t.Context(), p.ID, resourceFileTab(t, s, p, item.path))
		if err != nil || page.Body.Binary != item.binary {
			t.Fatalf("%s: binary=%v err=%v", item.path, page.Body.Binary, err)
		}
	}
	if projectfiles.IsBinary("unknown", "", append([]byte("文"), 0xe4, 0xb8)) || !projectfiles.IsBinary("unknown", "", []byte{0xff, 0xfe, 'a', 'b'}) {
		t.Fatal("invalid UTF-8 apart from a cut character did not decide bytes")
	}
	if s.Runtime.HasActive() {
		t.Fatal("reading files executed")
	}
}
