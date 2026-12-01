// INPUT: Local engine product contract
// OUTPUT: Built-in Pi engine specification
// POS: [L7 Hub product] Declares the identity, transports and local account policy for Pi.
package hub

func piSpec() EngineSpec {
	return EngineSpec{ID: "pi", Name: "Pi", Brand: "pi", Binary: "pi", ProfileDirectory: ".pi/agent", Transports: []string{"rpc", "exec"}}
}
