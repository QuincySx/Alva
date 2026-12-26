package artideck

import (
	"strings"
	"testing"
)

func TestRenderArtifactPreviewHTMLAllKindsAndXSS(t *testing.T) {
	root := t.TempDir()
	items, err := InitDemo(root)
	if err != nil || len(items) != 4 {
		t.Fatalf("InitDemo: %v (%d)", err, len(items))
	}
	for _, it := range items {
		a, err := Read(root, it.ID)
		if err != nil {
			t.Fatal(err)
		}
		for _, dark := range []bool{false, true} {
			out, err := RenderArtifactPreviewHTML(a, dark)
			if err != nil {
				t.Fatalf("RenderArtifactPreviewHTML(%s, dark=%v): %v", it.ID, dark, err)
			}
			if len(out) > MaxPreviewHTMLBytes {
				t.Fatalf("%s exceeds MaxPreviewHTMLBytes: %d", it.ID, len(out))
			}
			if dark && !strings.Contains(out, `data-appearance="dark"`) {
				t.Fatalf("%s dark mode missing attribute", it.ID)
			}
			if strings.Contains(out, "<script") || strings.Contains(out, "http://") || strings.Contains(out, "https://") {
				t.Fatalf("%s preview contains forbidden tag or external URL", it.ID)
			}
			if a.Kind == KindWhiteboard && !strings.Contains(out, "<svg") && !strings.Contains(out, "marker-end") {
				t.Fatalf("whiteboard missing SVG arrows")
			}
		}
	}

	// Verify strict escaping of untrusted HTML & unsafe accent CSS injection.
	evil := Artifact{
		ID:      "xss-art",
		Kind:    KindArtboard,
		Title:   `<script>alert(1)</script>`,
		Summary: `<img src=x onerror=alert(2)>`,
		Groups: []OptionGroup{
			{
				ID:    "g1",
				Title: `Group <b>bold</b>`,
				Options: []ArtboardOption{
					{ID: "o1", Label: `<svg onload=alert(3)>`, Accent: `red;background-image:url(https://evil.example)`},
				},
			},
		},
	}
	out, err := RenderArtifactPreviewHTML(evil, false)
	if err != nil {
		t.Fatalf("RenderArtifactPreviewHTML evil: %v", err)
	}
	for _, banned := range []string{"<script>", "<img src=x", "<svg onload=", "https://evil.example", "background-image:"} {
		if strings.Contains(out, banned) {
			t.Fatalf("XSS preview leaked unescaped %q:\n%s", banned, out)
		}
	}
	if !strings.Contains(out, "&lt;script&gt;alert(1)&lt;/script&gt;") {
		t.Fatalf("expected escaped script text in output")
	}
}
