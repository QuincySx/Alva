// INPUT: Local engine product contract
// OUTPUT: Built-in Antigravity CLI engine specification
// POS: [L7 Hub product] Declares the identity, transports and local account policy for Antigravity CLI.
package hub

func agyCLISpec() EngineSpec {
	return EngineSpec{ID: "antigravity-cli", Name: "Antigravity CLI", Brand: "antigravity", Binary: "agy", ProfileDirectory: ".gemini/antigravity-cli", Transports: []string{"exec"}, NativeHome: true}
}
