package hub

func codexSpec() EngineSpec {
	return EngineSpec{Interactive: true, Standalone: true, ID: "codex", Name: "Codex", Brand: "codex", Binary: "codex", ProfileDirectory: ".codex", NPMPackage: "@openai/codex", Transports: []string{"app-server", "exec"}, CodexPolicy: true}
}
