// INPUT: Untrusted bytes starting at the first byte of a file.
// OUTPUT: A detected BinaryInspection and displayable BinaryField values with byte ranges.
// POS: Read-only bounded header inspection for the standalone project file browser.
package projectfiles

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"hash/crc32"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// BinaryInspection describes a recognized file header. The zero value means
// the available bytes do not identify a supported header.
type BinaryInspection struct {
	Format string
	Fields []BinaryField
}

// BinaryField describes a value stored in a byte range starting at Offset
// relative to the first byte of the file.
type BinaryField struct {
	Offset int
	Size   int
	Name   string
	Value  string
}

// InspectBinary inspects at most FilePageBytes from the start of a file. It
// reports fields from the bytes supplied and does not decode the file body.
func InspectBinary(data []byte) BinaryInspection {
	data = data[:min(len(data), FilePageBytes)]
	switch {
	case bytes.HasPrefix(data, []byte("\x89PNG\r\n\x1a\n")):
		return inspectPNG(data)
	case bytes.HasPrefix(data, []byte("GIF87a")), bytes.HasPrefix(data, []byte("GIF89a")):
		return inspectGIF(data)
	case bytes.HasPrefix(data, []byte("\xff\xd8\xff")):
		return inspectJPEG(data)
	case bytes.HasPrefix(data, []byte("RIFF")):
		return inspectWAV(data)
	case bytes.HasPrefix(data, []byte("PK\x03\x04")), bytes.HasPrefix(data, []byte("PK\x05\x06")):
		return inspectZIP(data)
	case bytes.HasPrefix(data, []byte("\x1f\x8b")):
		return inspectGZIP(data)
	case bytes.HasPrefix(data, []byte("%PDF-")):
		return inspectPDF(data)
	case bytes.HasPrefix(data, []byte("SQLite format 3\x00")):
		return inspectSQLite(data)
	default:
		return inspectCompiled(data)
	}
}

func inspectPNG(data []byte) BinaryInspection {
	be := binary.BigEndian
	if len(data) < 33 || be.Uint32(data[8:12]) != 13 || string(data[12:16]) != "IHDR" ||
		crc32.ChecksumIEEE(data[12:29]) != be.Uint32(data[29:33]) {
		return BinaryInspection{}
	}
	width, height := be.Uint32(data[16:20]), be.Uint32(data[20:24])
	depth, color := data[24], data[25]
	if width == 0 || width > 0x7fffffff || height == 0 || height > 0x7fffffff ||
		!validPNGColor(depth, color) || data[26] != 0 || data[27] != 0 || data[28] > 1 {
		return BinaryInspection{}
	}
	return BinaryInspection{Format: "PNG", Fields: []BinaryField{
		{Offset: 0, Size: 8, Name: "Signature", Value: "PNG"},
		{Offset: 12, Size: 4, Name: "Image header", Value: "IHDR"},
		binaryNumber(16, 4, "Width", width),
		binaryNumber(20, 4, "Height", height),
		binaryNumber(24, 1, "Bit depth", uint32(depth)),
		binaryNumber(25, 1, "Color type", uint32(color)),
		binaryNumber(28, 1, "Interlace method", uint32(data[28])),
	}}
}

func validPNGColor(depth, color byte) bool {
	switch color {
	case 0:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8 || depth == 16
	case 2, 4, 6:
		return depth == 8 || depth == 16
	case 3:
		return depth == 1 || depth == 2 || depth == 4 || depth == 8
	default:
		return false
	}
}

func inspectGIF(data []byte) BinaryInspection {
	if len(data) < 13 {
		return BinaryInspection{}
	}
	width, height := binary.LittleEndian.Uint16(data[6:8]), binary.LittleEndian.Uint16(data[8:10])
	if width == 0 || height == 0 {
		return BinaryInspection{}
	}
	return BinaryInspection{Format: "GIF", Fields: []BinaryField{
		{Offset: 0, Size: 6, Name: "Signature", Value: string(data[:6])},
		binaryNumber(6, 2, "Logical screen width", uint32(width)),
		binaryNumber(8, 2, "Logical screen height", uint32(height)),
		{Offset: 10, Size: 1, Name: "Screen flags", Value: fmt.Sprintf("0x%02X", data[10])},
	}}
}

