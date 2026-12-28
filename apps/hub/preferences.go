package hub

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
)

var ErrPreferenceConflict = errors.New("preferences changed; reload before saving")
var ErrInvalidPreferences = errors.New("invalid application preferences")

// Sidebar dimensions share the saved desktop design; zero stores the default.
const (
	DefaultSidebarWidth = 220
	MinSidebarWidth     = 220
	MaxSidebarWidth     = 432
)

// Preferences is the committed application appearance, independent of sessions.
// Revision is a positive SQLite-compatible optimistic concurrency token.
type Preferences struct {
	ActionKits           ActionKits        `json:"action_kits,omitempty"`
	SavedActions         SavedActions      `json:"saved_actions,omitempty"`
	PinnedPanels         PinnedPanels      `json:"pinned_panels,omitempty"`
	DisabledUIPlugins    DisabledUIPlugins `json:"disabled_ui_plugins,omitempty"`
	Revision             uint64            `json:"revision"`
	TerminalTheme        string            `json:"terminal_theme,omitempty"`
	CodeTheme            string            `json:"code_theme,omitempty"`
	Theme                string            `json:"theme"`
	Density              string            `json:"density"`
	FontSize             int               `json:"font_size"`
	ReadingSpacing       string            `json:"reading_spacing,omitempty"`
	ReadingWidth         string            `json:"reading_width,omitempty"`
	SkipWorkspaceRestore bool              `json:"skip_workspace_restore,omitempty"`
	KeepTerminals        bool              `json:"keep_terminals,omitempty"`
	ReducedMotion        bool              `json:"reduced_motion"`
	SidebarWidth         int               `json:"sidebar_width"`
	SidebarCollapsed     bool              `json:"sidebar_collapsed"`
	// DefaultModel is the explicit application default route for new tasks
	// (Settings › 模型与连接 › 默认模型). Zero means automatic: the first
	// available route. It only seeds a new task, tab or draft without a route
	// of its own; saved sessions and drafts keep theirs, and a default that no
	// longer resolves is shown as unavailable, never replaced by another route.
	DefaultModel ModelRoute `json:"default_model,omitzero"`
}

// ModelRoute is the comparable stored identity of one exact route: a Target
// without per-Turn authorization or capability fields. Matching uses RouteKey,
// so a connection route stays (engine, connection ID, model ID). Zero is none.
type ModelRoute struct {
	EngineID      string `json:"engine_id"`
	ModelID       string `json:"model_id"`
	ProviderID    string `json:"provider_id"`
	AccountSource string `json:"account_source"`
	BillingRoute  string `json:"billing_route"`
}

// RouteOf keeps only the route identity of target.
func RouteOf(target Target) ModelRoute {
	return ModelRoute{EngineID: target.EngineID, ModelID: target.ModelID, ProviderID: target.ProviderID, AccountSource: target.AccountSource, BillingRoute: target.BillingRoute}
}

// Target returns the route as a Target with no authorization or capabilities.
func (r ModelRoute) Target() Target {
	return Target{EngineID: r.EngineID, ModelID: r.ModelID, ProviderID: r.ProviderID, AccountSource: r.AccountSource, BillingRoute: r.BillingRoute}
}

// IsZero reports the absent route (automatic for DefaultModel).
func (r ModelRoute) IsZero() bool { return r == ModelRoute{} }

// PreferenceUpdate changes only supplied fields at the expected revision.
// Nil fields are unchanged; an update must supply at least one field.
type PreferenceUpdate struct {
	Kit                  *KitUpdate          `json:"action_kit,omitempty"`
	Action               *ActionPreference   `json:"action,omitempty"`
	PanelPin             *PanelPin           `json:"panel_pin,omitempty"`
	UIPlugin             *UIPluginPreference `json:"ui_plugin,omitempty"`
	ExpectedRevision     uint64              `json:"expected_revision"`
	TerminalTheme        *string             `json:"terminal_theme,omitempty"`
	CodeTheme            *string             `json:"code_theme,omitempty"`
	Theme                *string             `json:"theme,omitempty"`
	Density              *string             `json:"density,omitempty"`
	FontSize             *int                `json:"font_size,omitempty"`
	ReadingSpacing       *string             `json:"reading_spacing,omitempty"`
	ReadingWidth         *string             `json:"reading_width,omitempty"`
	SkipWorkspaceRestore *bool               `json:"skip_workspace_restore,omitempty"`
	KeepTerminals        *bool               `json:"keep_terminals,omitempty"`
	ReducedMotion        *bool               `json:"reduced_motion,omitempty"`
	SidebarWidth         *int                `json:"sidebar_width,omitempty"`
	SidebarCollapsed     *bool               `json:"sidebar_collapsed,omitempty"`
	// DefaultModel replaces the default route; a pointer to the zero route
	// clears it back to automatic.
	DefaultModel *ModelRoute `json:"default_model,omitempty"`
}

