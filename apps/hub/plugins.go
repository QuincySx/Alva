package hub

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	PluginManifestSchemaVersion   = 1
	DeclarativePanelSchemaVersion = "alva.panel.v1"
	DefaultAlvaVersion            = "0.1.0"
	MaxPluginManifestBytes        = 64 << 10
)

var (
	ErrPluginNotFound         = errors.New("plugin not found")
	ErrPluginConflict         = errors.New("plugin state changed; reload before updating")
	ErrInvalidPluginManifest  = errors.New("invalid plugin manifest")
	ErrPluginNotEnabled       = errors.New("plugin is not enabled")
	ErrPluginApprovalRequired = errors.New("plugin execution requires explicit approval")
	ErrPluginStagingExpired   = errors.New("plugin staging token is missing or expired")
	ErrPluginDigestMismatch   = errors.New("plugin integrity digest mismatch")
)

var (
	pluginIDPattern    = regexp.MustCompile(`^[a-z0-9][a-z0-9_-]{1,47}$`)
	targetKeyRe        = regexp.MustCompile(`^[a-z0-9]+-[a-z0-9]+$`)
	requiresServerIDRe = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
)

var allowedPluginCapabilities = map[string]bool{
	"workspace:read":        true,
	"workspace:write_owned": true,
	"mcp:stdio":             true,
	"panel:right":           true,
	"stage:miniapp":         true,
	"skill":                 true,
	"network":               true,
}

var allowedMiniappCompanionChats = map[string]bool{
	"":          true,
	"open":      true,
	"collapsed": true,
	"hidden":    true,
}

var allowedPanelRenderers = map[string]bool{
	"artideck.v1":    true,
	"smallpen.v1":    true,
	"ailoom.v1":      true,
	"declarative.v1": true,
	"html.v1":        true,
}

// SemVer is a strict MAJOR.MINOR.PATCH version.
type SemVer struct {
	Major int
	Minor int
	Patch int
}

// ParseSemVer parses a strict MAJOR.MINOR.PATCH version without leading zeros.
func ParseSemVer(raw string) (SemVer, error) {
	parts := strings.Split(raw, ".")
	if len(parts) != 3 {
		return SemVer{}, fmt.Errorf("%w: invalid semver %q", ErrInvalidPluginManifest, raw)
	}
	var nums [3]int
	for i, part := range parts {
		if part == "" || (len(part) > 1 && part[0] == '0') {
			return SemVer{}, fmt.Errorf("%w: invalid semver %q", ErrInvalidPluginManifest, raw)
		}
		for j := 0; j < len(part); j++ {
			if part[j] < '0' || part[j] > '9' {
				return SemVer{}, fmt.Errorf("%w: invalid semver %q", ErrInvalidPluginManifest, raw)
			}
		}
		n, err := strconv.Atoi(part)
		if err != nil || n < 0 || n > 999999 {
			return SemVer{}, fmt.Errorf("%w: invalid semver %q", ErrInvalidPluginManifest, raw)
		}
		nums[i] = n
	}
	return SemVer{Major: nums[0], Minor: nums[1], Patch: nums[2]}, nil
}

// CompareSemVer compares a and b, returning -1, 0, or 1.
func CompareSemVer(a, b SemVer) int {
	if a.Major != b.Major {
		if a.Major < b.Major {
			return -1
		}
		return 1
	}
	if a.Minor != b.Minor {
		if a.Minor < b.Minor {
			return -1
		}
		return 1
	}
	if a.Patch != b.Patch {
		if a.Patch < b.Patch {
			return -1
		}
		return 1
	}
	return 0
}

// ValidPluginID reports whether id matches the Hub plugin identifier contract.
func ValidPluginID(id string) bool {
	return pluginIDPattern.MatchString(id)
}