func inspectJPEG(data []byte) BinaryInspection {
	var inspection BinaryInspection
	for at := 2; at < len(data) && data[at] == 0xff; {
		for at < len(data) && data[at] == 0xff {
			at++
		}
		if at == len(data) {
			break
		}
		marker := data[at]
		at++
		// Only length-prefixed header segments belong here. Standalone and
		// scan markers end inspection before entropy-coded bytes.
		if marker < 0xc0 || marker >= 0xd0 && marker <= 0xda || len(data)-at < 2 {
			break
		}
		size := int(binary.BigEndian.Uint16(data[at : at+2]))
		if size < 2 {
			break
		}
		if inspection.Format == "" {
			inspection = BinaryInspection{Format: "JPEG", Fields: []BinaryField{
				{Offset: 0, Size: 2, Name: "Start of image", Value: "0xFFD8"},
			}}
		}
		if size > len(data)-at {
			break
		}
		switch marker {
		case 0xc0, 0xc1, 0xc2, 0xc3, 0xc5, 0xc6, 0xc7, 0xc9, 0xca, 0xcb, 0xcd, 0xce, 0xcf:
			inspection.Fields = append(inspection.Fields, jpegFrame(data[at:at+size], at, marker)...)
			return inspection
		}
		at += size
	}
	return inspection
}

func jpegFrame(segment []byte, offset int, marker byte) []BinaryField {
	if len(segment) < 8 || segment[2] < 2 || segment[2] > 16 {
		return nil
	}
	components := uint32(segment[7])
	height, width := binary.BigEndian.Uint16(segment[3:5]), binary.BigEndian.Uint16(segment[5:7])
	if components == 0 || len(segment) != 8+3*int(components) || width == 0 {
		return nil
	}
	fields := []BinaryField{
		{Offset: offset - 2, Size: 2, Name: "Start of frame", Value: fmt.Sprintf("0xFF%02X", marker)},
		binaryNumber(offset+2, 1, "Sample precision", uint32(segment[2])),
	}
	// A zero height is a placeholder for a Define Number of Lines marker.
	if height > 0 {
		fields = append(fields, binaryNumber(offset+3, 2, "Height", uint32(height)))
	}
	return append(fields, binaryNumber(offset+5, 2, "Width", uint32(width)), binaryNumber(offset+7, 1, "Components", components))
}

func inspectWAV(data []byte) BinaryInspection {
	if len(data) < 12 || string(data[8:12]) != "WAVE" {
		return BinaryInspection{}
	}
	le := binary.LittleEndian
	size := le.Uint32(data[4:8])
	if size < 4 {
		return BinaryInspection{}
	}
	inspection := BinaryInspection{Format: "WAV", Fields: []BinaryField{
		binaryNumber(4, 4, "RIFF size", size),
		{Offset: 8, Size: 4, Name: "RIFF type", Value: "WAVE"},
	}}
	end := int(min(uint64(len(data)), uint64(size)+8))
	for at := 12; end-at >= 8; {
		start := at + 8
		chunkSize := uint64(le.Uint32(data[at+4 : start]))
		padded := chunkSize + chunkSize%2
		if padded > uint64(end-start) {
			break
		}
		if string(data[at:at+4]) == "fmt " && chunkSize >= 16 {
			inspection.Fields = append(inspection.Fields,
				binaryNumber(start, 2, "Audio format", uint32(le.Uint16(data[start:start+2]))),
				binaryNumber(start+2, 2, "Channels", uint32(le.Uint16(data[start+2:start+4]))),
				binaryNumber(start+4, 4, "Sample rate", le.Uint32(data[start+4:start+8])),
				binaryNumber(start+8, 4, "Byte rate", le.Uint32(data[start+8:start+12])),
				binaryNumber(start+14, 2, "Bits per sample", uint32(le.Uint16(data[start+14:start+16]))),
			)
			break
		}
		at = start + int(padded)
	}
	return inspection
}

