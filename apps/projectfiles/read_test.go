// INPUT: Temporary regular files in independent project roots and an observed replacement during path validation.
// OUTPUT: Regressions for restorable pins, project identity and regular file identity across preview and byte reads.
// POS: Standalone project file reader tests.
package projectfiles

import (
	"bytes"
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func TestReadBytesReturnsExactRangesAcrossTextLookingPages(t *testing.T) {
	browser := openReadFixture(t)
	data := bytes.Repeat([]byte("a"), 2*FilePageBytes+8)
	data[0] = 0
	data[FilePageBytes+5] = '\n'
	copy(data[2*FilePageBytes-1:], "文")
	writeReadFixture(t, filepath.Join(browser.directory, "payload"), string(data), time.Now())
	file, err := browser.Pin(t.Context(), "payload")
	if err != nil {
		t.Fatal(err)
	}
	for offset := 0; offset < len(data); offset += FilePageBytes {
		page, err := browser.ReadBytes(t.Context(), file, int64(offset))
		end := min(offset+FilePageBytes, len(data))
		if err != nil || page.Offset != int64(offset) || page.NextOffset != int64(end) || !bytes.Equal(page.Data, data[offset:end]) {
			t.Fatalf("expected exact byte range [%d,%d), got [%d,%d), err=%v", offset, end, page.Offset, page.NextOffset, err)
		}
	}
}

func TestBinaryPreviewRecognizesCommonContainers(t *testing.T) {
	for _, name := range []string{"report.docx", "sheet.xlsx", "slides.pptx", "book.epub", "project.sqlite3"} {
		browser := openReadFixture(t)
		writeReadFixture(t, filepath.Join(browser.directory, name), "payload", time.Now())
		file, err := browser.Pin(t.Context(), name)
		if err != nil {
			t.Fatal(err)
		}
		page, err := browser.Read(t.Context(), file, 0)
		if err != nil || !page.Binary || len(page.Data) != 0 || page.TotalBytes != 7 {
			t.Fatalf("%s should initially expose only metadata, got %+v (%v)", name, page, err)
		}
	}
	if !IsBinary("document", "", []byte("%PDF-1.7\n1 0 obj\n")) {
		t.Fatal("extensionless ASCII PDF should open in the binary inspector")
	}
}

func TestMarkdownAliasesAndMIMEAgreeWithPreview(t *testing.T) {
	for _, name := range []string{"README.md", "GUIDE.MARKDOWN", "notes.mkd", "changes.mdown", "log.mkdn"} {
		page := ClassifyPage(name, Page{Data: []byte("# title")})
		if !IsMarkdown(name, "") || page.Binary || page.MediaType != "text/markdown" {
			t.Fatalf("%s should yield a Markdown preview: %+v", name, page)
		}
	}
	if !IsMarkdown("README", "Text/Markdown; charset=utf-8") || IsMarkdown("app.js", "text/plain") {
		t.Fatal("expected an explicit Markdown media type to identify an extensionless document")
	}
}

func TestBrowserReadKeepsPinsScopedAcrossProjectsAndOpens(t *testing.T) {
	ctx := t.Context()
	first := openReadFixture(t)
	second := openReadFixture(t)
	stamp := time.Unix(1_700_000_000, 0)
	writeReadFixture(t, filepath.Join(first.directory, "notes.txt"), "first", stamp)
	writeReadFixture(t, filepath.Join(second.directory, "notes.txt"), "other", stamp)
	file, err := first.Pin(ctx, "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	other, err := second.Pin(ctx, "notes.txt")
	if err != nil {
		t.Fatal(err)
	}
	if file.Revision != other.Revision || file.Bytes != other.Bytes || file.Directory == other.Directory {
		t.Fatalf("expected the two files to differ only in project and contents: %+v and %+v", file, other)
	}
	if _, err := second.Read(ctx, file, 0); !errors.Is(err, ErrChanged) {
		t.Fatalf("preview of a different project's pin: %v", err)
	}
	if _, err := second.ReadBytes(ctx, file, 0); !errors.Is(err, ErrChanged) {
		t.Fatalf("byte read of a different project's pin: %v", err)
	}
	reopened, err := Open(file.Directory)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	restored := File{Directory: file.Directory, Path: file.Path, Name: file.Name, Revision: file.Revision, Bytes: file.Bytes}
	page, err := reopened.Read(ctx, restored, 0)
	if err != nil || string(page.Data) != "first" || page.Binary || page.NextOffset != 5 || page.HasMore {
		t.Fatalf("restored pin preview: %+v, %v", page, err)
	}
}

func TestBrowserRejectsAFileReplacedBeforeFinalValidation(t *testing.T) {
	for _, tc := range []struct {
		name, file string
		pin, bytes bool
	}{
		{name: "pin", file: "notes.txt", pin: true},
		{name: "preview", file: "notes.txt"},
		{name: "known binary metadata", file: "image.png"},
		{name: "binary bytes", file: "image.png", bytes: true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			browser := openReadFixture(t)
			path := filepath.Join(browser.directory, tc.file)
			stamp := time.Unix(1_700_000_000, 0)
			writeReadFixture(t, path, "before", stamp)
			file, err := browser.Pin(t.Context(), tc.file)
			if err != nil {
				t.Fatal(err)
			}
			guard := browser.guard
			checks := 0
			browser.guard, err = security.NewGuard(browser.directory, nil, security.PathResolverFunc(func(ctx context.Context, name string, access abi.Access) (string, error) {
				checks++
				if checks == 2 {
					if err := os.Rename(path, path+".old"); err != nil {
						t.Fatal(err)
					}
					writeReadFixture(t, path, "after!", stamp)
				}
				return guard.CheckPath(ctx, name, access)
			}), nil)
			if err != nil {
				t.Fatal(err)
			}
			var page Page
			switch {
			case tc.pin:
				_, err = browser.Pin(t.Context(), tc.file)
			case tc.bytes:
				page, err = browser.ReadBytes(t.Context(), file, 0)
			default:
				page, err = browser.Read(t.Context(), file, 0)
			}
			if !errors.Is(err, ErrChanged) || len(page.Data) != 0 || checks != 2 {
				t.Fatalf("source replaced at validation: page=%+v checks=%d err=%v", page, checks, err)
			}
		})
	}
}

func openReadFixture(t *testing.T) *Browser {
	t.Helper()
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	browser, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = browser.Close() })
	return browser
}

func writeReadFixture(t *testing.T, path, contents string, stamp time.Time) {
	t.Helper()
	if err := os.WriteFile(path, []byte(contents), 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chtimes(path, stamp, stamp); err != nil {
		t.Fatal(err)
	}
}
