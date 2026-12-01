// INPUT: Local engine product contract
// OUTPUT: Built-in Claude Code engine specification
// POS: [L7 Hub product] Declares the identity, transports and local account policy for Claude Code.
package hub

func claudeSpec() EngineSpec {
	return EngineSpec{ID: "claude", Name: "Claude Code", Brand: "claude", Binary: "claude", ProfileDirectory: ".claude", Transports: []string{"stream-json", "exec"}, NativeHome: true}
}
