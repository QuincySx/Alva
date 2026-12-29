//go:build desktop && darwin

package hubdesktop

import (
	"context"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

// scanLocalListeningPorts discovers local TCP listening ports via lsof with a
// tight timeout so the desktop status strip can attribute dev servers to active
// worktrees without ever blocking the UI thread.
func scanLocalListeningPorts(ctx context.Context) []workbench.ListeningPort {
	scanCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	out, err := exec.CommandContext(scanCtx, "lsof", "-nP", "-iTCP", "-sTCP:LISTEN", "-F", "pcn").Output()
	if err != nil || len(out) == 0 {
		return nil
	}
	var ports []workbench.ListeningPort
	var pid int
	var proc string
	seen := map[int]bool{}
	for _, line := range strings.Split(string(out), "\n") {
		if len(line) < 2 {
			continue
		}
		switch line[0] {
		case 'p':
			pid, _ = strconv.Atoi(line[1:])
			proc = ""
		case 'c':
			proc = line[1:]
		case 'n':
			addr := line[1:]
			colon := strings.LastIndexByte(addr, ':')
			if colon < 0 {
				continue
			}
			port, err := strconv.Atoi(strings.TrimSpace(addr[colon+1:]))
			if err != nil || port <= 0 || seen[port] {
				continue
			}
			seen[port] = true
			ports = append(ports, workbench.ListeningPort{
				Port:        port,
				PID:         pid,
				ProcessName: proc,
				URL:         "http://127.0.0.1:" + strconv.Itoa(port),
			})
		}
	}
	return ports
}
