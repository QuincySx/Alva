package process

var codexACPDriver = processDriver{
	transports:              []string{"acp"},
	supportsReasoningEffort: true,
	name:                    "Codex ACP",
	binary:                  "codex-acp",
	profileEnv:              "CODEX_HOME",
	acp:                     &codexACPDialect,
}

var codexACPDialect = acpDialect{
	displayName:    "Codex ACP",
	idPrefix:       "codex-acp",
	loginCommand:   "codex login",
	buildArgs:      buildStdioACPArgs,
	composeEnv:     composeCodexACPEnvironment,
	modelConfigID:  "model",
	effortConfigID: "reasoning_effort",
}

func buildStdioACPArgs(cfg Config) []string {
	return append([]string(nil), cfg.PrefixArgs...)
}

func composeCodexACPEnvironment(a *Adapter) (map[string]string, []string, bool, error) {
	env, err := a.codexEnvironment()
	if err != nil {
		return nil, nil, false, err
	}
	secrets := nativeEnvironmentSecrets(env, a.config.Env)
	return env, secrets, len(secrets) != 0, nil
}
