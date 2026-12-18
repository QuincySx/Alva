package process

var claudeACPDriver = processDriver{
	transports:              []string{"acp"},
	nativeTransports:        []string{"acp"},
	accountLabel:            "Claude",
	composeNative:           composeClaudeNativeEnvironment,
	verifyNative:            claudeNativeProfile,
	supportsReasoningEffort: true,
	name:                    "Claude ACP",
	binary:                  "claude-agent-acp",
	profileEnv:              "CLAUDE_CONFIG_DIR",
	acp:                     &claudeACPDialect,
}

var claudeACPDialect = acpDialect{
	displayName:      "Claude ACP",
	idPrefix:         "claude-acp",
	loginCommand:     "claude",
	buildArgs:        buildStdioACPArgs,
	composeNativeEnv: composeClaudeNativeEnvironment,
	verifyNative:     claudeNativeProfile,
	modelConfigID:    "model",
	effortConfigID:   "effort",
	mapEffort:        claudeEffortLevel,
}
