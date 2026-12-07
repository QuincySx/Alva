package product

import (
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func TestTeamToolDeclaresMutationsBillable(t *testing.T) {
	t.Parallel()
	tool := &TeamTool{}
	for _, action := range []string{"add", "assign", "stop", "remove"} {
		effect := tool.DescribeEffect(wire.ToolCall{ID: "c", Name: "hub_team", Arguments: []byte(`{"action":"` + action + `"}`)})
		if !effect.Billable || effect.Kind == abi.EffectRead {
			t.Fatalf("%s must be a billable non-read effect: %+v", action, effect)
		}
	}
	if effect := tool.DescribeEffect(wire.ToolCall{ID: "c", Name: "hub_team", Arguments: []byte(`{"action":"list"}`)}); effect.Billable || effect.Kind != abi.EffectRead {
		t.Fatalf("a read must not be billable: %+v", effect)
	}
}
