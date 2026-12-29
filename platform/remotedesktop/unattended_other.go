//go:build !darwin

package remotedesktop

import "errors"

func platformProbeHostPowerState() HostPowerState {
	return EvaluateHostPowerAdvice(true, false, false, false)
}

func platformLockScreenImmediate() error {
	return errors.New("screen lock is only implemented on darwin")
}

func platformSpawnVirtualDisplay(_ VirtualDisplaySpec) (uint32, func(), error) {
	return 0, nil, errors.New("virtual display is only implemented on darwin")
}
