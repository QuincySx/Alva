package hub

func agyACPSpec() EngineSpec {
	return EngineSpec{ID: "antigravity", Name: "Antigravity ACP", Brand: "antigravity", Binary: "agy", ProfileDirectory: ".gemini/antigravity-cli", Transports: []string{"acp"}, NativeHome: true}
}
