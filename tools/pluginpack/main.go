// Command pluginpack builds verifiable Hub v1 plugin bundles (directory, .tar.gz, or .zip)
// from a normalized alva-plugin.json template, SKILL.md, and compiled binary.
// Pure Go stdlib only so tools/ never depends upward on apps/.
package main

import (
	"archive/tar"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"sort"
	"strconv"
	"strings"
)

type packConfig struct {
	ManifestPath string
	SkillPath    string
	BinaryPath   string
	GOOS         string
	GOARCH       string
	Version      string
	Renderer     string
	OutPath      string
}

type pluginBinaryTarget struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

type pluginSkillSpec struct {
	Path string `json:"path"`
}

type pluginMCPSpec struct {
	Name            string   `json:"name"`
	Transport       string   `json:"transport"`
	Command         string   `json:"command,omitempty"`
	UsePluginBinary bool     `json:"use_plugin_binary,omitempty"`
	Args            []string `json:"args,omitempty"`
}

type pluginRightPanelSpec struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Icon       string   `json:"icon,omitempty"`
	Renderer   string   `json:"renderer"`
	DriverArgs []string `json:"driver_args,omitempty"`
}

type pluginEffects struct {
	WorkspacePaths []string `json:"workspace_paths,omitempty"`
	Network        bool     `json:"network,omitempty"`
	NativeProcess  bool     `json:"native_process,omitempty"`
}

type pluginManifest struct {
	SchemaVersion       int                           `json:"schema_version"`
	ID                  string                        `json:"id"`
	Name                string                        `json:"name"`
	Version             string                        `json:"version"`
	MinAlvaVersion      string                        `json:"min_alva_version"`
	Description         string                        `json:"description,omitempty"`
	Capabilities        []string                      `json:"capabilities,omitempty"`
	OwnedWorkspacePaths []string                      `json:"owned_workspace_paths,omitempty"`
	Targets             map[string]pluginBinaryTarget `json:"targets,omitempty"`
	Files               map[string]string             `json:"files,omitempty"`
	Skill               *pluginSkillSpec              `json:"skill,omitempty"`
	MCP                 *pluginMCPSpec                `json:"mcp,omitempty"`
	RightPanel          *pluginRightPanelSpec         `json:"right_panel,omitempty"`
	Effects             pluginEffects                 `json:"effects,omitempty"`
}

type bundleFile struct {
	Rel  string
	Data []byte
	Mode fs.FileMode
}

var pluginIDRe = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)

func main() {
	var cfg packConfig
	flag.StringVar(&cfg.ManifestPath, "manifest", "", "path to source alva-plugin.json")
	flag.StringVar(&cfg.SkillPath, "skill", "", "path to SKILL.md (defaults to skill.path relative to manifest)")
	flag.StringVar(&cfg.BinaryPath, "bin", "", "path to compiled plugin binary")
	flag.StringVar(&cfg.GOOS, "os", runtime.GOOS, "target GOOS")
	flag.StringVar(&cfg.GOARCH, "arch", runtime.GOARCH, "target GOARCH")
	flag.StringVar(&cfg.Version, "version", "", "optional SemVer override (e.g. 1.1.0)")
	flag.StringVar(&cfg.Renderer, "renderer", "", "optional right_panel.renderer override")
	flag.StringVar(&cfg.OutPath, "out", "", "output directory, .tar.gz, or .zip path")
	flag.Parse()

	if err := runPack(cfg); err != nil {
		fmt.Fprintf(os.Stderr, "pluginpack: %v\n", err)
		os.Exit(1)
	}
}

func parseManifest(raw []byte) (pluginManifest, error) {
	if len(raw) == 0 || len(raw) > 64<<10 {
		return pluginManifest{}, errors.New("manifest size out of bounds")
	}
	var m pluginManifest
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return pluginManifest{}, fmt.Errorf("decode manifest: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return pluginManifest{}, errors.New("trailing data after manifest JSON")
	}
	if m.SchemaVersion != 1 {
		return pluginManifest{}, fmt.Errorf("unsupported schema_version %d", m.SchemaVersion)
	}
	if !pluginIDRe.MatchString(m.ID) {
		return pluginManifest{}, fmt.Errorf("invalid plugin id %q", m.ID)
	}
	if strings.TrimSpace(m.Name) == "" {
		return pluginManifest{}, errors.New("manifest name required")
	}
	if err := validateSemVer(m.Version); err != nil {
		return pluginManifest{}, err
	}
	if err := validateSemVer(m.MinAlvaVersion); err != nil {
		return pluginManifest{}, err
	}
	if m.Skill != nil {
		if err := validatePluginRelPath(m.Skill.Path); err != nil {
			return pluginManifest{}, fmt.Errorf("invalid skill.path: %w", err)
		}
	}
	return m, nil
}

