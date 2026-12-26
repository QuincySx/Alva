package hub

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/integration/engine"
)

var ErrModelPreferenceConflict = errors.New("model preference changed; reload before saving")

type ModelOptions struct {
	Generation   engine.GenerationOptions `json:"generation"`
	SystemPrompt string                   `json:"system_prompt,omitempty"`
	MaxTurns     int                      `json:"max_turns,omitempty"`
}

func (v ModelOptions) Validate() error {
	if err := v.Generation.Validate(); err != nil {
		return err
	}
	if v.MaxTurns < 0 || v.MaxTurns > 1024 || len(v.SystemPrompt) > 8<<10 || !utf8.ValidString(v.SystemPrompt) || strings.ContainsRune(v.SystemPrompt, 0) {
		return errors.New("model options exceed supported prompt or iteration bounds")
	}
	return nil
}
func (v ModelOptions) Clone() ModelOptions { v.Generation = v.Generation.Clone(); return v }

func engineSupportsSampling(engineID string) bool {
	switch engineID {
	case "claude", "claude-acp", "codex", "codex-acp", "pi", "antigravity", "antigravity-cli":
		return false
	default:
		return true
	}
}

func engineSupportsPromptOptions(engineID string) bool {
	switch engineID {
	case "codex", "codex-acp", "claude-acp", "pi", "antigravity", "antigravity-cli":
		return false
	default:
		return true
	}
}

// ValidateTarget rejects unsupported defaults before a Turn is admitted. The
// actual registered adapter still verifies its own declared capabilities.
func (v ModelOptions) ValidateTarget(target Target) error {
	if err := v.Validate(); err != nil {
		return err
	}
	if !engineSupportsSampling(target.EngineID) && v.Generation.HasSampling() {
		return engine.ErrUnsupported
	}
	if !engineSupportsPromptOptions(target.EngineID) && (v.SystemPrompt != "" || v.MaxTurns != 0) {
		return engine.ErrUnsupported
	}
	return nil
}

// ForTarget returns a cloned copy of v with options unsupported by
// target.EngineID cleared so shared (connection, model) defaults saved for
// native Alva (such as temperature/max_tokens or prompt/max_turns) never leak
// into or break external engines like Codex, Claude or Pi. Supported fields
// (such as ReasoningEffort on external engines, or SystemPrompt/MaxTurns on
// Claude) are preserved untouched.
func (v ModelOptions) ForTarget(target Target) ModelOptions {
	out := v.Clone()
	if !engineSupportsSampling(target.EngineID) {
		out.Generation.Temperature = nil
		out.Generation.MaxTokens = nil
	}
	if !engineSupportsPromptOptions(target.EngineID) {
		out.SystemPrompt = ""
		out.MaxTurns = 0
	}
	return out
}

type ModelPreference struct {
	Key             string                  `json:"key"`
	Revision        uint64                  `json:"revision"`
	Favorite        bool                    `json:"favorite"`
	PreferredEngine string                  `json:"preferred_engine,omitempty"`
	Options         ModelOptions            `json:"options"`
	EngineOptions   map[string]ModelOptions `json:"engine_options,omitempty"`
}

func (v ModelPreference) Validate() error {
	x, e := hex.DecodeString(v.Key)
	if e != nil || len(x) != sha256.Size || len(v.PreferredEngine) > 64 || strings.ContainsAny(v.PreferredEngine, "\x00\r\n") || !utf8.ValidString(v.PreferredEngine) {
		return errors.New("invalid model preference identity")
	}
	if err := v.Options.Validate(); err != nil {
		return err
	}
	if len(v.EngineOptions) > 16 {
		return errors.New("too many per-engine model option overrides")
	}
	for engineID, opt := range v.EngineOptions {
		if engineID == "" || len(engineID) > 64 || strings.ContainsAny(engineID, "\x00\r\n") || !utf8.ValidString(engineID) {
			return errors.New("invalid engine identity in model preference")
		}
		if err := opt.ValidateTarget(Target{EngineID: engineID}); err != nil {
			return err
		}
	}
	return nil
}
func (v ModelPreference) Clone() ModelPreference {
	v.Options = v.Options.Clone()
	if v.EngineOptions != nil {
		cp := make(map[string]ModelOptions, len(v.EngineOptions))
		for k, opt := range v.EngineOptions {
			cp[k] = opt.Clone()
		}
		v.EngineOptions = cp
	}
	return v
}

// EffectiveOptions returns the engine-safe options for target: an explicit
// EngineOptions entry for target.EngineID when present, otherwise Options
// filtered through ForTarget(target).
func (v ModelPreference) EffectiveOptions(target Target) ModelOptions {
	if target.EngineID != "" {
		if opt, ok := v.EngineOptions[target.EngineID]; ok {
			return opt.ForTarget(target)
		}
	}
	return v.Options.ForTarget(target)
}

// ForTarget returns a cloned preference whose Options are projected to the
// capability surface of target.EngineID while preserving Favorite and
// PreferredEngine.
func (v ModelPreference) ForTarget(target Target) ModelPreference {
	out := v.Clone()
	out.Options = out.EffectiveOptions(target)
	return out
}

type ModelPreferencesSnapshot struct {
	Revision uint64            `json:"revision"`
	Entries  []ModelPreference `json:"entries"`
}

func (v ModelPreferencesSnapshot) Clone() ModelPreferencesSnapshot {
	if v.Entries != nil {
		v.Entries = append([]ModelPreference{}, v.Entries...)
	}
	for i := range v.Entries {
		v.Entries[i] = v.Entries[i].Clone()
	}
	return v
}
func (v ModelPreferencesSnapshot) Validate() error {
	if v.Revision == 0 || len(v.Entries) > 512 {
		return errors.New("invalid model preference snapshot")
	}
	seen := map[string]bool{}
	for _, p := range v.Entries {
		if p.Revision == 0 || p.Validate() != nil || seen[p.Key] {
			return errors.New("invalid or duplicated model preference")
		}
		seen[p.Key] = true
	}
	return nil
}
func ModelPreferenceKey(target Target) string {
	account := target.AccountSource
	identity := []string{target.ProviderID, target.ModelID, account, target.BillingRoute}
	// A connection model's identity is (connection, model): neither the legacy
	// "@revision" suffix nor an endpoint move may orphan saved preferences.
	if id, ok := ConnectionAccountID(account); ok {
		identity = []string{"connection", "connection:" + id, target.ModelID}
	}
	data, _ := json.Marshal(identity)
	h := sha256.Sum256(data)
	return hex.EncodeToString(h[:])
}

type ModelPreferencesStore interface {
	ModelPreferences(context.Context) (ModelPreferencesSnapshot, error)
	SaveModelPreference(context.Context, ModelPreference) (ModelPreferencesSnapshot, error)
}
