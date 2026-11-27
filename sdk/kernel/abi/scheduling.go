// INPUT: errors, path, runtime, strings
// OUTPUT: NormalizeResource, SchedulingConflicts
// POS: [L1 kernel contracts] Pure lexical resource identity and reader/writer conflict vocabulary without filesystem authorization.
package abi

import (
	"errors"
	"path"
	"runtime"
	"strings"
)

func (scheduling Scheduling) Validate() error {
	switch scheduling.ExecutionMode {
	case "", Parallel, SerialGlobal, Coordinator:
	default:
		return errors.New("unknown tool execution mode")
	}
	for _, claim := range scheduling.Resources {
		if claim.Resource == "" || (claim.Access != AccessRead && claim.Access != AccessWrite) {
			return errors.New("invalid tool resource claim")
		}
	}
	return nil
}

func isASCIIAlpha(b byte) bool {
	return (b >= 'a' && b <= 'z') || (b >= 'A' && b <= 'Z')
}

func hasWindowsDrive(s string) bool {
	return len(s) >= 2 && isASCIIAlpha(s[0]) && s[1] == ':'
}

// isWindowsPath also accepts the normalized "//host" UNC form so that
// NormalizeResource stays idempotent on non-Windows hosts.
func isWindowsPath(s string) bool {
	return hasWindowsDrive(s) || strings.HasPrefix(s, `\\`) || len(s) > 2 && s[0] == '/' && s[1] == '/' && s[2] != '/'
}

func normalizeWindowsPath(s string) string {
	s = strings.ReplaceAll(s, `\`, "/")
	if hasWindowsDrive(s) && s[0] >= 'a' && s[0] <= 'z' {
		s = strings.ToUpper(s[:1]) + s[1:]
	}
	return s
}

func isAbsResource(resource string, windows bool) bool {
	if strings.HasPrefix(resource, "/") {
		return true
	}
	if !windows {
		return false
	}
	return hasWindowsDrive(resource) || strings.HasPrefix(resource, "//")
}

func cleanResource(resource string, windows bool) string {
	if !windows {
		return path.Clean(resource)
	}
	if strings.HasPrefix(resource, "//") {
		rest := strings.TrimLeft(resource[2:], "/")
		if rest == "" {
			return "//"
		}
		return "//" + path.Clean(rest)
	}
	if hasWindowsDrive(resource) {
		if len(resource) >= 3 && resource[2] == '/' {
			return resource[:2] + path.Clean(resource[2:])
		}
		if len(resource) == 2 {
			return resource
		}
		return resource[:2] + path.Clean(resource[2:])
	}
	return path.Clean(resource)
}

func NormalizeResource(resource, workspace string) string {
	if strings.Contains(resource, "://") {
		return resource
	}
	windows := runtime.GOOS == "windows" || isWindowsPath(resource) || isWindowsPath(workspace)
	if windows {
		resource = normalizeWindowsPath(resource)
		workspace = normalizeWindowsPath(workspace)
	}
	if workspace != "" && !isAbsResource(resource, windows) {
		if strings.HasSuffix(workspace, "/") {
			resource = workspace + resource
		} else {
			resource = workspace + "/" + resource
		}
	}
	return cleanResource(resource, windows)
}
func SchedulingConflicts(left, right Scheduling, workspace string) bool {
	if left.Validate() != nil || right.Validate() != nil {
		return true
	}
	if left.ExecutionMode == SerialGlobal || right.ExecutionMode == SerialGlobal {
		return true
	}
	for _, a := range left.Resources {
		for _, b := range right.Resources {
			if NormalizeResource(a.Resource, workspace) == NormalizeResource(b.Resource, workspace) && (a.Access == AccessWrite || b.Access == AccessWrite) {
				return true
			}
		}
	}
	return false
}