func inspectZIP(data []byte) BinaryInspection {
	const (
		localHeaderSize = 30
		utf8NameFlag    = 1 << 11
		maskedNameFlag  = 1 << 13
	)
	le := binary.LittleEndian
	if data[2] == 5 {
		// An archive with no entries starts directly at its end record.
		var emptyDirectory [16]byte
		if len(data) < 22 || !bytes.Equal(data[4:20], emptyDirectory[:]) {
			return BinaryInspection{}
		}
		return BinaryInspection{Format: "ZIP", Fields: []BinaryField{
			{Offset: 0, Size: 4, Name: "Record", Value: "End of central directory"},
			binaryNumber(10, 2, "Entries", 0),
			binaryNumber(20, 2, "Comment length", uint32(le.Uint16(data[20:22]))),
		}}
	}
	if len(data) < localHeaderSize {
		return BinaryInspection{}
	}
	flags := le.Uint16(data[6:8])
	inspection := BinaryInspection{Format: "ZIP", Fields: []BinaryField{
		{Offset: 0, Size: 4, Name: "Record", Value: "Local file header"},
		binaryNumber(4, 2, "Version needed code", uint32(le.Uint16(data[4:6]))),
		{Offset: 6, Size: 2, Name: "Flags", Value: fmt.Sprintf("0x%04X", flags)},
		binaryNumber(8, 2, "Compression method", uint32(le.Uint16(data[8:10]))),
	}}
	// Data-descriptor and ZIP64 entries can store their actual sizes elsewhere.
	if flags&8 == 0 {
		if compressed := le.Uint32(data[18:22]); compressed != 0xffffffff {
			inspection.Fields = append(inspection.Fields, binaryNumber(18, 4, "Compressed size", compressed))
		}
		if uncompressed := le.Uint32(data[22:26]); uncompressed != 0xffffffff {
			inspection.Fields = append(inspection.Fields, binaryNumber(22, 4, "Uncompressed size", uncompressed))
		}
	}
	nameSize := int(le.Uint16(data[26:28]))
	inspection.Fields = append(inspection.Fields, binaryNumber(26, 2, "File name length", uint32(nameSize)))
	if nameSize > 0 && nameSize <= len(data)-localHeaderSize {
		label := "File name"
		if flags&maskedNameFlag != 0 {
			label = "Masked file name"
		}
		inspection.Fields = append(inspection.Fields, BinaryField{
			Offset: localHeaderSize,
			Size:   nameSize,
			Name:   label,
			Value:  zipNameForDisplay(data[localHeaderSize:localHeaderSize+nameSize], flags&utf8NameFlag != 0),
		})
	}
	return inspection
}

// The high half of IBM Code Page 437, in byte order. ZIP uses this encoding
// when the UTF-8 flag is clear. https://www.unicode.org/Public/MAPPINGS/VENDORS/MICSFT/PC/CP437.TXT
var zipCP437 = [128]rune{
	'Ç', 'ü', 'é', 'â', 'ä', 'à', 'å', 'ç', 'ê', 'ë', 'è', 'ï', 'î', 'ì', 'Ä', 'Å',
	'É', 'æ', 'Æ', 'ô', 'ö', 'ò', 'û', 'ù', 'ÿ', 'Ö', 'Ü', '¢', '£', '¥', '₧', 'ƒ',
	'á', 'í', 'ó', 'ú', 'ñ', 'Ñ', 'ª', 'º', '¿', '⌐', '¬', '½', '¼', '¡', '«', '»',
	'░', '▒', '▓', '│', '┤', '╡', '╢', '╖', '╕', '╣', '║', '╗', '╝', '╜', '╛', '┐',
	'└', '┴', '┬', '├', '─', '┼', '╞', '╟', '╚', '╔', '╩', '╦', '╠', '═', '╬', '╧',
	'╨', '╤', '╥', '╙', '╘', '╒', '╓', '╫', '╪', '┘', '┌', '█', '▄', '▌', '▐', '▀',
	'α', 'ß', 'Γ', 'π', 'Σ', 'σ', 'µ', 'τ', 'Φ', 'Θ', 'Ω', 'δ', '∞', 'φ', 'ε', '∩',
	'≡', '±', '≥', '≤', '⌠', '⌡', '÷', '≈', '°', '∙', '·', '√', 'ⁿ', '²', '■', '\u00a0',
}

