package hub

import (
	"errors"
	"strings"
	"testing"
)

func TestParseSemVerAndCompare(t *testing.T) {
	v100, err := ParseSemVer("1.0.0")
	if err != nil {
		t.Fatal(err)
	}
	v110, err := ParseSemVer("1.1.0")
	if err != nil {
		t.Fatal(err)
	}
	if CompareSemVer(v100, v110) != -1 || CompareSemVer(v110, v100) != 1 || CompareSemVer(v100, v100) != 0 {
		t.Fatal("unexpected semver comparison")
	}
	for _, bad := range []string{"", "1.0", "01.0.0", "1.0.0-alpha", "v1.0.0", "1.2.3.4"} {
		if _, err := ParseSemVer(bad); !errors.Is(err, ErrInvalidPluginManifest) {
			t.Fatalf("expected invalid semver for %q, got %v", bad, err)
		}
	}
}

func TestParsePluginManifestStrictValidation(t *testing.T) {
	sha := strings.Repeat("a", 64)
	validJSON := `{
  "schema_version": 1,
  "id": "artideck",
  "name": "协作工件",
  "version": "1.0.0",
  "min_alva_version": "0.1.0",
  "capabilities": ["workspace:read", "workspace:write_owned", "mcp:stdio", "panel:right", "skill"],
  "owned_workspace_paths": [".alva-deck"],
  "targets": {
    "darwin-arm64": {"path": "bin/darwin-arm64/alva-deck", "sha256": "` + sha + `"}
  },
  "files": {
    "SKILL.md": "` + sha + `",
    "bin/darwin-arm64/alva-deck": "` + sha + `"
  },
  "skill": {"path": "SKILL.md"},
  "mcp": {"name": "artideck", "transport": "stdio", "use_plugin_binary": true, "args": ["mcp", "--root", "${WORKSPACE_ROOT}"]},
  "right_panel": {"id": "right.artideck", "kind": "plugin:artideck", "title": "协作工件", "icon": "sparkles", "renderer": "artideck.v1"},
  "effects": {"workspace_paths": [".alva-deck"], "native_process": true}
}`
	m, err := ParsePluginManifest([]byte(validJSON))
	if err != nil {
		t.Fatalf("ParsePluginManifest valid failed: %v", err)
	}
	if target, ok := m.TargetFor("darwin", "arm64"); !ok || target.SHA256 != sha {
		t.Fatalf("TargetFor mismatch: %+v %v", target, ok)
	}

	// Unknown field must fail.
	unknown := strings.Replace(validJSON, `"version": "1.0.0",`, `"version": "1.0.0", "extra_field": 1,`, 1)
	if _, err := ParsePluginManifest([]byte(unknown)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected unknown field error, got %v", err)
	}

	// Path traversal and Windows drive prefixes must fail.
	for _, badPath := range []string{"../SKILL.md", "C:SKILL.md", "D:/evil", "/abs/path", `a\b`} {
		if ValidPluginRelPath(badPath) {
			t.Fatalf("expected ValidPluginRelPath(%q) == false", badPath)
		}
	}
	traversal := strings.Replace(validJSON, `"SKILL.md"`, `"../SKILL.md"`, 1)
	if _, err := ParsePluginManifest([]byte(traversal)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected traversal error, got %v", err)
	}

	// Capability diff helper.
	added := CapabilitiesAdded([]string{"workspace:read"}, []string{"workspace:read", "network", "mcp:stdio"})
	if len(added) != 2 || added[0] != "mcp:stdio" || added[1] != "network" {
		t.Fatalf("CapabilitiesAdded mismatch: %v", added)
	}
}
