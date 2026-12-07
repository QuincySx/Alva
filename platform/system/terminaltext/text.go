package terminaltext

import (
	"fmt"
	"strings"
)

func Escape(value string) string {
	var out strings.Builder
	for _, r := range value {
		if r != '\n' && r != '\t' && (r < 32 || r >= 127 && r < 160) {
			fmt.Fprintf(&out, "\\u%04x", r)
		} else {
			out.WriteRune(r)
		}
	}
	return out.String()
}
