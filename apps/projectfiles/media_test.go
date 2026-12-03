// INPUT: Project files with valid, truncated or externally linked media containers.
// OUTPUT: Verification of local media admission, whole snapshots and independent limits.
// POS: Tests guarded playback input without starting a player.
package projectfiles

import (
	"bytes"
	"encoding/binary"
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestBrowserReadMediaVerifiesSourceAndPreservesBytes(t *testing.T) {
	b := openReadFixture(t)
	movie := append(testMovieBox("ftyp", []byte("isom\x00\x00\x00\x00isom")), testMovieBox("mdat", []byte{1, 2})...)
	localRef := testMovieBox("dref", append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, testMovieBox("url ", []byte{0, 0, 0, 1})...))
	movie = append(movie, testMovieBox("moov", testMovieBox("trak", testMovieBox("mdia", testMovieBox("minf", testMovieBox("dinf", localRef)))))...)
	for _, test := range []struct {
		kind mediaKind
		data []byte
	}{
		{mediaMP4, movie},
		{mediaWAV, wavHeader()},
		{mediaAVI, []byte("RIFF\x04\x00\x00\x00AVI ")},
		{mediaWebM, []byte("\x1a\x45\xdf\xa3\x87\x42\x82\x84webm")},
		{mediaFLAC, append([]byte("fLaC\x80\x00\x00\x22"), make([]byte, 34)...)},
		{mediaGIF, []byte("GIF89a\x02\x01\x10\x00\x80\x00\x00")},
		{mediaMP3, append([]byte("ID3\x04\x00\x00\x00\x00\x00\x00"), []byte{0xff, 0xfb, 0x90, 0x64}...)},
		{mediaAAC, []byte{0xff, 0xf1, 0x50, 0x80, 0x01, 0x1f, 0xfc, 0x49}},
	} {
		t.Run(string(test.kind), func(t *testing.T) {
			file := pinImagePreviewFixture(t, b, "extensionless", test.data)
			got, err := b.ReadMedia(t.Context(), file)
			if err != nil || !bytes.Equal(got, test.data) {
				t.Fatalf("read media = %x, err = %v", got, err)
			}
			if media := DetectFileMediaType(test.data); media != string(test.kind) || !IsPreviewMedia(file.Name, media) {
				t.Fatalf("media type = %q, want %q", media, test.kind)
			}
		})
	}
	file := pinImagePreviewFixture(t, b, "movie.mp4", movie)
	if err := os.Truncate(filepath.Join(b.directory, file.Path), 4); err != nil {
		t.Fatal(err)
	}
	if data, err := b.ReadMedia(t.Context(), file); data != nil || !errors.Is(err, ErrChanged) {
		t.Fatalf("stale pin: %x, %v", data, err)
	}
}

func TestBrowserReadMediaRejectsPlaylistsAndRemoteMovies(t *testing.T) {
	b := openReadFixture(t)
	ftyp := testMovieBox("ftyp", []byte("qt  \x00\x00\x00\x00qt  "))
	mdat := testMovieBox("mdat", []byte{1})
	external := testMovieBox("url ", []byte("\x00\x00\x00\x00https://example.com/media\x00"))
	dref := testMovieBox("dref", append([]byte{0, 0, 0, 0, 0, 0, 0, 1}, external...))
	for _, data := range [][]byte{
		[]byte("#EXTM3U\nhttps://example.com/channel\n"),
		[]byte("https://example.com/movie.mp4"),
		[]byte("ID3\x04\x00\x00\x00\x00\x00\x00#EXTM3U\nhttps://example.com/channel\n"),
		append(bytes.Clone(ftyp), testMovieBox("moov", testMovieBox("rmra", []byte{0}))...),
		append(append(bytes.Clone(ftyp), mdat...), testMovieBox("moov", testMovieBox("trak", dref))...),
	} {
		if err := ValidateVideoPreview(t.Context(), data); err == nil {
			t.Error("accepted an external or invalid video attachment")
		}
		file := pinImagePreviewFixture(t, b, "renamed.mp4", data)
		if got, err := b.ReadMedia(t.Context(), file); got != nil || err == nil {
			t.Errorf("unexpectedly accepted remote or invalid source %x with %v", got, err)
		}
	}
	if IsPreviewMedia("playlist.m3u8", "video/mp4") || IsPreviewMedia("movie.mp4", "application/vnd.apple.mpegurl") {
		t.Error("playlist incorrectly offered for playback")
	}
}

func TestIsPreviewMediaAcceptsSystemM4AMediaType(t *testing.T) {
	if !IsPreviewMedia("recording.m4a", "audio/mp4a-latm") {
		t.Fatal("system M4A media type was not offered for playback")
	}
}

func TestBrowserReadMediaEnforcesFormatByteLimits(t *testing.T) {
	b := openReadFixture(t)
	for _, test := range []struct {
		name   string
		header []byte
		size   int64
	}{
		{"large.mp4", nil, MaxMediaPreviewBytes + 1},
		{"large.gif", []byte("GIF89a\x02\x01\x10\x00\x80\x00\x00"), maxImageSourceBytes + 1},
	} {
		file := pinImagePreviewFixture(t, b, test.name, test.header)
		if err := os.Truncate(filepath.Join(b.directory, file.Path), test.size); err != nil {
			t.Fatal(err)
		}
		file, err := b.Pin(t.Context(), file.Path)
		if err != nil {
			t.Fatal(err)
		}
		if got, err := b.ReadMedia(t.Context(), file); got != nil || !errors.Is(err, ErrMediaPreviewLimit) {
			t.Fatalf("oversized %s: %d bytes, %v", file.Path, len(got), err)
		}
	}
}

func testMovieBox(kind string, body []byte) []byte {
	data := make([]byte, 8+len(body))
	binary.BigEndian.PutUint32(data[:4], uint32(len(data)))
	copy(data[4:8], kind)
	copy(data[8:], body)
	return data
}