type PreferenceOptions struct {
	TerminalThemes  []string
	CodeThemes      []string
	Themes          []string
	Densities       []string
	FontSizes       []int
	ReadingSpacings []string
	ReadingWidths   []string
}

// PreferenceChoices returns fresh option slices for all consumers.
func PreferenceChoices() PreferenceOptions {
	return PreferenceOptions{
		TerminalThemes:  []string{"", "ocean", "forest", "violet", "amber", "carbon", "paper", "frost"},
		CodeThemes:      []string{"", "ocean", "forest", "violet", "amber"},
		Themes:          []string{"system", "light", "dark"},
		Densities:       []string{"comfortable", "compact"},
		FontSizes:       []int{12, 13, 14, 16, 18},
		ReadingSpacings: []string{"compact", "", "relaxed"},
		ReadingWidths:   []string{"", "wide", "full"},
	}
}

// DefaultPreferences is used only when initializing a new preference singleton.
func DefaultPreferences() Preferences {
	return Preferences{Revision: 1, Theme: "system", Density: "comfortable", FontSize: 14}
}

// PinnedPanels stores only sorted panel kinds. File paths, branches and reader
// state belong to the session's WorkspaceView.
type PinnedPanels string
type PanelPin struct {
	Kind   string
	Pinned bool
}

func validPanelKind(kind string) bool {
	switch kind {
	case "files", "git", "browser", "trace", "tasks", "processes", "agents":
		return true
	}
	return ValidWorkspacePluginKind(kind)
}
func (pins PinnedPanels) Contains(kind string) bool {
	return kind != "" && strings.Contains(","+string(pins)+",", ","+kind+",")
}
func (pins PinnedPanels) validate() error {
	if pins == "" {
		return nil
	}
	last := ""
	for _, kind := range strings.Split(string(pins), ",") {
		if !validPanelKind(kind) || kind <= last {
			return ErrInvalidPreferences
		}
		last = kind
	}
	return nil
}
func (pins PinnedPanels) change(pin PanelPin) (PinnedPanels, error) {
	if !validPanelKind(pin.Kind) {
		return pins, ErrInvalidPreferences
	}
	if pins.Contains(pin.Kind) == pin.Pinned {
		return pins, nil
	}
	var kinds []string
	if pins != "" {
		kinds = strings.Split(string(pins), ",")
	}
	i, _ := slices.BinarySearch(kinds, pin.Kind)
	if pin.Pinned {
		kinds = slices.Insert(kinds, i, pin.Kind)
	} else {
		kinds = slices.Delete(kinds, i, i+1)
	}
	return PinnedPanels(strings.Join(kinds, ",")), nil
}
func (p Preferences) Validate() error {
	if err := p.PinnedPanels.validate(); err != nil {
		return err
	}
	if p.ActionKits != "" && p.ActionKits.List() == nil {
		return ErrInvalidPreferences
	}
	if err := p.SavedActions.validate(); err != nil {
		return err
	}
	if err := p.DisabledUIPlugins.validate(); err != nil {
		return fmt.Errorf("%w: %v", ErrInvalidPreferences, err)
	}
	options := PreferenceChoices()
	if p.Revision == 0 || p.Revision > math.MaxInt64 {
		return fmt.Errorf("%w: revision", ErrInvalidPreferences)
	}
	if !slices.Contains(options.TerminalThemes, p.TerminalTheme) {
		return fmt.Errorf("%w: terminal theme", ErrInvalidPreferences)
	}
	if !slices.Contains(options.CodeThemes, p.CodeTheme) {
		return fmt.Errorf("%w: code theme", ErrInvalidPreferences)
	}
	if !slices.Contains(options.Themes, p.Theme) {
		return fmt.Errorf("%w: theme", ErrInvalidPreferences)
	}
	if !slices.Contains(options.Densities, p.Density) {
		return fmt.Errorf("%w: density", ErrInvalidPreferences)
	}
	if !slices.Contains(options.FontSizes, p.FontSize) {
		return fmt.Errorf("%w: unsupported chat font size", ErrInvalidPreferences)
	}
	if !slices.Contains(options.ReadingSpacings, p.ReadingSpacing) {
		return fmt.Errorf("%w: reading spacing", ErrInvalidPreferences)
	}
	if p.ReadingWidth != "narrow" && !slices.Contains(options.ReadingWidths, p.ReadingWidth) {
		return fmt.Errorf("%w: reading width", ErrInvalidPreferences)
	}
	if p.SidebarWidth != 0 && (p.SidebarWidth < MinSidebarWidth || p.SidebarWidth > MaxSidebarWidth) {
		return fmt.Errorf("%w: sidebar width", ErrInvalidPreferences)
	}
	if !p.DefaultModel.IsZero() {
		// Only a complete route identity is a default; the connections-only
		// placeholder and the retired demo route can never be chosen.
		target := p.DefaultModel.Target()
		if target.Validate() != nil || IsUnconfiguredTarget(target) || IsDemoTarget(target) {
			return fmt.Errorf("%w: default model", ErrInvalidPreferences)
		}
	}
	return nil
}

