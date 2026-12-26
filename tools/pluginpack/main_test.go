package main

import (
	"archive/tar"
	"archive/zip"
	"compress/gzip"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func TestRepoNormalizedPluginManifestsParse(t *testing.T) {
	for _, plugin := range []string{"artideck", "ailoom", "smallpen"} {
		p := filepath.Join("..", "..", "plugins", plugin, "alva-plugin.json")
		data, err := os.ReadFile(p)
		if err != nil {
			t.Fatalf("read %s: %v", p, err)
		}
		m, err := parseManifest(data)
		if err != nil {
			t.Fatalf("parseManifest(%s): %v", p, err)
		}
		if m.ID != plugin || m.SchemaVersion != 1 || m.RightPanel == nil || m.MCP == nil || m.Skill == nil {
			t.Fatalf("unexpected manifest for %s: %+v", plugin, m)
		}
	}
}

func TestPluginPackDirTarGzAndZip(t *testing.T) {
	fakeBin := filepath.Join(t.TempDir(), "alva-deck")
	binBytes := []byte("#!/bin/sh\necho '{\"schema\":\"alva.panel.v1\",\"title\":\"Packed\"}'\n")
	if err := os.WriteFile(fakeBin, binBytes, 0o755); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join("..", "..", "plugins", "artideck", "alva-plugin.json")
	platform := runtime.GOOS + "-" + runtime.GOARCH
	wantBinRel := "bin/" + platform + "/alva-deck"
	wantBinSHA := sha256Hex(binBytes)

	// 1. Directory output.
	outDir := filepath.Join(t.TempDir(), "artideck-1.0.0")
	if err := runPack(packConfig{
		ManifestPath: manifestPath,
		BinaryPath:   fakeBin,
		Version:      "1.0.0",
		OutPath:      outDir,
	}); err != nil {
		t.Fatalf("runPack dir: %v", err)
	}
	raw, err := os.ReadFile(filepath.Join(outDir, "alva-plugin.json"))
	if err != nil {
		t.Fatal(err)
	}
	m, err := parseManifest(raw)
	if err != nil {
		t.Fatal(err)
	}
	if m.Targets[platform].Path != wantBinRel || m.Targets[platform].SHA256 != wantBinSHA {
		t.Fatalf("unexpected target in packed dir: %+v", m.Targets)
	}
	if m.Files["SKILL.md"] == "" || m.Files[wantBinRel] != wantBinSHA {
		t.Fatalf("unexpected files map in packed dir: %+v", m.Files)
	}

	// 2. .tar.gz output.
	outTar := filepath.Join(t.TempDir(), "artideck-1.1.0.tar.gz")
	if err := runPack(packConfig{
		ManifestPath: manifestPath,
		BinaryPath:   fakeBin,
		Version:      "1.1.0",
		OutPath:      outTar,
	}); err != nil {
		t.Fatalf("runPack tar.gz: %v", err)
	}
	f, err := os.Open(outTar)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	defer gz.Close()
	tr := tar.NewReader(gz)
	tarEntries := map[string]bool{}
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		tarEntries[hdr.Name] = true
	}
	for _, want := range []string{"alva-plugin.json", "SKILL.md", wantBinRel} {
		if !tarEntries[want] {
			t.Fatalf("missing %s in tar.gz: %+v", want, tarEntries)
		}
	}

	// 3. .zip output.
	outZip := filepath.Join(t.TempDir(), "artideck-1.2.0.zip")
	if err := runPack(packConfig{
		ManifestPath: manifestPath,
		BinaryPath:   fakeBin,
		Version:      "1.2.0",
		OutPath:      outZip,
	}); err != nil {
		t.Fatalf("runPack zip: %v", err)
	}
	zr, err := zip.OpenReader(outZip)
	if err != nil {
		t.Fatal(err)
	}
	defer zr.Close()
	zipEntries := map[string]bool{}
	for _, zf := range zr.File {
		zipEntries[zf.Name] = true
	}
	for _, want := range []string{"alva-plugin.json", "SKILL.md", wantBinRel} {
		if !zipEntries[want] {
			t.Fatalf("missing %s in zip: %+v", want, zipEntries)
		}
	}
}

func TestPluginPackRejectsSkillPathTraversalAndSymlink(t *testing.T) {
	dir := t.TempDir()
	outside := t.TempDir()
	secret := filepath.Join(outside, "secret.md")
	if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
		t.Fatal(err)
	}
	fakeBin := filepath.Join(dir, "bin")
	if err := os.WriteFile(fakeBin, []byte("bin"), 0o755); err != nil {
		t.Fatal(err)
	}

	for _, badSkill := range []string{"../secret.md", "/etc/passwd", `C:\evil.md`, `foo\bar.md`} {
		manifest := `{"schema_version":1,"id":"testplug","name":"Test","version":"1.0.0","min_alva_version":"0.1.0","skill":{"path":"` + strings.ReplaceAll(badSkill, `\`, `\\`) + `"}}`
		if _, err := parseManifest([]byte(manifest)); err == nil {
			t.Fatalf("parseManifest accepted unsafe skill.path %q", badSkill)
		}
	}

	// Symlinked SKILL.md inside manifest dir must be rejected.
	manifestDir := filepath.Join(dir, "pkg")
	if err := os.MkdirAll(manifestDir, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(secret, filepath.Join(manifestDir, "SKILL.md")); err != nil {
		t.Fatal(err)
	}
	manifestPath := filepath.Join(manifestDir, "alva-plugin.json")
	if err := os.WriteFile(manifestPath, []byte(`{"schema_version":1,"id":"testplug","name":"Test","version":"1.0.0","min_alva_version":"0.1.0","skill":{"path":"SKILL.md"}}`), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := runPack(packConfig{
		ManifestPath: manifestPath,
		BinaryPath:   fakeBin,
		OutPath:      filepath.Join(dir, "out"),
	}); err == nil {
		t.Fatal("expected runPack to reject symlinked SKILL.md")
	}
}
