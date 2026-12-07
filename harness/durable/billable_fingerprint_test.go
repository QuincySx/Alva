package durable

import (
	"encoding/json"
	"testing"

	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

func TestApprovalBindingOfNonBillableEffectMatchesTheOldShape(t *testing.T) {
	type oldEffect struct {
		Kind        abi.EffectKind
		Description string
		Resources   []abi.ResourceClaim
	}
	type oldBinding struct {
		SessionID, ToolName, ArgumentsSHA256, InputSummary string
		Effect                                             oldEffect
	}
	claims := []abi.ResourceClaim{{Resource: "/w/a", Access: abi.AccessWrite}}
	oldJSON, _ := json.Marshal(oldBinding{"s", "t", "h", "i", oldEffect{abi.EffectWrite, "d", claims}})
	newJSON, _ := json.Marshal(approvalBinding{SessionID: "s", ToolName: "t", ArgumentsSHA256: "h", InputSummary: "i", Effect: abi.Effect{Kind: abi.EffectWrite, Description: "d", Resources: claims}})
	if string(oldJSON) != string(newJSON) {
		t.Fatalf("fingerprint input changed:\nold %s\nnew %s", oldJSON, newJSON)
	}
	billable, _ := json.Marshal(approvalBinding{SessionID: "s", ToolName: "t", ArgumentsSHA256: "h", InputSummary: "i", Effect: abi.Effect{Kind: abi.EffectWrite, Billable: true}})
	if string(billable) == string(newJSON) {
		t.Fatal("a billable effect must bind differently")
	}
}