// Apply is the sole merge/validation policy. Adapters call it inside their
// atomic compare-and-swap; it never changes execution or account settings.
func (p Preferences) Apply(update PreferenceUpdate) (Preferences, error) {
	if err := p.Validate(); err != nil {
		return Preferences{}, err
	}
	if update.ExpectedRevision == 0 || update.CodeTheme == nil && update.TerminalTheme == nil && update.Theme == nil && update.Density == nil && update.FontSize == nil && update.ReadingSpacing == nil && update.ReadingWidth == nil && update.SkipWorkspaceRestore == nil && update.KeepTerminals == nil && update.ReducedMotion == nil && update.SidebarWidth == nil && update.SidebarCollapsed == nil && update.DefaultModel == nil && update.UIPlugin == nil && update.PanelPin == nil && update.Action == nil && update.Kit == nil {
		return Preferences{}, fmt.Errorf("%w: expected revision and at least one change required", ErrInvalidPreferences)
	}
	if update.ExpectedRevision != p.Revision {
		return Preferences{}, ErrPreferenceConflict
	}
	if p.Revision == math.MaxInt64 {
		return Preferences{}, fmt.Errorf("%w: revision exhausted", ErrInvalidPreferences)
	}
	if update.TerminalTheme != nil {
		p.TerminalTheme = *update.TerminalTheme
	}
	if update.CodeTheme != nil {
		p.CodeTheme = *update.CodeTheme
	}
	if update.Theme != nil {
		p.Theme = *update.Theme
	}
	if update.Density != nil {
		p.Density = *update.Density
	}
	if update.FontSize != nil {
		p.FontSize = *update.FontSize
	}
	if update.ReadingSpacing != nil {
		p.ReadingSpacing = *update.ReadingSpacing
	}
	if update.ReadingWidth != nil {
		p.ReadingWidth = *update.ReadingWidth
	}
	if update.SkipWorkspaceRestore != nil {
		p.SkipWorkspaceRestore = *update.SkipWorkspaceRestore
	}
	if update.KeepTerminals != nil {
		p.KeepTerminals = *update.KeepTerminals
	}
	if p.SkipWorkspaceRestore {
		p.KeepTerminals = false
	}
	if update.ReducedMotion != nil {
		p.ReducedMotion = *update.ReducedMotion
	}
	if update.SidebarWidth != nil {
		p.SidebarWidth = *update.SidebarWidth
	}
	if update.SidebarCollapsed != nil {
		p.SidebarCollapsed = *update.SidebarCollapsed
	}
	if update.DefaultModel != nil {
		p.DefaultModel = *update.DefaultModel
	}
	if update.PanelPin != nil {
		pins, err := p.PinnedPanels.change(*update.PanelPin)
		if err != nil {
			return Preferences{}, err
		}
		p.PinnedPanels = pins
	}
	if update.Kit != nil {
		if err := p.applyKit(*update.Kit); err != nil {
			return Preferences{}, err
		}
	}
	if update.Action != nil {
		next, err := p.SavedActions.change(*update.Action)
		if err != nil {
			return Preferences{}, err
		}
		p.SavedActions = next
	}
	if update.UIPlugin != nil {
		v, err := p.DisabledUIPlugins.change(*update.UIPlugin)
		if err != nil {
			return Preferences{}, fmt.Errorf("%w: %v", ErrInvalidPreferences, err)
		}
		p.DisabledUIPlugins = v
	}
	p.Revision++
	if err := p.Validate(); err != nil {
		return Preferences{}, err
	}
	return p, nil
}

// PreferencesStore must return a validated durable singleton. Update commits
// all changes at the expected revision or none, and never resets on read error.
type PreferencesStore interface {
	Preferences(context.Context) (Preferences, error)
	UpdatePreferences(context.Context, PreferenceUpdate) (Preferences, error)
}

// ReadingMetrics returns the chat's line-height multiplier and paragraph/turn
// gaps in logical pixels. Empty is the canonical standard spacing; optional
// absent JSON therefore keeps existing preferences valid without data rewrites.
// Control/icon geometry and navigation density are independent.
func (p Preferences) ReadingMetrics() (lineHeight, paragraphGap, turnGap float32) {
	switch p.ReadingSpacing {
	case "compact":
		return 1.5, 8, 20
	case "relaxed":
		return 1.75, 14, 36
	default:
		return 1.62, 10, 28
	}
}

// ReadingMaxWidth returns the maximum conversation column width in logical
// pixels, or 0 for full width. Empty is the canonical balanced (820px) column;
// legacy "narrow" is 760px and "wide" is 960px.
func (p Preferences) ReadingMaxWidth() float32 {
	switch p.ReadingWidth {
	case "narrow":
		return 760
	case "wide":
		return 960
	case "full":
		return 0
	default:
		return 820
	}
}
