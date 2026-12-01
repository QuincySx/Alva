// INPUT: Local engine product contract
// OUTPUT: Built-in Codex engine specification
// POS: [L7 Hub product] Declares the identity, transports and local account policy for Codex.
package hub

func codexSpec() EngineSpec {
	return EngineSpec{ID: "codex", Name: "Codex", Brand: "codex", Binary: "codex", ProfileDirectory: ".codex", Transports: []string{"app-server", "exec"}, CodexPolicy: true}
}
