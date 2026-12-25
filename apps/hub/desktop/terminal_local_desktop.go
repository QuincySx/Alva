//go:build desktop

package hubdesktop

import (
	"os"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

const localTerminalSupported = workbench.LocalSupported

func (p *NativePage) openLocalTerminal() {
	p.launchTerminal(workbench.CLILaunch{})
}

func (p *NativePage) terminalDirectory() (string, error) {
	dir := p.workspaceFileCandidateDirectory()
	if dir == "" {
		return os.UserHomeDir()
	}
	return dir, nil
}
