// INPUT: Local engine product contract
// OUTPUT: Built-in Antigravity ACP engine specification
// POS: [L7 Hub product] Declares the identity, transports and local account policy for Antigravity ACP.
package hub

func agyACPSpec() EngineSpec {
	return EngineSpec{ID: "antigravity", Name: "Antigravity ACP", Brand: "antigravity", Binary: "agy", ProfileDirectory: ".gemini/antigravity-cli", Transports: []string{"acp"}, NativeHome: true}
}
