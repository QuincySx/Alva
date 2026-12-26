package theme

import (
	"bytes"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

type tokenJSON struct {
	Name   string          `json:"name"`
	Type   string          `json:"type"`
	Value  json.RawMessage `json:"value"`
	Dark   json.RawMessage `json:"dark"`
	Narrow json.RawMessage `json:"narrow"`
}

func readTokens(t *testing.T) []tokenJSON {
	t.Helper()
	data, err := os.ReadFile("../design.json")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Tokens []tokenJSON }
	if err = json.Unmarshal(data, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Tokens
}

func hexOf(c Color) string {
	if c.A == 0xFF {
		return fmt.Sprintf("#%02X%02X%02X", c.R, c.G, c.B)
	}
	return fmt.Sprintf("#%02X%02X%02X%02X", c.R, c.G, c.B, c.A)
}

func unquote(raw json.RawMessage) string {
	var s string
	_ = json.Unmarshal(raw, &s)
	return s
}

func TestPaletteCoversDesignColors(t *testing.T) {
	colors := 0
	for _, tok := range readTokens(t) {
		if tok.Type != "color" {
			continue
		}
		colors++
		field := strings.ToUpper(tok.Name[len("color."):][:1]) + tok.Name[len("color.")+1:]
		for name, palette := range map[string]Palette{"light": Light, "dark": Dark} {
			got := reflect.ValueOf(palette).FieldByName(field)
			if !got.IsValid() {
				t.Fatalf("Palette has no field %s for %s", field, tok.Name)
			}
			want := unquote(tok.Value)
			if name == "dark" && tok.Dark != nil {
				want = unquote(tok.Dark)
			}
			if gotHex := hexOf(got.Interface().(Color)); !strings.EqualFold(gotHex, want) {
				t.Errorf("%s %s: %s want %s", tok.Name, name, gotHex, want)
			}
		}
	}
	if fields := reflect.TypeOf(Palette{}).NumField(); fields != colors+2 {
		t.Fatalf("Palette has %d fields for %d design colors plus the popup and composer shadows", fields, colors)
	}
	if colors != 25 {
		t.Fatalf("design source color count changed to %d: review every component before accepting", colors)
	}
}

func TestNarrowViewportValuesAndScale(t *testing.T) {
	if SizeSidebar != 220 || SizeNavigation != 208 || SizePanel(false) != 432 || SizePanel(true) != 320 || SizeViewportWidth(true) != 1024 {
		t.Fatal("narrow sizes drifted from the design tokens (the sidebar and settings navigation keep 220 and 208 in Narrow: no icon rail)")
	}
	if SizeHeader != 36 || SizePanelHeader != 52 {
		t.Fatal("page header is the 36 toolbar row, the resource panel header stays 52")
	}
	if ControlHeight != 32 || ControlIcon != 28 || FontSizeBody != 13 || RadiusCtrl != 8 || BorderFocus != 2 {
		t.Fatal("normal-density control scale drifted (button 36px and 12/14/16/24/32 type are retired)")
	}
	if RadiusPane != 14 || RadiusCard != 16 || RadiusComposer != 18 || SpaceSidebarX != 9 || SpaceSidebarY != 10 {
		t.Fatal("pane, card and composer radii or sidebar insets drifted")
	}
	if For(true) != Dark || For(false) != Light {
		t.Fatal("For selected the wrong palette")
	}
}

func TestAppearanceShadows(t *testing.T) {
	for _, tc := range []struct {
		name      string
		got, want Shadow
	}{
		{"light popup", Light.Popup, Shadow{Y: 8, Blur: 30, Spread: -6, Color: Color{0x20, 0x26, 0x35, 0x1A}}},
		{"dark popup", Dark.Popup, Shadow{Y: 8, Blur: 30, Spread: -6, Color: Color{A: 0x66}}},
		{"light composer", Light.Composer, Shadow{Y: 2, Blur: 10, Spread: -2, Color: Color{0x0F, 0x17, 0x2A, 0x0F}}},
		{"dark composer", Dark.Composer, Shadow{Y: 4, Blur: 20, Spread: -4, Color: Color{A: 0x48}}},
	} {
		if tc.got != tc.want {
			t.Errorf("%s shadow: %+v want %+v", tc.name, tc.got, tc.want)
		}
	}
}

// exporter runs the design exporter into out; it skips unless ALVA_SMALLPEN_TEST=1
// is set because TestTokensJSONMatchesTokensCSS already verifies every token in
// design.json against alva.smallpen/tokens.css in milliseconds without shelling out
// to the smallpen CLI.
func exporter(t *testing.T, out string, env ...string) ([]byte, error) {
	t.Helper()
	if os.Getenv("ALVA_SMALLPEN_TEST") != "1" {
		t.Skip("set ALVA_SMALLPEN_TEST=1 to shell out to the smallpen CLI (design_sync_test.go already checks every token)")
	}
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found; the exporter is a Python script")
	}
	if _, err := exec.LookPath("smallpen"); err != nil {
		t.Skip("smallpen CLI not found on PATH; install @smallpen/cli to compare the design package with the committed JSON (CI runners do not have it)")
	}
	script, err := filepath.Abs("../../../../docs/design/alva/source/export_tokens.py")
	if err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(python, "-I", script, out)
	cmd.Env = append(os.Environ(), env...)
	return cmd.CombinedOutput()
}