// ValidSHA256 reports whether digest is a 64-character lowercase hex SHA-256 string.
func ValidSHA256(digest string) bool {
	if len(digest) != 64 {
		return false
	}
	for i := 0; i < len(digest); i++ {
		c := digest[i]
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

// ValidPluginRelPath reports whether rel is a clean, normalized relative path inside a bundle.
func ValidPluginRelPath(rel string) bool {
	if rel == "" || strings.HasPrefix(rel, "/") || strings.Contains(rel, "\\") || strings.ContainsRune(rel, 0) {
		return false
	}
	// Reject Windows drive/volume prefixes (e.g. C:foo, C:/foo) on all platforms.
	if len(rel) >= 2 && rel[1] == ':' && ((rel[0] >= 'a' && rel[0] <= 'z') || (rel[0] >= 'A' && rel[0] <= 'Z')) {
		return false
	}
	cleaned := path.Clean(rel)
	if cleaned == "." || cleaned == ".." || strings.HasPrefix(cleaned, "../") || cleaned != rel {
		return false
	}
	return true
}

// ValidMiniappWorkspaceDir reports whether rel is a clean workspace-relative
// directory path allowed for miniapp state_dirs or media_dirs (rejecting
// traversal, control characters, and any .git path segment).
func ValidMiniappWorkspaceDir(rel string) bool {
	if !ValidPluginRelPath(rel) || hasControlChars(rel) {
		return false
	}
	for _, seg := range strings.Split(rel, "/") {
		if seg == "" || seg == "." || seg == ".." || strings.EqualFold(seg, ".git") {
			return false
		}
	}
	return true
}

func hasControlChars(s string) bool {
	for _, r := range s {
		if r < 0x20 || r == 0x7f {
			return true
		}
	}
	return false
}

func validRequiresID(id string) bool {
	if len(id) == 0 || len(id) > 128 || strings.TrimSpace(id) != id {
		return false
	}
	return !hasControlChars(id)
}

func validRequiresServerID(id string) bool {
	return requiresServerIDRe.MatchString(id)
}

func validRequiresMCPID(id string) bool {
	if !validRequiresServerID(id) {
		return false
	}
	if strings.EqualFold(id, "mcp") || strings.Contains(id, "__") {
		return false
	}
	return true
}

// PluginBinaryTarget identifies one OS/ARCH native helper binary inside a plugin bundle.
type PluginBinaryTarget struct {
	Path   string `json:"path"`
	SHA256 string `json:"sha256"`
}

// PluginSkillSpec identifies the bundled SKILL.md document.
type PluginSkillSpec struct {
	Path string `json:"path"`
}

// PluginMCPSpec declares a stdio MCP server exposed by the plugin.
type PluginMCPSpec struct {
	Name            string   `json:"name"`
	Transport       string   `json:"transport"`
	Command         string   `json:"command,omitempty"`
	UsePluginBinary bool     `json:"use_plugin_binary,omitempty"`
	Args            []string `json:"args,omitempty"`
}

// PluginRightPanelSpec declares the right-panel contribution of a plugin.
type PluginRightPanelSpec struct {
	ID         string   `json:"id"`
	Kind       string   `json:"kind"`
	Title      string   `json:"title"`
	Icon       string   `json:"icon,omitempty"`
	Renderer   string   `json:"renderer"`
	DriverArgs []string `json:"driver_args,omitempty"`
}

// PluginMiniappSpec declares a managed L2 main-stage miniapp inside an installed plugin bundle.
type PluginMiniappSpec struct {
	Entry         string   `json:"entry"`
	Title         string   `json:"title"`
	Icon          string   `json:"icon,omitempty"`
	StateDirs     []string `json:"state_dirs,omitempty"`
	MediaDirs     []string `json:"media_dirs,omitempty"`
	CompanionChat string   `json:"companion_chat,omitempty"`
}

// PluginRequiresSpec declares global MCP servers, IM connectors, and tools
// that a plugin/miniapp is permitted to invoke after explicit user consent.
type PluginRequiresSpec struct {
	MCP        []string `json:"mcp,omitempty"`
	Connectors []string `json:"connectors,omitempty"`
	Tools      []string `json:"tools,omitempty"`
}

// PluginEffects declares the host/workspace effects of a plugin for user consent.
type PluginEffects struct {
	WorkspacePaths []string `json:"workspace_paths,omitempty"`
	Network        bool     `json:"network,omitempty"`
	NativeProcess  bool     `json:"native_process,omitempty"`
}

// PluginManifest is the schema_version=1 Hub product plugin package manifest (alva-plugin.json).
type PluginManifest struct {
	SchemaVersion       int                           `json:"schema_version"`
	ID                  string                        `json:"id"`
	Name                string                        `json:"name"`
	Version             string                        `json:"version"`
	MinAlvaVersion      string                        `json:"min_alva_version"`
	Description         string                        `json:"description,omitempty"`
	Capabilities        []string                      `json:"capabilities,omitempty"`
	OwnedWorkspacePaths []string                      `json:"owned_workspace_paths,omitempty"`
	Targets             map[string]PluginBinaryTarget `json:"targets,omitempty"`
	Files               map[string]string             `json:"files,omitempty"`
	Skill               *PluginSkillSpec              `json:"skill,omitempty"`
	MCP                 *PluginMCPSpec                `json:"mcp,omitempty"`
	RightPanel          *PluginRightPanelSpec         `json:"right_panel,omitempty"`
	Miniapp             *PluginMiniappSpec            `json:"miniapp,omitempty"`
	Requires            *PluginRequiresSpec           `json:"requires,omitempty"`
	Effects             PluginEffects                 `json:"effects,omitempty"`
}

// EffectiveMiniappStateDirs returns the workspace-relative state directories
// owned by the miniapp, defaulting to [".alva/apps/<id>"] when state_dirs is omitted.
func (m PluginManifest) EffectiveMiniappStateDirs() []string {
	if m.Miniapp == nil {
		return nil
	}
	if len(m.Miniapp.StateDirs) > 0 {
		out := make([]string, len(m.Miniapp.StateDirs))
		copy(out, m.Miniapp.StateDirs)
		return out
	}
	if !ValidPluginID(m.ID) {
		return nil
	}
	return []string{".alva/apps/" + m.ID}
}

// EffectiveMiniappMediaDirs returns the optional read-only workspace-relative
// media directories declared by the miniapp.
func (m PluginManifest) EffectiveMiniappMediaDirs() []string {
	if m.Miniapp == nil || len(m.Miniapp.MediaDirs) == 0 {
		return nil
	}
	out := make([]string, len(m.Miniapp.MediaDirs))
	copy(out, m.Miniapp.MediaDirs)
	return out
}

// TargetFor returns the declared native binary target for goos-goarch.
func (m PluginManifest) TargetFor(goos, goarch string) (PluginBinaryTarget, bool) {
	if len(m.Targets) == 0 {
		return PluginBinaryTarget{}, false
	}
	target, ok := m.Targets[goos+"-"+goarch]
	return target, ok
}

// ParsePluginManifest decodes and strictly validates an alva-plugin.json document.
func ParsePluginManifest(data []byte) (PluginManifest, error) {
	if len(data) == 0 || len(data) > MaxPluginManifestBytes {
		return PluginManifest{}, fmt.Errorf("%w: manifest size out of bounds", ErrInvalidPluginManifest)
	}
	var m PluginManifest
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&m); err != nil {
		return PluginManifest{}, fmt.Errorf("%w: %v", ErrInvalidPluginManifest, err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return PluginManifest{}, fmt.Errorf("%w: trailing content after manifest JSON", ErrInvalidPluginManifest)
	}
	if err := m.Validate(); err != nil {
		return PluginManifest{}, err
	}
	return m, nil
}

// Validate checks manifest fields, identifiers, semver, capabilities, paths, and digests.
func (m PluginManifest) Validate() error {
	if m.SchemaVersion != PluginManifestSchemaVersion {
		return fmt.Errorf("%w: unsupported schema_version %d", ErrInvalidPluginManifest, m.SchemaVersion)
	}
	if !ValidPluginID(m.ID) {
		return fmt.Errorf("%w: invalid id %q", ErrInvalidPluginManifest, m.ID)
	}
	if strings.TrimSpace(m.Name) == "" || len(m.Name) > 80 {
		return fmt.Errorf("%w: name must be 1..80 bytes", ErrInvalidPluginManifest)
	}
	if _, err := ParseSemVer(m.Version); err != nil {
		return err
	}
	if _, err := ParseSemVer(m.MinAlvaVersion); err != nil {
		return err
	}
	seenCap := make(map[string]bool, len(m.Capabilities))
	for _, capName := range m.Capabilities {
		if !allowedPluginCapabilities[capName] || seenCap[capName] {
			return fmt.Errorf("%w: invalid or duplicate capability %q", ErrInvalidPluginManifest, capName)
		}
		seenCap[capName] = true
	}
	for _, owned := range m.OwnedWorkspacePaths {
		if !ValidPluginRelPath(owned) {
			return fmt.Errorf("%w: invalid owned_workspace_paths entry %q", ErrInvalidPluginManifest, owned)
		}
	}
	for _, eff := range m.Effects.WorkspacePaths {
		if eff == "" || strings.HasPrefix(eff, "/") || strings.Contains(eff, "..") || strings.Contains(eff, "\\") {
			return fmt.Errorf("%w: invalid effects.workspace_paths entry %q", ErrInvalidPluginManifest, eff)
		}
	}
	for key, target := range m.Targets {
		if !targetKeyRe.MatchString(key) {
			return fmt.Errorf("%w: invalid target platform %q", ErrInvalidPluginManifest, key)
		}
		if !ValidPluginRelPath(target.Path) || !ValidSHA256(target.SHA256) {
			return fmt.Errorf("%w: invalid target %q", ErrInvalidPluginManifest, key)
		}
	}
	for rel, digest := range m.Files {
		if !ValidPluginRelPath(rel) || !ValidSHA256(digest) {
			return fmt.Errorf("%w: invalid files entry %q", ErrInvalidPluginManifest, rel)
		}
	}
	if m.Skill != nil && !ValidPluginRelPath(m.Skill.Path) {
		return fmt.Errorf("%w: invalid skill.path %q", ErrInvalidPluginManifest, m.Skill.Path)
	}
	if m.MCP != nil {
		if strings.TrimSpace(m.MCP.Name) == "" {
			return fmt.Errorf("%w: mcp.name required", ErrInvalidPluginManifest)
		}
		if m.MCP.Transport != "stdio" {
			return fmt.Errorf("%w: unsupported mcp.transport %q", ErrInvalidPluginManifest, m.MCP.Transport)
		}
		if !m.MCP.UsePluginBinary && strings.TrimSpace(m.MCP.Command) == "" {
			return fmt.Errorf("%w: mcp requires use_plugin_binary or command", ErrInvalidPluginManifest)
		}
	}
	if m.RightPanel != nil {
		if !ValidUIPluginID(m.RightPanel.ID) || !strings.HasPrefix(m.RightPanel.ID, "right.") {
			return fmt.Errorf("%w: invalid right_panel.id %q", ErrInvalidPluginManifest, m.RightPanel.ID)
		}
		if !ValidWorkspacePluginKind(m.RightPanel.Kind) {
			return fmt.Errorf("%w: invalid right_panel.kind %q", ErrInvalidPluginManifest, m.RightPanel.Kind)
		}
		if strings.TrimSpace(m.RightPanel.Title) == "" {
			return fmt.Errorf("%w: right_panel.title required", ErrInvalidPluginManifest)
		}
		if !allowedPanelRenderers[m.RightPanel.Renderer] {
			return fmt.Errorf("%w: unsupported right_panel.renderer %q", ErrInvalidPluginManifest, m.RightPanel.Renderer)
		}
	}
	if m.Miniapp != nil {
		if !seenCap["stage:miniapp"] {
			return fmt.Errorf("%w: miniapp requires capability \"stage:miniapp\"", ErrInvalidPluginManifest)
		}
		if !ValidPluginRelPath(m.Miniapp.Entry) {
			return fmt.Errorf("%w: invalid miniapp.entry %q", ErrInvalidPluginManifest, m.Miniapp.Entry)
		}
		if _, ok := m.Files[m.Miniapp.Entry]; !ok {
			return fmt.Errorf("%w: miniapp.entry %q must be declared in files", ErrInvalidPluginManifest, m.Miniapp.Entry)
		}
		if strings.TrimSpace(m.Miniapp.Title) == "" || utf8.RuneCountInString(m.Miniapp.Title) > 60 || hasControlChars(m.Miniapp.Title) {
			return fmt.Errorf("%w: miniapp.title must be 1..60 non-control characters", ErrInvalidPluginManifest)
		}
		if m.Miniapp.Icon != "" && (len(m.Miniapp.Icon) > 64 || hasControlChars(m.Miniapp.Icon)) {
			return fmt.Errorf("%w: invalid miniapp.icon", ErrInvalidPluginManifest)
		}
		if !allowedMiniappCompanionChats[m.Miniapp.CompanionChat] {
			return fmt.Errorf("%w: unsupported miniapp.companion_chat %q", ErrInvalidPluginManifest, m.Miniapp.CompanionChat)
		}
		if len(m.Miniapp.StateDirs) > 32 {
			return fmt.Errorf("%w: miniapp.state_dirs exceeds 32 entries", ErrInvalidPluginManifest)
		}
		seenState := make(map[string]bool, len(m.Miniapp.StateDirs))
		for _, dir := range m.Miniapp.StateDirs {
			if !ValidMiniappWorkspaceDir(dir) || seenState[dir] {
				return fmt.Errorf("%w: invalid or duplicate miniapp.state_dirs entry %q", ErrInvalidPluginManifest, dir)
			}
			seenState[dir] = true
		}
		if len(m.Miniapp.MediaDirs) > 32 {
			return fmt.Errorf("%w: miniapp.media_dirs exceeds 32 entries", ErrInvalidPluginManifest)
		}
		seenMedia := make(map[string]bool, len(m.Miniapp.MediaDirs))
		for _, dir := range m.Miniapp.MediaDirs {
			if !ValidMiniappWorkspaceDir(dir) || seenMedia[dir] {
				return fmt.Errorf("%w: invalid or duplicate miniapp.media_dirs entry %q", ErrInvalidPluginManifest, dir)
			}
			seenMedia[dir] = true
		}
	}
	if m.Requires != nil {
		validateList := func(field string, list []string, check func(string) bool) error {
			if len(list) > 64 {
				return fmt.Errorf("%w: %s exceeds 64 entries", ErrInvalidPluginManifest, field)
			}
			seen := make(map[string]bool, len(list))
			for _, id := range list {
				if !check(id) || seen[id] {
					return fmt.Errorf("%w: invalid or duplicate %s entry %q", ErrInvalidPluginManifest, field, id)
				}
				seen[id] = true
			}
			return nil
		}
		if err := validateList("requires.mcp", m.Requires.MCP, validRequiresMCPID); err != nil {
			return err
		}
		if err := validateList("requires.connectors", m.Requires.Connectors, validRequiresServerID); err != nil {
			return err
		}
		if err := validateList("requires.tools", m.Requires.Tools, validRequiresID); err != nil {
			return err
		}
	}
	return nil
}

// CapabilitiesAdded returns capabilities present in next that were not in prev, sorted.
func CapabilitiesAdded(prev, next []string) []string {
	existing := make(map[string]bool, len(prev))
	for _, c := range prev {
		existing[c] = true
	}
	var added []string
	for _, c := range next {
		if !existing[c] {
			added = append(added, c)
		}
	}
	slices.Sort(added)
	return added
}

// ManifestPrivilegesAdded returns a sorted diff of newly added capabilities and
// expanded miniapp (entry, state_dirs, media_dirs) or requires (mcp, connectors,
// tools) grants between prev and next. When neither manifest declares miniapp or
// requires fields, the result is identical to CapabilitiesAdded.
func ManifestPrivilegesAdded(prev, next PluginManifest) []string {
	added := CapabilitiesAdded(prev.Capabilities, next.Capabilities)
	if next.Miniapp != nil {
		if prev.Miniapp == nil || prev.Miniapp.Entry != next.Miniapp.Entry {
			added = append(added, "miniapp:entry:"+next.Miniapp.Entry)
		}
		for _, dir := range CapabilitiesAdded(prev.EffectiveMiniappStateDirs(), next.EffectiveMiniappStateDirs()) {
			added = append(added, "miniapp:state_dir:"+dir)
		}
		for _, dir := range CapabilitiesAdded(prev.EffectiveMiniappMediaDirs(), next.EffectiveMiniappMediaDirs()) {
			added = append(added, "miniapp:media_dir:"+dir)
		}
	}
	if next.Requires != nil {
		var prevMCP, prevConn, prevTools []string
		if prev.Requires != nil {
			prevMCP = prev.Requires.MCP
			prevConn = prev.Requires.Connectors
			prevTools = prev.Requires.Tools
		}
		for _, id := range CapabilitiesAdded(prevMCP, next.Requires.MCP) {
			added = append(added, "requires:mcp:"+id)
		}
		for _, id := range CapabilitiesAdded(prevConn, next.Requires.Connectors) {
			added = append(added, "requires:connector:"+id)
		}
		for _, name := range CapabilitiesAdded(prevTools, next.Requires.Tools) {
			added = append(added, "requires:tool:"+name)
		}
	}
	slices.Sort(added)
	return added
}

// InstalledPlugin is the single authoritative persisted state of an installed plugin generation.
type InstalledPlugin struct {
	ID           string         `json:"id"`
	Name         string         `json:"name"`
	Version      string         `json:"version"`
	BundleSHA256 string         `json:"bundle_sha256"`
	BinarySHA256 string         `json:"binary_sha256,omitempty"`
	SkillSHA256  string         `json:"skill_sha256,omitempty"`
	PackageDir   string         `json:"package_dir"`
	Manifest     PluginManifest `json:"manifest"`
	Enabled      bool           `json:"enabled"`
	InstalledAt  time.Time      `json:"installed_at"`
	UpdatedAt    time.Time      `json:"updated_at"`
	Revision     uint64         `json:"revision"`
}

// Validate ensures persisted plugin metadata is internally consistent.
func (p InstalledPlugin) Validate() error {
	if err := p.Manifest.Validate(); err != nil {
		return err
	}
	if p.ID != p.Manifest.ID || p.Version != p.Manifest.Version {
		return fmt.Errorf("%w: installed plugin identity mismatch", ErrInvalidPluginManifest)
	}
	if !ValidSHA256(p.BundleSHA256) {
		return fmt.Errorf("%w: invalid bundle_sha256", ErrInvalidPluginManifest)
	}
	if p.BinarySHA256 != "" && !ValidSHA256(p.BinarySHA256) {
		return fmt.Errorf("%w: invalid binary_sha256", ErrInvalidPluginManifest)
	}
	if p.SkillSHA256 != "" && !ValidSHA256(p.SkillSHA256) {
		return fmt.Errorf("%w: invalid skill_sha256", ErrInvalidPluginManifest)
	}
	if strings.TrimSpace(p.PackageDir) == "" {
		return fmt.Errorf("%w: package_dir required", ErrInvalidPluginManifest)
	}
	return nil
}

// PluginApproval binds explicit user consent to a plugin's exact bundle and binary fingerprints.
type PluginApproval struct {
	PluginID     string    `json:"plugin_id"`
	BundleSHA256 string    `json:"bundle_sha256"`
	BinarySHA256 string    `json:"binary_sha256,omitempty"`
	Workspace    string    `json:"workspace,omitempty"`
	ApprovedAt   time.Time `json:"approved_at"`
}

// PluginInspectReceipt is returned by phase-1 InspectInstall before any code executes or state mutates.
type PluginInspectReceipt struct {
	StagingToken      string         `json:"staging_token"`
	ExpiresAt         time.Time      `json:"expires_at"`
	Manifest          PluginManifest `json:"manifest"`
	BundleSHA256      string         `json:"bundle_sha256"`
	BinarySHA256      string         `json:"binary_sha256,omitempty"`
	SkillSHA256       string         `json:"skill_sha256,omitempty"`
	OldVersion        string         `json:"old_version,omitempty"`
	VersionChange     string         `json:"version_change"` // "install" | "upgrade" | "reinstall" | "downgrade"
	CapabilitiesAdded []string       `json:"capabilities_added,omitempty"`
	RequiresApproval  bool           `json:"requires_approval"`
	NativeProcess     bool           `json:"native_process"`
}

// PluginCommitRequest commits a previously inspected staging token into immutable storage.
type PluginCommitRequest struct {
	StagingToken     string `json:"staging_token"`
	Enable           bool   `json:"enable"`
	Approve          bool   `json:"approve"`
	ApproveWorkspace string `json:"approve_workspace,omitempty"`
}

// DeclarativePanelView is the schema-validated alva.panel.v1 JSON payload rendered by pure MyGo.
type DeclarativePanelView struct {
	Schema     string                   `json:"schema"`
	PluginID   string                   `json:"plugin_id,omitempty"`
	Title      string                   `json:"title,omitempty"`
	Subtitle   string                   `json:"subtitle,omitempty"`
	Revision   string                   `json:"revision,omitempty"`
	EmptyTitle string                   `json:"empty_title,omitempty"`
	Items      []DeclarativePanelItem   `json:"items,omitempty"`
	SelectedID string                   `json:"selected_id,omitempty"`
	Sections   []DeclarativePanelBlock  `json:"sections,omitempty"`
	Actions    []DeclarativePanelAction `json:"actions,omitempty"`
	HTML       string                   `json:"html,omitempty"`
}

// Validate enforces the alva.panel.v1 contract.
func (v DeclarativePanelView) Validate() error {
	if v.Schema != DeclarativePanelSchemaVersion {
		return fmt.Errorf("unsupported declarative panel schema %q", v.Schema)
	}
	return nil
}

type DeclarativePanelItem struct {
	ID       string `json:"id"`
	Title    string `json:"title"`
	Subtitle string `json:"subtitle,omitempty"`
	Badge    string `json:"badge,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Revision uint64 `json:"revision,omitempty"`
	Status   string `json:"status,omitempty"`
}

type DeclarativePanelBlock struct {
	ID        string                   `json:"id,omitempty"`
	Kind      string                   `json:"kind"`
	Title     string                   `json:"title,omitempty"`
	Body      string                   `json:"body,omitempty"`
	Prompt    string                   `json:"prompt,omitempty"`
	Bullets   []string                 `json:"bullets,omitempty"`
	Options   []DeclarativePanelOption `json:"options,omitempty"`
	Metrics   []DeclarativePanelMetric `json:"metrics,omitempty"`
	Checks    []DeclarativePanelCheck  `json:"checks,omitempty"`
	Nodes     []DeclarativePanelNode   `json:"nodes,omitempty"`
	Edges     []DeclarativePanelEdge   `json:"edges,omitempty"`
	AllowText bool                     `json:"allow_text,omitempty"`
}

type DeclarativePanelOption struct {
	ID          string   `json:"id"`
	Label       string   `json:"label"`
	Subtitle    string   `json:"subtitle,omitempty"`
	Description string   `json:"description,omitempty"`
	Accent      string   `json:"accent,omitempty"`
	Recommended bool     `json:"recommended,omitempty"`
	Selected    bool     `json:"selected,omitempty"`
	Tags        []string `json:"tags,omitempty"`
}

type DeclarativePanelMetric struct {
	Label string `json:"label"`
	Value string `json:"value"`
	Tone  string `json:"tone,omitempty"`
}

type DeclarativePanelCheck struct {
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Label  string `json:"label,omitempty"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
}

type DeclarativePanelNode struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Group string `json:"group,omitempty"`
	Tone  string `json:"tone,omitempty"`
	Note  string `json:"note,omitempty"`
}

type DeclarativePanelEdge struct {
	From  string `json:"from"`
	To    string `json:"to"`
	Label string `json:"label,omitempty"`
}

type DeclarativePanelAction struct {
	ID    string `json:"id"`
	Kind  string `json:"kind"`
	Label string `json:"label"`
}

// PluginStore persists installed plugin generations and fingerprint-bound execution approvals.
type PluginStore interface {
	ListPlugins(ctx context.Context) ([]InstalledPlugin, error)
	InstalledPlugin(ctx context.Context, id string) (InstalledPlugin, error)
	UpsertPlugin(ctx context.Context, expectedRevision uint64, plugin InstalledPlugin) (InstalledPlugin, error)
	CommitPluginGeneration(ctx context.Context, expectedRevision uint64, plugin InstalledPlugin, revokeApprovals bool, grant *PluginApproval) (InstalledPlugin, error)
	SetPluginEnabled(ctx context.Context, id string, expectedRevision uint64, enabled bool) (InstalledPlugin, error)
	DeletePlugin(ctx context.Context, id string) error

	ListPluginApprovals(ctx context.Context, pluginID string) ([]PluginApproval, error)
	SavePluginApproval(ctx context.Context, approval PluginApproval) error
	RevokePluginApprovals(ctx context.Context, pluginID string) error
}
