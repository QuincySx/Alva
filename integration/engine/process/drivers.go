// INPUT: Protocol-specific process implementations
// OUTPUT: Closed table of the built-in subprocess drivers
// POS: [integration / engine] Selects argv and frame translation without sharing vendor protocol assumptions.
package process

import (
	"encoding/json"
	"github.com/QuincySx/Alva/integration/engine"
)

type processDriver struct {
	name, binary, profileEnv string
	args                     func(*Adapter, engine.Request, string, []string) ([]string, error)
	mapFrame                 func(*mapper, string, map[string]json.RawMessage) ([]engine.Event, error)
}

var processDrivers = map[string]processDriver{"codex": codexDriver, "claude": claudeDriver, "pi": piDriver, "antigravity-cli": agyCLIDriver, "antigravity": agyACPDriver}
