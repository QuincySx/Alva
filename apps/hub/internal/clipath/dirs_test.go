//go:build !windows

package clipath

import (
	"strings"
	"testing"
)

func TestUniqueDropsRelativeAndSeparatorEntries(t *testing.T) {
	got := Unique([]string{"/a", "", "rel/bin", "~/.dotnet/tools", "/a/", "/b:c", "/c"})
	if strings.Join(got, ",") != "/a,/c" {
		t.Fatalf("unique = %q", got)
	}
}
