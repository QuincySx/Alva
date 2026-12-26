//go:build !unix

package pluginexec

import "os/exec"

func acquireSharedLock(string) (func(), error) { return func() {}, nil }
func preparePluginCommand(*exec.Cmd)           {}
