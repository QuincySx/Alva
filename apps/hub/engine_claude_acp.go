package hub

func claudeACPSpec() EngineSpec {
	return EngineSpec{ID: "claude-acp", Name: "Claude ACP", Brand: "claude", Binary: "claude-agent-acp", ProfileDirectory: ".claude", NPMPackage: "@agentclientprotocol/claude-agent-acp", Transports: []string{"acp"}, NativeHome: true}
}
