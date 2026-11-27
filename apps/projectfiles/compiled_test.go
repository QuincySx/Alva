// INPUT: Compiled file prefixes, architecture markers, ambiguous CAFEBABE signatures and disk descriptors.
// OUTPUT: Tests for the default compiled preview and absolute byte ranges of header fields.
// POS: Verifies read-only compiled format selection independently of the UI.
package projectfiles

import (
	"encoding/binary"
	"testing"
)

func TestCompiledPreviewSelectionAndHeaders(t *testing.T) {
	elf := make([]byte, 64)
	copy(elf, "\x7fELF\x02\x01\x01")
	binary.LittleEndian.PutUint16(elf[16:], 3)
	binary.LittleEndian.PutUint16(elf[18:], 62)
	mach := make([]byte, 32)
	copy(mach, "\xcf\xfa\xed\xfe\x0c\x00\x00\x01")
	pe := make([]byte, 128)
	copy(pe, "MZ")
	binary.LittleEndian.PutUint32(pe[60:], 64)
	copy(pe[64:], "PE\x00\x00\x64\x86")
	universal := make([]byte, 28)
	copy(universal, "\xca\xfe\xba\xbe\x00\x00\x00\x01\x01\x00\x00\x0c")
	iso := make([]byte, 0x8007)
	copy(iso[0x8000:], "\x01CD001\x01")
	for _, sample := range []struct {
		format string
		data   []byte
		off    int
		value  string
	}{
		{"ELF", elf, 18, "EM_X86_64"}, {"Mach-O", mach, 4, "CpuArm64"}, {"Universal Mach-O", universal, 4, "1"},
		{"Java class", []byte("\xca\xfe\xba\xbe\x00\x00\x00\x41"), 6, "65"}, {"PE", pe, 68, "x86-64"},
		{"WebAssembly", []byte("\x00asm\x01\x00\x00\x00"), 4, "1"}, {"ISO 9660", iso, 0x8001, "CD001"},
	} {
		x := InspectBinary(sample.data)
		if x.Format != sample.format || !IsCompiledBinary("unnamed", sample.data) {
			t.Fatalf("want %s, got %+v", sample.format, x)
		}
		found := false
		for _, f := range x.Fields {
			if f.Offset == sample.off && f.Value == sample.value {
				found = true
			}
			if f.Offset < 0 || f.Size < 1 || f.Offset+f.Size > len(sample.data) {
				t.Fatal("invalid field", f)
			}
		}
		if !found {
			t.Fatalf("missing %d=%s in %+v", sample.off, sample.value, x)
		}
	}
	for _, name := range []string{"libtest.so.1.2", "widget.dylib", "module.obj", "archive.iso", "app.ipa"} {
		if !IsCompiledBinary(name, nil) || !IsBinary(name, "", nil) {
			t.Error("missed", name)
		}
	}
	for _, name := range []string{"libtest.so.go", "example.png", "file.wav", "post.md"} {
		if IsCompiledBinary(name, nil) {
			t.Error("unexpected compiled view", name)
		}
	}
	for _, bad := range [][]byte{{0x7f, 'E', 'L', 'F'}, []byte("MZ"), []byte("\x00asm"), []byte("\xcf\xfa\xed\xfe\x00\x00\x00\x00")} {
		if x := InspectBinary(bad); x.Format != "" {
			t.Fatal("decoded incomplete header", x)
		}
	}
}
