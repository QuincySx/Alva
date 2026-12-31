//go:build !darwin

package process

import "fmt"

// SandboxEffective reports whether policy will actually be enforced by an OS
// sandbox backend on this host.
func SandboxEffective(*SandboxPolicy) bool {
	return false
}

// wrapSandbox enforces fail-closed behavior on platforms without an implemented
// OS sandbox backend, leaving a clean seam for Linux bwrap/Landlock later.
func wrapSandbox(policy *SandboxPolicy, command string, args []string) (string, []string, error) {
	if policy == nil {
		return command, args, nil
	}
	if err := policy.Validate(); err != nil {
		return "", nil, err
	}
	if policy.FallbackIfUnavailable {
		return command, args, nil
	}
	return "", nil, fmt.Errorf("%w: no OS sandbox backend implemented on this platform", ErrSandboxUnsupported)
}
