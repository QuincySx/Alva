package pluginexec

import (
	"bytes"
	"strings"
	"testing"
)

func TestRunRequiresExplicitDataDirAndPlugin(t *testing.T) {
	t.Setenv("ALVA_HUB_DATA_DIR", "")
	var diag bytes.Buffer
	if err := Run(t.Context(), []string{"--plugin", "artideck"}, strings.NewReader(""), &diag, &diag); err == nil {
		t.Fatal("expected error when --data-dir is missing")
	}
	if err := Run(t.Context(), []string{"--data-dir", t.TempDir()}, strings.NewReader(""), &diag, &diag); err == nil {
		t.Fatal("expected error when --plugin is missing")
	}
}
