package main

import (
	"bytes"
	"strings"
	"testing"
)

func TestAlvaDevWorkbenchExportFlags(t *testing.T) {
	var out, diag bytes.Buffer
	if err := run(t.Context(), []string{"workbench-export"}, strings.NewReader(""), &out, &diag); err != nil {
		t.Fatalf("workbench-export with no args should print defaults: %v", err)
	}
	if !strings.Contains(diag.String(), "-out") {
		t.Fatalf("expected flag defaults in stderr, got %q", diag.String())
	}
	if err := run(t.Context(), []string{"workbench-export", "--in", "a.json", "--left", "b.json", "--out", "o.html"}, strings.NewReader(""), &out, &diag); err == nil {
		t.Fatal("expected error combining --in and --left")
	}
	if err := run(t.Context(), []string{"workbench-export", "--in", "a.json"}, strings.NewReader(""), &out, &diag); err == nil {
		t.Fatal("expected error when --out is omitted")
	}
}
