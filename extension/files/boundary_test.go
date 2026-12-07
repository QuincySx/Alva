package files

import (
	"os"
	"path/filepath"
	"testing"
)

func TestFileToolRejectsAmbiguousWriteWithoutDataLoss(t *testing.T) {
	w, _, _, tools := fileFixture(t)
	path := filepath.Join(w.Directory(), "keep.txt")
	for _, raw := range []string{`{"path":"keep.txt","content":null}`, `{"path":"keep.txt","content":"one","content":"two"}`, `{"path":"keep.txt","content":"\ud800"}`} {
		if err := os.WriteFile(path, []byte("original bytes"), 0600); err != nil {
			t.Fatal(err)
		}
		result, err := executeFile(t, w, tools, "write_file", raw)
		if err == nil && !result.IsError {
			t.Error("ambiguous write accepted")
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil || string(data) != "original bytes" {
			t.Fatal("invalid write changed existing content", string(data), readErr)
		}
	}
}