func TestKitExport(t *testing.T) {
	python, err := exec.LookPath("python3")
	if err != nil {
		t.Skip("python3 not found; Kit export tests require Python")
	}
	cmd := exec.Command(python, "-BI", "../../../../docs/design/alva/source/test_export_tokens.py")
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("Kit exporter regression tests failed: %v\n%s", err, output)
	}
}

func TestKitJSONMatchesDesignSource(t *testing.T) {
	out := t.TempDir()
	if combined, err := exporter(t, out); err != nil {
		t.Fatalf("exporter failed: %v\n%s", err, combined)
	}
	got, err := os.ReadFile(filepath.Join(out, "design.json"))
	if err != nil {
		t.Fatal(err)
	}
	want, err := os.ReadFile("../design.json")
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want) {
		t.Fatal("design.json differs from alva.smallpen: run the design exporter and go generate ./apps/ui/kit/theme")
	}
}

// A Token whose name the table does not know must fail the export, never be skipped.
func TestTokenExportRejectsUnknownTokenName(t *testing.T) {
	source, err := filepath.Abs("../../../../docs/design/alva/alva.smallpen")
	if err != nil {
		t.Fatal(err)
	}
	pkg := filepath.Join(t.TempDir(), "alva.smallpen")
	if err := os.CopyFS(pkg, os.DirFS(source)); err != nil {
		t.Fatal(err)
	}
	css := filepath.Join(pkg, "tokens.css")
	data, err := os.ReadFile(css)
	if err != nil {
		t.Fatal(err)
	}
	renamed := bytes.ReplaceAll(data, []byte("--color-scrim:"), []byte("--color-scrimm:"))
	if bytes.Equal(renamed, data) {
		t.Fatal("tokens.css has no --color-scrim to rename")
	}
	if err := os.WriteFile(css, renamed, 0o644); err != nil {
		t.Fatal(err)
	}
	combined, err := exporter(t, t.TempDir(), "ALVA_DESIGN_PACKAGE="+pkg)
	if err == nil {
		t.Fatal("the export accepted a renamed Token")
	}
	if !bytes.Contains(combined, []byte("scrimm")) {
		t.Fatalf("the failure does not name the Token:\n%s", combined)
	}
}

func TestEmbeddedFontsAreTheDesignFonts(t *testing.T) {
	for _, name := range []string{"AlvaUISansSC-Regular.ttf", "AlvaUISansSC-SemiBold.ttf", "JetBrainsMono-Regular.ttf", "OFL.txt", "JetBrainsMono-OFL.txt", "UI-NOTICE.json", "JetBrainsMono-NOTICE.json"} {
		ours, err := FontFiles.ReadFile("fonts/" + name)
		if err != nil {
			t.Fatal(err)
		}
		design, err := os.ReadFile(filepath.Join("../../../../docs/design/alva/fonts", name))
		if err != nil || !bytes.Equal(ours, design) {
			t.Errorf("fonts/%s differs from docs/design/alva/fonts/%s", name, name)
		}
	}
}
