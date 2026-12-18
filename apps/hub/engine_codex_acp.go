package hub

func codexACPSpec() EngineSpec {
	return EngineSpec{ID: "codex-acp", Name: "Codex ACP", Brand: "codex", Binary: "codex-acp", ProfileDirectory: ".codex", NPMPackage: "@agentclientprotocol/codex-acp", Transports: []string{"acp"}}
}
