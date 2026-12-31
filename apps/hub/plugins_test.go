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

func TestParsePluginManifestMiniappAndRequiresValidation(t *testing.T) {
	sha := strings.Repeat("b", 64)
	validMiniappJSON := `{
  "schema_version": 1,
  "id": "anim-studio",
  "name": "Animation Studio",
  "version": "1.0.0",
  "min_alva_version": "0.1.0",
  "capabilities": ["stage:miniapp", "workspace:read"],
  "files": {
    "ui/index.html": "` + sha + `",
    "ui/app.js": "` + sha + `"
  },
  "miniapp": {
    "entry": "ui/index.html",
    "title": "Animation Studio",
    "icon": "film",
    "media_dirs": ["assets/clips", "renders"],
    "companion_chat": "open"
  },
  "requires": {
    "mcp": ["media-mcp"],
    "connectors": ["feishu-prod"],
    "tools": ["ffmpeg", "ffprobe"]
  }
}`
	m, err := ParsePluginManifest([]byte(validMiniappJSON))
	if err != nil {
		t.Fatalf("valid miniapp manifest rejected: %v", err)
	}
	if got := m.EffectiveMiniappStateDirs(); len(got) != 1 || got[0] != ".alva/apps/anim-studio" {
		t.Fatalf("expected default state dir [.alva/apps/anim-studio], got %v", got)
	}
	if got := m.EffectiveMiniappMediaDirs(); len(got) != 2 || got[0] != "assets/clips" || got[1] != "renders" {
		t.Fatalf("unexpected media dirs: %v", got)
	}

	// Missing stage:miniapp capability must fail.
	noCap := strings.Replace(validMiniappJSON, `"stage:miniapp", `, ``, 1)
	if _, err := ParsePluginManifest([]byte(noCap)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error when stage:miniapp capability missing, got %v", err)
	}

	// Miniapp entry missing from files map must fail.
	missingEntry := strings.Replace(validMiniappJSON, `"entry": "ui/index.html"`, `"entry": "ui/missing.html"`, 1)
	if _, err := ParsePluginManifest([]byte(missingEntry)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error when miniapp.entry missing from files, got %v", err)
	}

	// Invalid title (>60 runes or empty) must fail.
	longTitle := strings.Replace(validMiniappJSON, `"title": "Animation Studio"`, `"title": "`+strings.Repeat("x", 61)+`"`, 1)
	if _, err := ParsePluginManifest([]byte(longTitle)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error for >60 char title, got %v", err)
	}
	emptyTitle := strings.Replace(validMiniappJSON, `"title": "Animation Studio"`, `"title": "   "`, 1)
	if _, err := ParsePluginManifest([]byte(emptyTitle)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error for blank title, got %v", err)
	}

	// Invalid companion_chat mode must fail.
	badChat := strings.Replace(validMiniappJSON, `"companion_chat": "open"`, `"companion_chat": "floating"`, 1)
	if _, err := ParsePluginManifest([]byte(badChat)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error for invalid companion_chat, got %v", err)
	}

	// Traversal and .git in state_dirs / media_dirs must fail.
	for _, badDir := range []string{"..", "../outside", "assets/../secret", ".git", ".git/hooks", "sub/.git", ".GIT", "/abs", "C:evil", `a\b`} {
		if ValidMiniappWorkspaceDir(badDir) {
			t.Fatalf("expected ValidMiniappWorkspaceDir(%q) == false", badDir)
		}
		badMedia := strings.Replace(validMiniappJSON, `"assets/clips"`, `"`+strings.ReplaceAll(badDir, `\`, `\\`)+`"`, 1)
		if _, err := ParsePluginManifest([]byte(badMedia)); !errors.Is(err, ErrInvalidPluginManifest) {
			t.Fatalf("expected error for bad media_dirs %q, got %v", badDir, err)
		}
		badState := strings.Replace(validMiniappJSON, `"icon": "film",`, `"icon": "film", "state_dirs": ["`+strings.ReplaceAll(badDir, `\`, `\\`)+`"],`, 1)
		if _, err := ParsePluginManifest([]byte(badState)); !errors.Is(err, ErrInvalidPluginManifest) {
			t.Fatalf("expected error for bad state_dirs %q, got %v", badDir, err)
		}
	}

	// Control characters or unbounded IDs in requires must fail.
	ctrlReq := strings.Replace(validMiniappJSON, `"ffmpeg"`, `"ff\nmpeg"`, 1)
	if _, err := ParsePluginManifest([]byte(ctrlReq)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error for control char in requires.tools, got %v", err)
	}
	overlongReq := strings.Replace(validMiniappJSON, `"media-mcp"`, `"`+strings.Repeat("m", 129)+`"`, 1)
	if _, err := ParsePluginManifest([]byte(overlongReq)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error for >128 byte requires.mcp id, got %v", err)
	}
	dupReq := strings.Replace(validMiniappJSON, `["ffmpeg", "ffprobe"]`, `["ffmpeg", "ffmpeg"]`, 1)
	if _, err := ParsePluginManifest([]byte(dupReq)); !errors.Is(err, ErrInvalidPluginManifest) {
		t.Fatalf("expected error for duplicate requires.tools, got %v", err)
	}
	// Reserved "mcp", double underscores "__", and delimiters in requires.mcp / requires.connectors must fail.
	for _, badMCP := range []string{"mcp", "MCP", "foo__bar", "srv:1", "srv.1", "srv/1", "srv 1"} {
		bad := strings.Replace(validMiniappJSON, `"media-mcp"`, `"`+badMCP+`"`, 1)
		if _, err := ParsePluginManifest([]byte(bad)); !errors.Is(err, ErrInvalidPluginManifest) {
			t.Fatalf("expected error for invalid requires.mcp %q, got %v", badMCP, err)
		}
	}
	for _, badConn := range []string{"conn:1", "conn.1", "conn/1", "conn 1"} {
		bad := strings.Replace(validMiniappJSON, `"feishu-prod"`, `"`+badConn+`"`, 1)
		if _, err := ParsePluginManifest([]byte(bad)); !errors.Is(err, ErrInvalidPluginManifest) {
			t.Fatalf("expected error for invalid requires.connectors %q, got %v", badConn, err)
		}
	}

	// ManifestPrivilegesAdded detects expanded state_dirs, media_dirs, entry, and requires.
	next := m
	nextMini := *m.Miniapp
	nextMini.Entry = "ui/app.js"
	nextMini.StateDirs = []string{".alva/apps/anim-studio", "project-data"}
	nextMini.MediaDirs = []string{"assets/clips", "renders", "audio"}
	next.Miniapp = &nextMini
	next.Requires = &PluginRequiresSpec{
		MCP:        []string{"media-mcp", "render-farm"},
		Connectors: []string{"feishu-prod", "tg-alerts"},
		Tools:      []string{"ffmpeg", "ffprobe", "imagemagick"},
	}
	diff := ManifestPrivilegesAdded(m, next)
	want := []string{
		"miniapp:entry:ui/app.js",
		"miniapp:media_dir:audio",
		"miniapp:state_dir:project-data",
		"requires:connector:tg-alerts",
		"requires:mcp:render-farm",
		"requires:tool:imagemagick",
	}
	if len(diff) != len(want) {
		t.Fatalf("ManifestPrivilegesAdded len mismatch:\ngot:  %v\nwant: %v", diff, want)
	}
	for i := range want {
		if diff[i] != want[i] {
			t.Fatalf("ManifestPrivilegesAdded[%d] = %q, want %q (all=%v)", i, diff[i], want[i], diff)
		}
	}
}