func zipNameForDisplay(raw []byte, utf8Name bool) string {
	const displayBytes = 120
	var name strings.Builder
	var scratch [12]byte
	for len(raw) > 0 {
		width := 1
		if utf8Name {
			_, width = utf8.DecodeRune(raw)
		}
		text := string(raw[:width])
		if !utf8Name && raw[0] >= utf8.RuneSelf {
			text = string(zipCP437[raw[0]-utf8.RuneSelf])
		}
		// Quoting keeps controls and invalid UTF-8 visible as escapes.
		quoted := strconv.AppendQuoteToGraphic(scratch[:0], text)
		escaped := quoted[1 : len(quoted)-1]
		if name.Len()+len(escaped) > displayBytes {
			name.WriteString("…")
			break
		}
		name.Write(escaped)
		raw = raw[width:]
	}
	return name.String()
}

func inspectGZIP(data []byte) BinaryInspection {
	if len(data) < 10 || data[2] != 8 || data[3]&0xe0 != 0 {
		return BinaryInspection{}
	}
	modified := "Unavailable"
	if seconds := binary.LittleEndian.Uint32(data[4:8]); seconds != 0 {
		modified = time.Unix(int64(seconds), 0).UTC().Format(time.RFC3339)
	}
	return BinaryInspection{Format: "GZIP", Fields: []BinaryField{
		{Offset: 0, Size: 2, Name: "Signature", Value: "GZIP"},
		{Offset: 2, Size: 1, Name: "Compression method", Value: "Deflate (8)"},
		{Offset: 3, Size: 1, Name: "Flags", Value: fmt.Sprintf("0x%02X", data[3])},
		{Offset: 4, Size: 4, Name: "Modified time", Value: modified},
		binaryNumber(9, 1, "Operating system code", uint32(data[9])),
	}}
}

func inspectPDF(data []byte) BinaryInspection {
	if len(data) < 9 || data[8] != '\n' && data[8] != '\r' {
		return BinaryInspection{}
	}
	version := data[5:8]
	if !(version[0] == '1' && version[1] == '.' && version[2] >= '0' && version[2] <= '7') && string(version) != "2.0" {
		return BinaryInspection{}
	}
	return BinaryInspection{Format: "PDF", Fields: []BinaryField{
		{Offset: 0, Size: 5, Name: "Signature", Value: "%PDF-"},
		{Offset: 5, Size: 3, Name: "Header version", Value: string(version)},
	}}
}

func inspectSQLite(data []byte) BinaryInspection {
	if len(data) < 100 || data[18] < 1 || data[18] > 2 || data[19] < 1 || data[19] > 2 ||
		data[21] != 64 || data[22] != 32 || data[23] != 32 {
		return BinaryInspection{}
	}
	be := binary.BigEndian
	pageSize := uint32(be.Uint16(data[16:18]))
	if pageSize == 1 {
		pageSize = 65536
	}
	if pageSize < 512 || pageSize&(pageSize-1) != 0 || pageSize-uint32(data[20]) < 480 {
		return BinaryInspection{}
	}
	return BinaryInspection{Format: "SQLite", Fields: []BinaryField{
		{Offset: 0, Size: 16, Name: "Signature", Value: "SQLite format 3"},
		binaryNumber(16, 2, "Page size", pageSize),
		binaryNumber(18, 1, "Write format", uint32(data[18])),
		binaryNumber(19, 1, "Read format", uint32(data[19])),
		binaryNumber(28, 4, "In-header page count", be.Uint32(data[28:32])),
		binaryNumber(44, 4, "Schema format", be.Uint32(data[44:48])),
		binaryNumber(56, 4, "Text encoding code", be.Uint32(data[56:60])),
	}}
}

func binaryNumber(offset, size int, name string, value uint32) BinaryField {
	return BinaryField{Offset: offset, Size: size, Name: name, Value: strconv.FormatUint(uint64(value), 10)}
}
