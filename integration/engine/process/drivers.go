// INPUT: Protocol-specific process implementations
// OUTPUT: Closed table of the built-in subprocess drivers
// POS: [integration / engine] Selects argv and frame translation without sharing vendor protocol assumptions.
package process

import (
	"encoding/json"
	"errors"
	"runtime"
	"slices"

	"github.com/QuincySx/Alva/integration/engine"
)

type processDriver struct {
	name, binary, profileEnv     string
	transports                   []string
	nativeTransports             []string
	accountLabel                 string
	composeNative                func([]string, map[string]string, bool) map[string]string
	verifyNative                 func(map[string]string, string, bool) error
	privateEnv                   func(*Adapter) (map[string]string, error)
	encodePrompt                 func(string) ([]byte, error)
	supportsPrompt, acceptsFiles bool
	args                         func(*Adapter, engine.Request, string, []string) ([]string, error)
	mapFrame                     func(*mapper, string, map[string]json.RawMessage) ([]engine.Event, error)
}

func (d processDriver) native(c Config, inherited []string) (map[string]string, error) {
	if !slices.Contains(d.nativeTransports, c.Transport) || c.CLIConfigDirectory == "" {
		return nil, errors.New("native profile requires its approved home profile directory and transport")
	}
	windows := runtime.GOOS == "windows"
	env := d.composeNative(inherited, c.Env, windows)
	if err := d.verifyNative(env, c.CLIConfigDirectory, windows); err != nil {
		return nil, err
	}
	return env, nil
}

var processDrivers = map[string]processDriver{"codex": codexDriver, "claude": claudeDriver, "pi": piDriver, "antigravity-cli": agyCLIDriver, "antigravity": agyACPDriver}
