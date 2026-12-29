package relay

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestReadAndSearchPagedFile(t *testing.T) {
	var b strings.Builder
	for i := 1; i <= 250; i++ {
		if i == 175 {
			fmt.Fprintf(&b, "line %d: NEEDLE_MATCH here\n", i)
		} else {
			fmt.Fprintf(&b, "line %d: normal content\n", i)
		}
	}
	fp := filepath.Join(t.TempDir(), "big.log")
	if err := os.WriteFile(fp, []byte(b.String()), 0o600); err != nil {
		t.Fatal(err)
	}

	page, err := ReadPagedFile(fp, 101, 50)
	if err != nil {
		t.Fatalf("ReadPagedFile: %v", err)
	}
	if page.TotalLines != 250 || !page.HasMore || len(page.Lines) != 50 || page.Lines[0].Number != 101 || page.Lines[49].Number != 150 {
		t.Fatalf("unexpected page slice: total=%d hasMore=%v len=%d first=%+v last=%+v", page.TotalLines, page.HasMore, len(page.Lines), page.Lines[0], page.Lines[49])
	}

	hits, err := SearchPagedFile(fp, "needle_match", 10)
	if err != nil || len(hits) != 1 || hits[0].Number != 175 {
		t.Fatalf("unexpected cross-page search hits: %+v err=%v", hits, err)
	}
}
