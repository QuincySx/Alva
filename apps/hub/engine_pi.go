package hub

func piSpec() EngineSpec {
	return EngineSpec{ID: "pi", Name: "Pi", Brand: "pi", Binary: "pi", ProfileDirectory: ".pi/agent", NPMPackage: "@mariozechner/pi-coding-agent", Transports: []string{"rpc", "exec"}}
}