func validatePluginRelPath(raw string) error {
	if raw == "" || strings.ContainsRune(raw, 0) || strings.ContainsRune(raw, '\\') {
		return fmt.Errorf("invalid relative path %q", raw)
	}
	if strings.HasPrefix(raw, "/") || filepath.IsAbs(raw) {
		return fmt.Errorf("absolute path forbidden: %q", raw)
	}
	// Reject Windows drive prefixes (e.g. C:foo) on all platforms.
	if len(raw) >= 2 && raw[1] == ':' && ((raw[0] >= 'a' && raw[0] <= 'z') || (raw[0] >= 'A' && raw[0] <= 'Z')) {
		return fmt.Errorf("drive prefix forbidden: %q", raw)
	}
	cleaned := path.Clean(raw)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || strings.Contains("/"+raw+"/", "/../") {
		return fmt.Errorf("path traversal forbidden: %q", raw)
	}
	return nil
}

func readFileConfined(baseDir, rel string) ([]byte, error) {
	if err := validatePluginRelPath(rel); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(baseDir)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	info, err := root.Lstat(rel)
	if err != nil {
		return nil, err
	}
	if info.Mode()&os.ModeSymlink != 0 || !info.Mode().IsRegular() {
		return nil, fmt.Errorf("path must be a regular non-symlink file: %q", rel)
	}
	f, err := root.Open(rel)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(io.LimitReader(f, (32<<20)+1))
}

func validateSemVer(raw string) error {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return fmt.Errorf("invalid semver %q", raw)
	}
	for _, p := range parts {
		if p == "" || (len(p) > 1 && p[0] == '0') {
			return fmt.Errorf("invalid semver %q", raw)
		}
		if n, err := strconv.Atoi(p); err != nil || n < 0 {
			return fmt.Errorf("invalid semver %q", raw)
		}
	}
	return nil
}

