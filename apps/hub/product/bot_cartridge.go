package product

import (
	"encoding/json"
	"errors"
	"path"
	"strings"
)

// DefaultCartridgePreservePaths are never overwritten when upgrading a domain
// Bot Cartridge so user-evolved SOUL, memories, credentials, and history survive.
var DefaultCartridgePreservePaths = []string{
	"SOUL.md",
	"MEMORY.md",
	"USER.md",
	"memories",
	"credentials",
	"history",
	"routine-choices",
}

// BotCartridgeRoutine defines an opt-in scheduled workflow (always disabled by default).
type BotCartridgeRoutine struct {
	ID               string `json:"id"`
	Name             string `json:"name"`
	Cron             string `json:"cron"`
	Prompt           string `json:"prompt"`
	EnabledByDefault bool   `json:"enabledByDefault"`
}

// BotCartridgeSkill defines one focused domain skill (ops / evidence / getting-started).
type BotCartridgeSkill struct {
	Slug        string   `json:"slug"`
	Name        string   `json:"name"`
	BodyPath    string   `json:"bodyPath"`
	Scripts     []string `json:"scripts,omitempty"` // deterministic local verification scripts
	Resources   []string `json:"resources,omitempty"`
}

// BotCartridgeManifest is the standardized domain partner package contract
// inspired by Cindy Bot Packages.
type BotCartridgeManifest struct {
	SchemaVersion int                   `json:"schemaVersion"`
	PackageID     string                `json:"packageId"`
	Version       string                `json:"packageVersion"`
	DisplayName   string                `json:"displayName"`
	Summary       string                `json:"summary"`
	ModeID        string                `json:"modeId,omitempty"`
	Skills        []BotCartridgeSkill   `json:"skills"`
	Knowledge     []string              `json:"knowledge,omitempty"`
	Routines      []BotCartridgeRoutine `json:"routines,omitempty"`
	PreservePaths []string              `json:"preservePaths,omitempty"`
}

// DecodeBotCartridge parses and validates a domain Bot Cartridge manifest.
func DecodeBotCartridge(raw []byte) (BotCartridgeManifest, error) {
	var m BotCartridgeManifest
	if err := json.Unmarshal(raw, &m); err != nil {
		return BotCartridgeManifest{}, err
	}
	if strings.TrimSpace(m.PackageID) == "" || strings.TrimSpace(m.DisplayName) == "" {
		return BotCartridgeManifest{}, errors.New("packageId and displayName are required")
	}
	// Safety invariant: bundled routines never auto-enable without explicit user consent.
	for _, r := range m.Routines {
		if r.EnabledByDefault {
			return BotCartridgeManifest{}, errors.New("cartridge routines must set enabledByDefault=false")
		}
	}
	if len(m.PreservePaths) == 0 {
		m.PreservePaths = append([]string(nil), DefaultCartridgePreservePaths...)
	}
	return m, nil
}

// CartridgeUpgradePlan lists files safe to write vs user-owned files preserved untouched.
type CartridgeUpgradePlan struct {
	WriteFiles     []string
	PreservedFiles []string
}

// PlanCartridgeUpgrade computes a non-destructive upgrade plan that protects
// every path listed in preservePaths (exact match or directory prefix).
func PlanCartridgeUpgrade(existingFiles, incomingFiles, preservePaths []string) CartridgeUpgradePlan {
	existingSet := make(map[string]bool, len(existingFiles))
	for _, f := range existingFiles {
		existingSet[path.Clean(f)] = true
	}
	if len(preservePaths) == 0 {
		preservePaths = DefaultCartridgePreservePaths
	}
	isPreserved := func(p string) bool {
		clean := path.Clean(p)
		for _, rule := range preservePaths {
			r := path.Clean(rule)
			if clean == r || strings.HasPrefix(clean, r+"/") {
				return true
			}
		}
		return false
	}

	var plan CartridgeUpgradePlan
	for _, f := range incomingFiles {
		clean := path.Clean(f)
		if existingSet[clean] && isPreserved(clean) {
			plan.PreservedFiles = append(plan.PreservedFiles, clean)
		} else {
			plan.WriteFiles = append(plan.WriteFiles, clean)
		}
	}
	return plan
}
