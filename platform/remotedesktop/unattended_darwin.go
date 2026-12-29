//go:build darwin

package remotedesktop

import (
	"errors"
	"os/exec"
	"strings"
)

func platformProbeHostPowerState() HostPowerState {
	onAC := true
	if out, err := exec.Command("/usr/bin/pmset", "-g", "ps").Output(); err == nil {
		s := string(out)
		if strings.Contains(s, "Battery Power") {
			onAC = false
		}
	}
	clamshellClosed := false
	if out, err := exec.Command("/usr/sbin/ioreg", "-r", "-k", "AppleClamshellState", "-d", "4").Output(); err == nil {
		clamshellClosed = strings.Contains(string(out), `"AppleClamshellState" = Yes`)
	}
	screenLocked := platformIsScreenLocked()
	displayAsleep := false
	if out, err := exec.Command("/usr/sbin/ioreg", "-n", "IODisplayWrangler", "-r").Output(); err == nil {
		// CurrentPowerState < 4 indicates display sleep on Apple Silicon / macOS.
		if strings.Contains(string(out), `"CurrentPowerState"=1`) || strings.Contains(string(out), `"CurrentPowerState"=0`) {
			displayAsleep = true
		}
	}
	return EvaluateHostPowerAdvice(onAC, clamshellClosed, screenLocked, displayAsleep)
}

func platformLockScreenImmediate() error {
	// Standard macOS login-window suspend (non-invasive, user-level).
	return exec.Command("/System/Library/CoreServices/Menu Extras/User.menu/Contents/Resources/CGSession", "-suspend").Run()
}

func platformSpawnVirtualDisplay(_ VirtualDisplaySpec) (uint32, func(), error) {
	return 0, nil, errors.New("CGVirtualDisplay helper binary not yet bundled; attach signed macOS virtual-display helper to activate")
}
