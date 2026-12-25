// Package callflags binds opt-in Alva coding capabilities to host flags.
package callflags

import (
	"flag"
	"github.com/QuincySx/Alva/harness/coding"
)

func Register(f *flag.FlagSet) *coding.Calls {
	c := new(coding.Calls)
	f.StringVar(&c.Format, "tool-format", "", "Alva tool protocol: native (default), dsml (recover complete DeepSeek calls), hermes (prompt tools)")
	f.BoolVar(&c.PTC, "ptc", false, "enable run_script for bounded isolated JavaScript with delegated workspace reads")
	return c
}