func runPack(cfg packConfig) error {
	if strings.TrimSpace(cfg.ManifestPath) == "" {
		return errors.New("--manifest is required")
	}
	if strings.TrimSpace(cfg.BinaryPath) == "" {
		return errors.New("--bin is required")
	}
	if strings.TrimSpace(cfg.OutPath) == "" {
		return errors.New("--out is required")
	}
	if cfg.GOOS == "" {
		cfg.GOOS = runtime.GOOS
	}
	if cfg.GOARCH == "" {
		cfg.GOARCH = runtime.GOARCH
	}

	rawManifest, err := os.ReadFile(cfg.ManifestPath)
	if err != nil {
		return fmt.Errorf("read manifest: %w", err)
	}
	manifest, err := parseManifest(rawManifest)
	if err != nil {
		return err
	}
	if cfg.Version != "" {
		if err := validateSemVer(cfg.Version); err != nil {
			return err
		}
		manifest.Version = cfg.Version
	}
	if cfg.Renderer != "" && manifest.RightPanel != nil {
		manifest.RightPanel.Renderer = cfg.Renderer
	}

	binBytes, err := os.ReadFile(cfg.BinaryPath)
	if err != nil {
		return fmt.Errorf("read binary: %w", err)
	}
	binName := filepath.Base(cfg.BinaryPath)
	if binName == "" || binName == "." || binName == ".." {
		return errors.New("invalid binary filename")
	}
	platformKey := cfg.GOOS + "-" + cfg.GOARCH
	binRel := "bin/" + platformKey + "/" + binName
	binSHA := sha256Hex(binBytes)

	manifest.Targets = map[string]pluginBinaryTarget{
		platformKey: {Path: binRel, SHA256: binSHA},
	}
	manifest.Files = map[string]string{
		binRel: binSHA,
	}

	files := []bundleFile{
		{Rel: binRel, Data: binBytes, Mode: 0o755},
	}

	skillSrc := cfg.SkillPath
	skillRel := "SKILL.md"
	var skillBytes []byte
	if manifest.Skill != nil {
		if err := validatePluginRelPath(manifest.Skill.Path); err != nil {
			return fmt.Errorf("invalid skill.path: %w", err)
		}
		skillRel = path.Clean(manifest.Skill.Path)
		if skillSrc == "" {
			var rErr error
			skillBytes, rErr = readFileConfined(filepath.Dir(cfg.ManifestPath), skillRel)
			if rErr != nil {
				return fmt.Errorf("read skill: %w", rErr)
			}
		}
	}
	if skillSrc != "" {
		var rErr error
		skillBytes, rErr = os.ReadFile(skillSrc)
		if rErr != nil {
			return fmt.Errorf("read skill: %w", rErr)
		}
	}
	if len(skillBytes) > 0 || manifest.Skill != nil || skillSrc != "" {
		manifest.Skill = &pluginSkillSpec{Path: skillRel}
		manifest.Files[skillRel] = sha256Hex(skillBytes)
		files = append(files, bundleFile{Rel: skillRel, Data: skillBytes, Mode: 0o644})
	}

	manifestBytes, err := json.MarshalIndent(manifest, "", "  ")
	if err != nil {
		return err
	}
	manifestBytes = append(manifestBytes, '\n')
	if _, err := parseManifest(manifestBytes); err != nil {
		return err
	}
	files = append(files, bundleFile{Rel: "alva-plugin.json", Data: manifestBytes, Mode: 0o644})
	sort.Slice(files, func(i, j int) bool { return files[i].Rel < files[j].Rel })

	lowerOut := strings.ToLower(cfg.OutPath)
	switch {
	case strings.HasSuffix(lowerOut, ".tar.gz") || strings.HasSuffix(lowerOut, ".tgz"):
		return writeTarGz(cfg.OutPath, files)
	case strings.HasSuffix(lowerOut, ".zip"):
		return writeZip(cfg.OutPath, files)
	default:
		return writeDir(cfg.OutPath, files)
	}
}

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func writeDir(outDir string, files []bundleFile) error {
	if err := os.MkdirAll(outDir, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(outDir)
	if err != nil {
		return err
	}
	defer root.Close()
	for _, f := range files {
		if err := validatePluginRelPath(f.Rel); err != nil {
			return err
		}
		dir := path.Dir(f.Rel)
		if dir != "." {
			if err := root.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		out, err := root.OpenFile(f.Rel, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, f.Mode)
		if err != nil {
			return err
		}
		if _, err := out.Write(f.Data); err != nil {
			_ = out.Close()
			return err
		}
		if err := out.Close(); err != nil {
			return err
		}
	}
	return nil
}

func writeTarGz(outPath string, files []bundleFile) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	for _, item := range files {
		hdr := &tar.Header{
			Name:     item.Rel,
			Mode:     int64(item.Mode),
			Size:     int64(len(item.Data)),
			Typeflag: tar.TypeReg,
		}
		if err := tw.WriteHeader(hdr); err != nil {
			tw.Close()
			gz.Close()
			f.Close()
			return err
		}
		if _, err := tw.Write(item.Data); err != nil {
			tw.Close()
			gz.Close()
			f.Close()
			return err
		}
	}
	if err := tw.Close(); err != nil {
		gz.Close()
		f.Close()
		return err
	}
	if err := gz.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}

func writeZip(outPath string, files []bundleFile) error {
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return err
	}
	f, err := os.Create(outPath)
	if err != nil {
		return err
	}
	zw := zip.NewWriter(f)
	for _, item := range files {
		hdr := &zip.FileHeader{Name: item.Rel, Method: zip.Deflate}
		hdr.SetMode(item.Mode)
		w, err := zw.CreateHeader(hdr)
		if err != nil {
			zw.Close()
			f.Close()
			return err
		}
		if _, err := w.Write(item.Data); err != nil {
			zw.Close()
			f.Close()
			return err
		}
	}
	if err := zw.Close(); err != nil {
		f.Close()
		return err
	}
	return f.Close()
}
