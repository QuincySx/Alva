//go:build !darwin

package process

import "errors"

func (p *Process) MemoryBytes() (uint64, error) {
	return 0, errors.New("owned process memory observation is unsupported on this platform")
}
