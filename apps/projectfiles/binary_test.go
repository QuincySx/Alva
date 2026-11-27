// INPUT: Binary header fixtures with exact byte offsets and invalid or truncated variants.
// OUTPUT: Regression coverage for recognized header fields, bounds and unknown formats.
// POS: Standalone project file browser binary inspection tests.
package projectfiles

import (
	"encoding/binary"
	"hash/crc32"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestInspectBinaryHeaderFields(t *testing.T) {
	for _, test := range []struct {
		format string
		data   []byte
		want   []BinaryField
	}{
		{"PNG", pngHeader(), []BinaryField{
			{12, 4, "Image header", "IHDR"}, {16, 4, "Width", "258"}, {20, 4, "Height", "16"},
		}},
		{"GIF", []byte("GIF89a\x02\x01\x10\x00\x80\x00\x00"), []BinaryField{
			{0, 6, "Signature", "GIF89a"}, {6, 2, "Logical screen width", "258"}, {8, 2, "Logical screen height", "16"},
		}},
		{"JPEG", jpegHeader(), []BinaryField{
			{9, 2, "Start of frame", "0xFFC2"}, {14, 2, "Height", "16"}, {16, 2, "Width", "258"},
		}},
		{"WAV", wavHeader(), []BinaryField{
			{8, 4, "RIFF type", "WAVE"}, {32, 2, "Channels", "2"}, {34, 4, "Sample rate", "44100"}, {44, 2, "Bits per sample", "16"},
		}},
		{"ZIP", zipHeader(), []BinaryField{
			{4, 2, "Version needed code", "20"}, {18, 4, "Compressed size", "258"}, {22, 4, "Uncompressed size", "512"}, {30, 4, "File name", "name"},
		}},
		{"ZIP", append([]byte("PK\x05\x06"), make([]byte, 18)...), []BinaryField{
			{0, 4, "Record", "End of central directory"}, {10, 2, "Entries", "0"},
		}},
		{"GZIP", []byte("\x1f\x8b\x08\x00\x01\x00\x00\x00\x00\x03"), []BinaryField{
			{2, 1, "Compression method", "Deflate (8)"}, {4, 4, "Modified time", "1970-01-01T00:00:01Z"},
		}},
		{"PDF", []byte("%PDF-2.0\r\n"), []BinaryField{
			{5, 3, "Header version", "2.0"},
		}},
		{"SQLite", sqliteHeader(), []BinaryField{
			{16, 2, "Page size", "65536"}, {18, 1, "Write format", "2"}, {28, 4, "In-header page count", "5"}, {56, 4, "Text encoding code", "1"},
		}},
	} {
		t.Run(test.format, func(t *testing.T) {
			inspection := InspectBinary(test.data)
			if inspection.Format != test.format {
				t.Fatalf("got format %q, want %q", inspection.Format, test.format)
			}
			for _, want := range test.want {
				if !slices.Contains(inspection.Fields, want) {
					t.Errorf("missing field %+v in %+v", want, inspection.Fields)
				}
			}
			for length := 0; length <= len(test.data); length++ {
				got := InspectBinary(test.data[:length])
				if (got.Format == "") != (len(got.Fields) == 0) {
					t.Fatalf("incomplete result for %d bytes: %+v", length, got)
				}
				end := 0
				for _, field := range got.Fields {
					if field.Offset < end || field.Size <= 0 || field.Offset+field.Size > length {
						t.Fatalf("invalid field for %d bytes: %+v", length, field)
					}
					end = field.Offset + field.Size
				}
			}
		})
	}
}

func TestInspectBinaryRejectsUnverifiedHeaders(t *testing.T) {
	brokenPNG := pngHeader()
	brokenPNG[24] = 16 // Indexed color cannot use a 16-bit depth.
	binary.BigEndian.PutUint32(brokenPNG[29:], crc32.ChecksumIEEE(brokenPNG[12:29]))
	badCRC := pngHeader()
	badCRC[32] ^= 1
	badSQLite := sqliteHeader()
	binary.BigEndian.PutUint16(badSQLite[16:18], 513)
	for _, data := range [][]byte{
		nil,
		[]byte("arbitrary binary\x00\x05"),
		[]byte("\x89PNG\r\n\x1a\n"),
		brokenPNG,
		badCRC,
		[]byte("GIF89a"),
		[]byte("RIFF\x04\x00\x00\x00WEBP"),
		[]byte("\xff\xd8\xff\xe0\x00\x01"),
		[]byte("PK\x03\x04"),
		[]byte("\x1f\x8b\x08\x20\x00\x00\x00\x00\x00\xff"),
		[]byte("%PDF-1.79\n"),
		[]byte("%PDF-2.0"),
		badSQLite,
	} {
		if got := InspectBinary(data); got.Format != "" || len(got.Fields) != 0 {
			t.Errorf("unverified header %x: %+v", data, got)
		}
	}
}

func TestInspectBinaryRespectsHeaderBoundaries(t *testing.T) {
	t.Run("JPEG frames outside the inspected prefix", func(t *testing.T) {
		data := make([]byte, FilePageBytes)
		copy(data, "\xff\xd8\xff\xe0")
		binary.BigEndian.PutUint16(data[4:6], FilePageBytes-4)
		data = append(data, jpegHeader()[9:]...)
		got := InspectBinary(data)
		if got.Format != "JPEG" || len(got.Fields) != 1 || got.Fields[0].Name != "Start of image" {
			t.Fatalf("JPEG inspection crossed its byte budget: %+v", got)
		}
	})
	t.Run("WAV oversized padded chunk", func(t *testing.T) {
		data := wavHeader()
		binary.LittleEndian.PutUint32(data[4:8], 0xffffffff)
		binary.LittleEndian.PutUint32(data[16:20], 0xffffffff)
		got := InspectBinary(data)
		if got.Format != "WAV" || len(got.Fields) != 2 {
			t.Fatalf("WAV inspection crossed an incomplete chunk: %+v", got)
		}
	})
	t.Run("ZIP size sentinels and data descriptors", func(t *testing.T) {
		for _, flags := range []uint16{0, 8} {
			data := zipHeader()
			binary.LittleEndian.PutUint16(data[6:8], flags)
			if flags == 0 {
				binary.LittleEndian.PutUint32(data[18:22], 0xffffffff)
				binary.LittleEndian.PutUint32(data[22:26], 0xffffffff)
			}
			got := InspectBinary(data)
			if got.Format != "ZIP" || slices.ContainsFunc(got.Fields, func(field BinaryField) bool {
				return field.Offset == 18 || field.Offset == 22
			}) {
				t.Fatalf("ZIP inspection reported sizes stored elsewhere: %+v", got)
			}
		}
	})
}

func TestInspectBinaryZIPFileName(t *testing.T) {
	for _, test := range []struct {
		name  string
		raw   string
		flags uint16
		label string
		value string
	}{
		{"CP437", "caf\x82.txt", 0, "File name", "café.txt"},
		{"UTF-8", "資料/猫.txt", 1 << 11, "File name", "資料/猫.txt"},
		{"invalid UTF-8 and controls", "name\xff\n\u202e.txt", 1 << 11, "File name", `name\xff\n\u202e.txt`},
		{"masked", "00000001", 1 << 13, "Masked file name", "00000001"},
	} {
		t.Run(test.name, func(t *testing.T) {
			data := append(zipHeader()[:30], test.raw...)
			binary.LittleEndian.PutUint16(data[6:8], test.flags)
			binary.LittleEndian.PutUint16(data[26:28], uint16(len(test.raw)))
			want := BinaryField{Offset: 30, Size: len(test.raw), Name: test.label, Value: test.value}
			if got := InspectBinary(data); got.Format != "ZIP" || !slices.Contains(got.Fields, want) {
				t.Fatalf("missing %+v in %+v", want, got)
			}
			truncated := InspectBinary(data[:len(data)-1])
			if truncated.Format != "ZIP" || slices.ContainsFunc(truncated.Fields, func(field BinaryField) bool {
				return field.Offset >= 30
			}) {
				t.Fatalf("truncated file name reported as complete: %+v", truncated)
			}
		})
	}
}

func TestInspectBinaryZIPLongFileNameKeepsItsFullRange(t *testing.T) {
	raw := "a" + strings.Repeat("猫", 200)
	data := append(zipHeader()[:30], raw...)
	binary.LittleEndian.PutUint16(data[6:8], 1<<11)
	binary.LittleEndian.PutUint16(data[26:28], uint16(len(raw)))
	got := InspectBinary(data)
	for _, field := range got.Fields {
		if field.Name == "File name" {
			prefix, truncated := strings.CutSuffix(field.Value, "…")
			if field.Offset != 30 || field.Size != len(raw) || !truncated || len(prefix) > 120 ||
				!utf8.ValidString(prefix) || !strings.HasPrefix(raw, prefix) {
				t.Fatalf("invalid truncated file name: %+v", field)
			}
			return
		}
	}
	t.Fatalf("missing long file name: %+v", got)
}

func pngHeader() []byte {
	data := []byte("\x89PNG\r\n\x1a\n\x00\x00\x00\x0dIHDR\x00\x00\x01\x02\x00\x00\x00\x10\x08\x03\x00\x00\x00\x00\x00\x00\x00")
	binary.BigEndian.PutUint32(data[29:], crc32.ChecksumIEEE(data[12:29]))
	return data
}

func jpegHeader() []byte {
	// The APP0 payload contains marker-like bytes, followed by a fill byte
	// and the real progressive frame header.
	return []byte("\xff\xd8\xff\xe0\x00\x04\xff\xc0\xff\xff\xc2\x00\x0b\x08\x00\x10\x01\x02\x01\x01\x11\x00")
}

func wavHeader() []byte {
	return []byte("RIFF\x26\x00\x00\x00WAVEJUNK\x01\x00\x00\x00\x12\x00" +
		"fmt \x10\x00\x00\x00\x01\x00\x02\x00\x44\xac\x00\x00\x10\xb1\x02\x00\x04\x00\x10\x00")
}

func zipHeader() []byte {
	data := make([]byte, 34)
	copy(data, "PK\x03\x04")
	binary.LittleEndian.PutUint16(data[4:6], 20)
	binary.LittleEndian.PutUint16(data[8:10], 8)
	binary.LittleEndian.PutUint32(data[18:22], 258)
	binary.LittleEndian.PutUint32(data[22:26], 512)
	binary.LittleEndian.PutUint16(data[26:28], 4)
	copy(data[30:], "name")
	return data
}

func sqliteHeader() []byte {
	data := make([]byte, 100)
	copy(data, "SQLite format 3\x00")
	copy(data[16:], "\x00\x01\x02\x02\x00\x40\x20\x20")
	binary.BigEndian.PutUint32(data[28:32], 5)
	binary.BigEndian.PutUint32(data[44:48], 4)
	binary.BigEndian.PutUint32(data[56:60], 1)
	return data
}
