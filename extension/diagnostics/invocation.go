// INPUT: Bounded diagnostic Tool or direct Manager call arguments and shared strict native JSON validation.
// OUTPUT: No exported symbols.
// POS: [L4 extension] Tool and direct Manager consumers agree on exact action/profile and unambiguous input.
package diagnostics

import (
	"encoding/json"
	"errors"

	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
)

type diagnosticArguments struct {
	Action    string `json:"action"`
	ProfileID string `json:"profile_id"`
	After     string `json:"after"`
}

func decodeArguments(raw json.RawMessage) (diagnosticArguments, error) {
	args, err := strictjson.DecodeObject[diagnosticArguments](raw, strictjson.DecodeOptions{
		MaxBytes:   4096,
		Required:   []string{"action"},
		RejectNull: true,
	})
	if err != nil {
		return args, err
	}
	if args.Action != "list" && args.Action != "run" || args.Action == "list" && args.ProfileID != "" || args.Action == "run" && (args.ProfileID == "" || len(args.ProfileID) > 128 || args.After != "") || len(args.After) > 128 {
		return args, errors.New("invalid explicit diagnostics action/profile")
	}
	return args, nil
}
