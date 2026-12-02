// INPUT: Saved custom workspace panel tabs
// OUTPUT: Plugin slug and payload validation regressions
// POS: [L7 Hub product test] Ensures plugin location persistence carries no file or Git payload.
package hub

import "testing"

func TestWorkspacePluginTabValidation(t *testing.T) {
	for _, kind := range []string{"plugin:notes", "plugin:abc.1-2_3"} {
		v := WorkspaceView{SessionID: "task", Active: "t", Tabs: []WorkspaceTab{{ID: "t", Kind: kind, BranchID: "b"}}}
		if err := v.Validate(); err != nil {
			t.Fatal(err)
		}
		v.Tabs[0].File = &WorkspaceFileSource{}
		if v.Validate() == nil {
			t.Fatal("plugin tab accepted a file payload")
		}
		v.Tabs[0].File = nil
		v.Tabs[0].GitDiff = &GitDiffRequest{}
		if v.Validate() == nil {
			t.Fatal("plugin tab accepted a diff payload")
		}
	}
	for _, k := range []string{"", "plugin:", "plugin:../a", "plugin:_a", "plugin:测试", "plugin:CAPS", "plugin:a/b"} {
		if ValidWorkspacePluginKind(k) {
			t.Fatal(k)
		}
	}
}
