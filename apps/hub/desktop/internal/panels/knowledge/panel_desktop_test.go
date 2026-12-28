//go:build desktop

package knowledge

import (
	"context"
	"testing"
)

func TestWorkspaceChangeDiscardsEditorAndInvalidatesPendingReads(t *testing.T) {
	list, cancelList := context.WithCancel(t.Context())
	read, cancelRead := context.WithCancel(t.Context())
	defer cancelList()
	defer cancelRead()
	s := panelState{root: "first", listCancel: cancelList, readCancel: cancelRead, loadingList: true, loadingRead: true, editing: true, editContent: "first note", selectedPath: "old.md", query: "query"}
	s.resetWorkspace("second")
	if list.Err() == nil || read.Err() == nil || s.listGen == 0 || s.readGen == 0 || s.searchGen == 0 || s.writeGen == 0 {
		t.Fatal("previous operations still active")
	}
	if s.loadingRead || s.loadingList || s.editing || s.editContent != "" || s.query != "" || s.selectedPath != "" || s.root != "second" {
		t.Fatal("workspace retained previous editor state")
	}
}
