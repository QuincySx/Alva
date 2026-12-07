package product

import (
	"testing"

	"github.com/QuincySx/Alva/sdk/agent/security"
)

func TestSettledCallIDIgnoresChildSessionCalls(t *testing.T) {
	t.Parallel()
	root := security.ApprovalRequest{SessionID: "root", CallID: "c1"}
	child := security.ApprovalRequest{SessionID: "child", CallID: "c1"}
	if settledCallID(root, "root") != "c1" || settledCallID(child, "root") != "" {
		t.Fatal("a child session's call ID must not select the root's tool display")
	}
}
