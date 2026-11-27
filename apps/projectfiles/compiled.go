// INPUT: A project filename and at most the first preview page of binary data.
// OUTPUT: Compiled-file preview selection and basic executable header fields.
// POS: Read-only identification for the project's byte and structure viewer.
package projectfiles

import (
	"bytes"
	"debug/elf"
	"debug/macho"
	"encoding/binary"
	"fmt"
	"path/filepath"
	"strings"
)

// IsCompiledBinary reports whether a project file should open directly in the
// byte viewer. Names choose a view; header values are only decoded from bytes.
func IsCompiledBinary(name string, data []byte) bool {
	base := strings.ToLower(filepath.Base(name))
	switch filepath.Ext(base) {
	case ".so", ".o", ".obj", ".dylib", ".a", ".lib", ".dll", ".exe", ".sys", ".elf", ".wasm", ".class", ".ipa", ".iso":
		return true
	}
	if _, version, ok := strings.Cut(base, ".so."); ok && version != "" && strings.Trim(version, "0123456789.") == "" {
		return true
	}
	return compiledKind(data[:min(len(data), FilePageBytes)]) != ""
}

func compiledKind(b []byte) string {
	switch {
	case bytes.HasPrefix(b, []byte("\x7fELF")):
		return "ELF"
	case bytes.HasPrefix(b, []byte("!<arch>\n")), bytes.HasPrefix(b, []byte("!<thin>\n")):
		return "ar"
	case bytes.HasPrefix(b, []byte("\x00asm")):
		return "WebAssembly"
	case bytes.HasPrefix(b, []byte("MZ")) && len(b) >= 64:
		offset := uint64(binary.LittleEndian.Uint32(b[60:64]))
		if offset >= 64 && offset+24 <= uint64(len(b)) && string(b[offset:offset+4]) == "PE\x00\x00" {
			return "PE"
		}
	case len(b) >= 0x8007 && string(b[0x8001:0x8006]) == "CD001" && b[0x8006] == 1:
		return "ISO 9660"
	case len(b) >= 8:
		switch binary.BigEndian.Uint32(b) {
		case 0xfeedface, 0xcefaedfe, 0xfeedfacf, 0xcffaedfe:
			return "Mach-O"
		case 0xcafebabe:
			// Java shares the big-endian fat Mach-O magic. Its next two
			// fields are the minor and major version, not an arch count.
			if binary.BigEndian.Uint16(b[6:8]) >= 45 {
				count := uint64(binary.BigEndian.Uint32(b[4:8]))
				if len(b) < 28 || count*20+8 > uint64(binary.BigEndian.Uint32(b[16:20])) ||
					binary.BigEndian.Uint32(b[24:28]) > 31 {
					return "Java class"
				}
				switch macho.Cpu(binary.BigEndian.Uint32(b[8:12])) {
				case macho.Cpu386, macho.CpuAmd64, macho.CpuArm, macho.CpuArm64, macho.CpuPpc, macho.CpuPpc64:
				default:
					return "Java class"
				}
			}
			return "Universal Mach-O"
		case 0xbebafeca, 0xcafebabf, 0xbfbafeca:
			return "Universal Mach-O"
		}
	}
	return ""
}

func inspectCompiled(b []byte) BinaryInspection {
	format := compiledKind(b)
	if format == "" {
		return BinaryInspection{}
	}
	var fields []BinaryField
	add := func(off, size int, name, value string) {
		fields = append(fields, BinaryField{Offset: off, Size: size, Name: name, Value: value})
	}
	le, be := binary.LittleEndian, binary.BigEndian
	switch format {
	case "ELF":
		if len(b) < 20 || b[4] < 1 || b[4] > 2 || b[5] < 1 || b[5] > 2 || b[6] != 1 {
			return BinaryInspection{}
		}
		var order binary.ByteOrder = le
		if b[5] == 2 {
			order = be
		}
		add(4, 1, "Class", elf.Class(b[4]).String())
		add(5, 1, "Byte order", elf.Data(b[5]).String())
		add(16, 2, "File type", elf.Type(order.Uint16(b[16:18])).String())
		add(18, 2, "Machine", elf.Machine(order.Uint16(b[18:20])).String())
	case "Mach-O":
		var order binary.ByteOrder = be
		if b[0] != 0xfe {
			order = le
		}
		if len(b) < 28 {
			return BinaryInspection{}
		}
		bits := "32-bit"
		if order.Uint32(b) == macho.Magic64 {
			if len(b) < 32 {
				return BinaryInspection{}
			}
			bits = "64-bit"
		}
		add(0, 4, "Class", bits)
		add(4, 4, "CPU", macho.Cpu(order.Uint32(b[4:8])).String())
		add(12, 4, "File type", macho.Type(order.Uint32(b[12:16])).String())
	case "Universal Mach-O":
		var order binary.ByteOrder = be
		if b[0] != 0xca {
			order = le
		}
		n := order.Uint32(b[4:8])
		if n == 0 {
			return BinaryInspection{}
		}
		fields = append(fields, binaryNumber(4, 4, "Architectures", n))
		if len(b) >= 12 {
			add(8, 4, "First CPU", macho.Cpu(order.Uint32(b[8:12])).String())
		}
	case "PE":
		off := int(le.Uint32(b[60:64]))
		cpu := le.Uint16(b[off+4:])
		label := map[uint16]string{0x14c: "i386", 0x8664: "x86-64", 0xaa64: "ARM64", 0x1c4: "ARM"}[cpu]
		if label == "" {
			label = fmt.Sprintf("0x%04X", cpu)
		}
		add(off+4, 2, "Machine", label)
		fields = append(fields, binaryNumber(off+6, 2, "Sections", uint32(le.Uint16(b[off+6:]))))
		if len(b) >= off+26 && le.Uint16(b[off+20:]) >= 2 {
			switch le.Uint16(b[off+24:]) {
			case 0x10b:
				add(off+24, 2, "Class", "PE32")
			case 0x20b:
				add(off+24, 2, "Class", "PE32+")
			}
		}
	case "Java class":
		fields = append(fields, binaryNumber(4, 2, "Minor version", uint32(be.Uint16(b[4:6]))), binaryNumber(6, 2, "Major version", uint32(be.Uint16(b[6:8]))))
	case "WebAssembly":
		if len(b) < 8 {
			return BinaryInspection{}
		}
		fields = append(fields, binaryNumber(4, 4, "Version", le.Uint32(b[4:8])))
	case "ISO 9660":
		add(0x8001, 5, "Standard identifier", "CD001")
		fields = append(fields, binaryNumber(0x8000, 1, "Descriptor type", uint32(b[0x8000])))
	case "ar":
		add(0, 8, "Archive signature", string(b[:7]))
	}
	return BinaryInspection{Format: format, Fields: fields}
}
