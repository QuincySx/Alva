package hub

func claudeSpec() EngineSpec {
	return EngineSpec{Interactive: true, ID: "claude", Name: "Claude Code", Brand: "claude", Binary: "claude", ProfileDirectory: ".claude", NPMPackage: "@anthropic-ai/claude-code", Transports: []string{"stream-json", "exec"}, NativeHome: true}
}
