package workbench

import "testing"

func TestAttributePortsToWorktreesExcludesContainerDaemons(t *testing.T) {
	wts := []string{"/repo", "/repo/wt-feature"}
	ports := []ListeningPort{
		{Port: 5173, PID: 10, ProcessName: "vite", CWD: "/repo/wt-feature/web"},
		{Port: 8080, PID: 11, ProcessName: "go", CommandLine: "go run /repo/cmd/server"},
		{Port: 3000, PID: 12, ProcessName: "node", TerminalWT: "/repo/wt-feature"},
		{Port: 5432, PID: 13, ProcessName: "com.docker.backend", TerminalWT: "/repo/wt-feature"},
	}

	got := AttributePortsToWorktrees(ports, wts)
	if len(got) != 3 {
		t.Fatalf("expected 3 attributed ports (excluding docker), got %+v", got)
	}
	if got[0].Port != 8080 || got[0].WorktreePath != "/repo" || got[0].Confidence != PortConfidenceCommand {
		t.Fatalf("unexpected port 0: %+v", got[0])
	}
	if got[1].Port != 3000 || got[1].WorktreePath != "/repo/wt-feature" || got[1].Confidence != PortConfidenceTerminal {
		t.Fatalf("unexpected port 1: %+v", got[1])
	}
	if got[2].Port != 5173 || got[2].WorktreePath != "/repo/wt-feature" || got[2].Confidence != PortConfidenceCWD {
		t.Fatalf("unexpected port 2: %+v", got[2])
	}
}
