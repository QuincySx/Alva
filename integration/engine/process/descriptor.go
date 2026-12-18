package process

import "github.com/QuincySx/Alva/integration/engine"

func (a *Adapter) Descriptor() engine.Descriptor {
	descriptor := engine.DescribeRuntime(a)
	binary := processDrivers[a.config.Vendor].binary
	descriptor.Install = engine.InstallMetadata{RequiredBinary: binary, InstallHint: "Supply an explicit executable and separately approve host/account access; Alva does not install or discover it."}
	if processDrivers[a.config.Vendor].supportsPrompt {
		descriptor.Config.SupportsSystemPrompt = true
		descriptor.Config.SupportsMaxTurns = true
	}
	if processDrivers[a.config.Vendor].supportsReasoningEffort {
		descriptor.Config.SupportsReasoningEffort = true
	}
	// No temperature/max_tokens/provider headers/fast mode are routed. Codex/Pi/Antigravity user-message prefixing
	// is not a real system prompt; those options remain explicitly unsupported.
	return descriptor
}
