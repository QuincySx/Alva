//go:build darwin

package process

import (
	"fmt"
	"os"
	"strings"
)

// sandboxExecPath is the fixed system path to macOS Seatbelt's sandbox-exec.
// Overridden only in white-box unit tests.
var sandboxExecPath = "/usr/bin/sandbox-exec"

var seatbeltSafeWriteDevices = []string{
	"/dev/null",
	"/dev/tty",
	"/dev/dtracehelper",
	"/dev/zero",
	"/dev/stdout",
	"/dev/stderr",
}

func sandboxExecAvailable(path string) bool {
	info, err := os.Stat(path)
	return err == nil && info.Mode().IsRegular() && info.Mode().Perm()&0111 != 0
}

// SandboxEffective reports whether policy will actually be enforced by the OS
// sandbox backend on this host.
func SandboxEffective(policy *SandboxPolicy) bool {
	return policy != nil && policy.Validate() == nil && sandboxExecAvailable(sandboxExecPath)
}

func wrapSandbox(policy *SandboxPolicy, command string, args []string) (string, []string, error) {
	if policy == nil {
		return command, args, nil
	}
	if err := policy.Validate(); err != nil {
		return "", nil, err
	}
	if !sandboxExecAvailable(sandboxExecPath) {
		if policy.FallbackIfUnavailable {
			return command, args, nil
		}
		return "", nil, fmt.Errorf("%w: %s is unavailable", ErrSandboxUnsupported, sandboxExecPath)
	}
	profile, err := buildSeatbeltProfile(policy)
	if err != nil {
		return "", nil, err
	}
	wrapped := make([]string, 0, len(args)+4)
	wrapped = append(wrapped, "-p", profile, "--", command)
	wrapped = append(wrapped, args...)
	return sandboxExecPath, wrapped, nil
}

func buildSeatbeltProfile(policy *SandboxPolicy) (string, error) {
	if err := policy.Validate(); err != nil {
		return "", err
	}
	writable := make([]string, 0, 8+len(policy.WritableDirs)*2)
	seenWritable := map[string]bool{}
	addWritable := func(raw string) error {
		paths, err := expandSandboxPaths(raw)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidSandboxPolicy, err)
		}
		for _, p := range paths {
			if !seenWritable[p] {
				seenWritable[p] = true
				writable = append(writable, p)
			}
		}
		return nil
	}

	if err := addWritable(policy.WorkspaceDir); err != nil {
		return "", err
	}
	for _, dir := range policy.WritableDirs {
		if err := addWritable(dir); err != nil {
			return "", err
		}
	}
	for _, sysTmp := range []string{"/private/tmp", "/tmp"} {
		if !seenWritable[sysTmp] {
			seenWritable[sysTmp] = true
			writable = append(writable, sysTmp)
		}
	}
	if tmpDir := os.TempDir(); tmpDir != "" {
		if paths, err := expandSandboxPaths(tmpDir); err == nil {
			for _, p := range paths {
				if !seenWritable[p] {
					seenWritable[p] = true
					writable = append(writable, p)
				}
			}
		}
	}

	denyReads := make([]string, 0, len(policy.DenyReadDirs)*2)
	seenDeny := map[string]bool{}
	for _, raw := range policy.DenyReadDirs {
		paths, err := expandSandboxPaths(raw)
		if err != nil {
			return "", fmt.Errorf("%w: %w", ErrInvalidSandboxPolicy, err)
		}
		for _, p := range paths {
			if !seenDeny[p] {
				seenDeny[p] = true
				denyReads = append(denyReads, p)
			}
		}
	}

	var b strings.Builder
	b.WriteString("(version 1)\n")
	b.WriteString("(allow default)\n")
	b.WriteString("(deny file-write*)\n")
	b.WriteString("(allow file-write*\n")
	for _, p := range writable {
		b.WriteString("  (subpath ")
		b.WriteString(quoteSBPL(p))
		b.WriteString(")\n")
	}
	for _, dev := range seatbeltSafeWriteDevices {
		b.WriteString("  (literal ")
		b.WriteString(quoteSBPL(dev))
		b.WriteString(")\n")
	}
	b.WriteString(")\n")

	if len(denyReads) > 0 {
		writeDenyRule := func(op string) {
			b.WriteString("(deny ")
			b.WriteString(op)
			b.WriteString("\n")
			for _, p := range denyReads {
				q := quoteSBPL(p)
				b.WriteString("  (literal ")
				b.WriteString(q)
				b.WriteString(")\n")
				b.WriteString("  (subpath ")
				b.WriteString(q)
				b.WriteString(")\n")
			}
			b.WriteString(")\n")
		}
		// Seatbelt uses last-matching-rule-wins: emit denies after
		// (allow file-write* ...) so an ancestor WorkspaceDir (e.g. $HOME)
		// cannot overwrite or rename protected credential directories, and
		// deny AF_UNIX connect/bind on protected sockets even when
		// AllowNetwork is true.
		writeDenyRule("file-read*")
		writeDenyRule("file-write*")
		writeDenyRule("network-outbound")
		writeDenyRule("network-bind")
	}

	if !policy.AllowNetwork {
		b.WriteString("(deny network*)\n")
	}
	return b.String(), nil
}

// quoteSBPL encodes an already-validated path (no control chars, valid UTF-8)
// as a TinyScheme/SBPL string literal.
func quoteSBPL(s string) string {
	var b strings.Builder
	b.Grow(len(s) + 2)
	b.WriteByte('"')
	for i := 0; i < len(s); i++ {
		switch s[i] {
		case '\\', '"':
			b.WriteByte('\\')
			b.WriteByte(s[i])
		default:
			b.WriteByte(s[i])
		}
	}
	b.WriteByte('"')
	return b.String()
}
