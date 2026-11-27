// INPUT: Native developer entry without a model service and a substituted local file opener.
// OUTPUT: One-click standalone HTML access through the ordinary developer page.
// POS: [L7 Hub UI tests] Verifies cold navigation and local workbench opening without invoking the OS.
//go:build desktop

package hubdesktop

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/egoist/mygo/ui"
)

func TestNativeDeveloperOpensWorkbenchWithoutAModel(t *testing.T) {
	service, requests := fixture(t)
	p := NewNativePage(service)
	tester := ui.NewTester(workspaceStaticView(p), 1240, 850)
	if err := workspaceTestWorkbenchMenu(tester, "开发者"); err != nil {
		t.Fatal(err)
	}
	var path string
	p.developer.workbench.open = func(file string) error {
		path = file
		return errors.New("native opener unavailable")
	}
	tester.Frame()
	if _, err := os.Stat(filepath.Join(service.DataDirectory, "eval-workbench")); !os.IsNotExist(err) {
		t.Fatal("visiting developer page materialized the workbench before explicit opening", err)
	}
	connectionClick(t, tester, "打开评测工作台")
	w := &p.developer.workbench
	settleDeveloperAuditFile(t, p, tester, func() bool { return w.busy })
	if !filepath.IsAbs(path) || filepath.Ext(path) != ".html" || !w.failed || !strings.Contains(w.status, path) || len(requests) != 0 {
		t.Fatal("standalone workbench did not stay available after the opener failed", path, w.status)
	}
	if info, err := os.Stat(path); err != nil || !info.Mode().IsRegular() {
		t.Fatal("opener did not receive the locally materialized HTML file", err)
	}
}
