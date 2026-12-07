package hub

func agyCLISpec() EngineSpec {
	return EngineSpec{ID: "antigravity-cli", Name: "Antigravity CLI", Brand: "antigravity", Binary: "agy", ProfileDirectory: ".gemini/antigravity-cli", Transports: []string{"exec"}, NativeHome: true}
}
