// INPUT: context and pure application appearance values and optimistic revisions.
// OUTPUT: Preferences, sparse PreferenceUpdate, shared font/reading metrics and an application-scoped persistence port.
// POS: [L7 Hub product] One preference policy independent of UI, SQLite and session execution.
package hub

import (
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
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
	Revision         uint64 `json:"revision"`
	Theme            string `json:"theme"`
	Density          string `json:"density"`
	FontSize         int    `json:"font_size"`
	ReadingSpacing   string `json:"reading_spacing,omitempty"`
	ReducedMotion    bool   `json:"reduced_motion"`
	SidebarWidth     int    `json:"sidebar_width"`
	SidebarCollapsed bool   `json:"sidebar_collapsed"`
}

// PreferenceUpdate changes only supplied fields at the expected revision.
// Nil fields are unchanged; an update must supply at least one field.
type PreferenceUpdate struct {
	ExpectedRevision uint64  `json:"expected_revision"`
	Theme            *string `json:"theme,omitempty"`
	Density          *string `json:"density,omitempty"`
	FontSize         *int    `json:"font_size,omitempty"`
	ReadingSpacing   *string `json:"reading_spacing,omitempty"`
	ReducedMotion    *bool   `json:"reduced_motion,omitempty"`
	SidebarWidth     *int    `json:"sidebar_width,omitempty"`
	SidebarCollapsed *bool   `json:"sidebar_collapsed,omitempty"`
}

type PreferenceOptions struct {
	Themes          []string
	Densities       []string
	FontSizes       []int
	ReadingSpacings []string
}

// PreferenceChoices returns fresh option slices for all consumers.
func PreferenceChoices() PreferenceOptions {
	return PreferenceOptions{Themes: []string{"system", "light", "dark"}, Densities: []string{"comfortable", "compact"}, FontSizes: []int{12, 13, 14, 16, 18}, ReadingSpacings: []string{"compact", "", "relaxed"}}
}

// DefaultPreferences is used only when initializing a new preference singleton.
func DefaultPreferences() Preferences {
	return Preferences{Revision: 1, Theme: "system", Density: "comfortable", FontSize: 14}
}

func (p Preferences) Validate() error {
	options := PreferenceChoices()
	if p.Revision == 0 || p.Revision > math.MaxInt64 {
		return fmt.Errorf("%w: revision", ErrInvalidPreferences)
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
	if p.SidebarWidth != 0 && (p.SidebarWidth < MinSidebarWidth || p.SidebarWidth > MaxSidebarWidth) {
		return fmt.Errorf("%w: sidebar width", ErrInvalidPreferences)
	}
	return nil
}

// Apply is the sole merge/validation policy. Adapters call it inside their
// atomic compare-and-swap; it never changes execution or account settings.
func (p Preferences) Apply(update PreferenceUpdate) (Preferences, error) {
	if err := p.Validate(); err != nil {
		return Preferences{}, err
	}
	if update.ExpectedRevision == 0 || update.Theme == nil && update.Density == nil && update.FontSize == nil && update.ReadingSpacing == nil && update.ReducedMotion == nil && update.SidebarWidth == nil && update.SidebarCollapsed == nil {
		return Preferences{}, fmt.Errorf("%w: expected revision and at least one change required", ErrInvalidPreferences)
	}
	if update.ExpectedRevision != p.Revision {
		return Preferences{}, ErrPreferenceConflict
	}
	if p.Revision == math.MaxInt64 {
		return Preferences{}, fmt.Errorf("%w: revision exhausted", ErrInvalidPreferences)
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
	if update.ReducedMotion != nil {
		p.ReducedMotion = *update.ReducedMotion
	}
	if update.SidebarWidth != nil {
		p.SidebarWidth = *update.SidebarWidth
	}
	if update.SidebarCollapsed != nil {
		p.SidebarCollapsed = *update.SidebarCollapsed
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
		return 1.45, 6, 12
	case "relaxed":
		return 1.8, 12, 24
	default:
		return 1.6, 8, 16
	}
}
