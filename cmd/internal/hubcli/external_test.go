// INPUT: Synthetic engine plugins and explicitly selected operator flags
// OUTPUT: Validation, flag registration and cold snapshot regression checks
// POS: [L7 Hub entry test] Covers CLI composition without probing or starting engines.
package hubcli

import (
	"flag"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/bootstrap"
)

func TestCustomEngineFlags(t *testing.T) {
	p := bootstrap.EnginePlugin{EngineSpec: hub.EngineSpec{ID: "demo", Name: "Demo", Transports: []string{"one", "two"}}}
	flags := flag.NewFlagSet("test", flag.ContinueOnError)
	var external ExternalFlags
	if err := external.RegisterPlugins(flags, []bootstrap.EnginePlugin{p, p}); err == nil || flags.Lookup("demo-command") != nil {
		t.Fatal("partially registered duplicate plugin")
	}
	if err := external.RegisterPlugins(flags, []bootstrap.EnginePlugin{{}}); err == nil {
		t.Fatal("accepted missing transport")
	}
	if err := external.RegisterPlugins(flags, []bootstrap.EnginePlugin{p}); err != nil {
		t.Fatal(err)
	}
	if err := flags.Parse([]string{"-demo-command", "/example/demo", "-demo-transport", "two", "-external-host-approved"}); err != nil {
		t.Fatal(err)
	}
	entries, err := external.ExternalSnapshots(flags)
	if err != nil || len(entries) != 1 || entries[0].Vendor != "demo" || entries[0].Transport != "two" || !external.Supports("demo") {
		t.Fatal(entries, err)
	}
}
