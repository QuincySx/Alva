package coding

import (
	"github.com/QuincySx/Alva/extension/ptc"
	"github.com/QuincySx/Alva/extension/toolcalling"
	"github.com/QuincySx/Alva/harness"
	"github.com/QuincySx/Alva/sdk/agent/security"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// Calls is selected by the root application. Neither the model nor project
// files can enable script execution or change the tool dialect.
type Calls struct {
	Format string
	PTC    bool
}

func (c Calls) Validate() error { return toolcalling.Format(c.Format).Validate() }
func (c Calls) Install(b *harness.Builder, guard *security.Guard, files []abi.Tool) error {
	if err := c.Validate(); err != nil {
		return err
	}
	if c.PTC && len(files) > 0 {
		var reads []abi.Tool
		for _, t := range files {
			switch t.Name() {
			case "read", "list_directory", "search_files", "find_files":
				reads = append(reads, t)
			}
		}
		if len(reads) > 0 {
			script := ptc.New(guard, reads)
			b.Tool(script).Middleware(script, 8000)
		}
	}
	if f := toolcalling.Format(c.Format); f != "" && f != toolcalling.Native {
		b.Middleware(f, 9000)
	}
	return nil
}
