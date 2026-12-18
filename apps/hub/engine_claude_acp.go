package hub

func claudeACPSpec() EngineSpec {
	return EngineSpec{ID: "claude-acp", Name: "Claude ACP", Brand: "claude", Binary: "claude-agent-acp", ProfileDirectory: ".claude", Transports: []string{"acp"}, NativeHome: true}
}
