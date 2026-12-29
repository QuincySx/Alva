package workbench

import (
	"path/filepath"
	"sort"
	"strings"
)

// ListeningPort describes a local listening TCP socket discovered on the host.
type ListeningPort struct {
	Port        int    `json:"port"`
	PID         int    `json:"pid"`
	ProcessName string `json:"processName"`
	CWD         string `json:"cwd,omitempty"`
	CommandLine string `json:"commandLine,omitempty"`
	TerminalWT  string `json:"terminalWorktree,omitempty"`
	URL         string `json:"url,omitempty"`
}

// PortAttributionConfidence ranks how strongly a listening port matches a worktree.
type PortAttributionConfidence string

const (
	PortConfidenceCWD      PortAttributionConfidence = "cwd"
	PortConfidenceCommand  PortAttributionConfidence = "command"
	PortConfidenceTerminal PortAttributionConfidence = "terminal"
)

// AttributedPort binds a ListeningPort to a specific Worktree path.
type AttributedPort struct {
	ListeningPort
	WorktreePath string                    `json:"worktreePath"`
	Confidence   PortAttributionConfidence `json:"confidence"`
}

// IsContainerDaemon reports whether a process looks like a shared container
// runtime (Docker/Colima/OrbStack/Podman) that must NOT be misattributed via
// terminal fallback (preventing users from accidentally stopping the whole daemon).
func IsContainerDaemon(processName, commandLine string) bool {
	s := strings.ToLower(processName + " " + commandLine)
	for _, marker := range []string{"dockerd", "containerd", "com.docker", "colima", "orbstack", "limactl", "podman"} {
		if strings.Contains(s, marker) {
			return true
		}
	}
	return false
}

// AttributePortsToWorktrees executes 3-tier matching (cwd > command > terminal)
// across registered worktree paths, preferring the deepest matching path.
func AttributePortsToWorktrees(ports []ListeningPort, worktrees []string) []AttributedPort {
	cleanWTs := make([]string, 0, len(worktrees))
	for _, wt := range worktrees {
		wt = strings.TrimSpace(wt)
		if wt != "" {
			cleanWTs = append(cleanWTs, filepath.Clean(wt))
		}
	}
	// Sort longest path first so nested worktrees match before parent directories.
	sort.Slice(cleanWTs, func(i, j int) bool { return len(cleanWTs[i]) > len(cleanWTs[j]) })

	var out []AttributedPort
	for _, p := range ports {
		if wt := matchPathPrefix(p.CWD, cleanWTs); wt != "" {
			out = append(out, AttributedPort{ListeningPort: p, WorktreePath: wt, Confidence: PortConfidenceCWD})
			continue
		}
		if wt := matchCommandPath(p.CommandLine, cleanWTs); wt != "" {
			out = append(out, AttributedPort{ListeningPort: p, WorktreePath: wt, Confidence: PortConfidenceCommand})
			continue
		}
		if !IsContainerDaemon(p.ProcessName, p.CommandLine) {
			if wt := matchPathPrefix(p.TerminalWT, cleanWTs); wt != "" {
				out = append(out, AttributedPort{ListeningPort: p, WorktreePath: wt, Confidence: PortConfidenceTerminal})
			}
		}
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].WorktreePath != out[j].WorktreePath {
			return out[i].WorktreePath < out[j].WorktreePath
		}
		return out[i].Port < out[j].Port
	})
	return out
}

func matchPathPrefix(candidate string, sortedWorktrees []string) string {
	candidate = strings.TrimSpace(candidate)
	if candidate == "" {
		return ""
	}
	clean := filepath.Clean(candidate)
	for _, wt := range sortedWorktrees {
		if clean == wt || strings.HasPrefix(clean, wt+string(filepath.Separator)) {
			return wt
		}
	}
	return ""
}

func matchCommandPath(cmd string, sortedWorktrees []string) string {
	cmd = strings.TrimSpace(cmd)
	if cmd == "" {
		return ""
	}
	for _, wt := range sortedWorktrees {
		if strings.Contains(cmd, wt) {
			return wt
		}
	}
	return ""
}
