// INPUT: Model-produced fenced media JSON
// OUTPUT: Allowed selection forms and strict parsing regressions
// POS: [L7 Hub product test] Rejects ambiguous, remote and unsafe media selections.
package product

import (
	"strings"
	"testing"
)

func TestParseMediaBlock(t *testing.T) {
	id := strings.Repeat("a", 32)
	for _, k := range []string{"image", "gif", "audio", "video"} {
		if _, err := ParseMediaBlock(`{"kind":"` + k + `","path":"音频/a.wav"}`); err != nil {
			t.Fatal(err)
		}
	}
	for _, prefix := range []string{"alva-artifact://", "alva://artifact/"} {
		m, err := ParseMediaBlock(`{"kind":"image","uri":"` + prefix + id + `"}`)
		if err != nil || m.URI != "alva-artifact://"+id {
			t.Fatal(m, err)
		}
	}
	for _, s := range []string{`"path":"https://example.test/x"`, `"uri":"https://example.test/x"`, `"path":"../a"`, `"path":".git/config"`, `"path":"a","path":"b"`, `"path":"a","uri":"alva://artifact/x"`, `"path":"a","script":"x"`, `"path":"a","alt":"\u202e"`, `"uri":null`, `"path":"/etc/foo"`, `"path":"x","title":"` + strings.Repeat("x", 8192) + `"`} {
		if _, err := ParseMediaBlock(`{"kind":"image",` + s + `}`); err == nil {
			t.Fatal(s)
		}
	}
	if len(DataBlockInstructions) >= 4096 {
		t.Fatal("external engine instruction budget exceeded")
	}
}
