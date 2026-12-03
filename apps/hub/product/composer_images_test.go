// INPUT: Generated PNG, hand-built PNG headers, truncated/oversized bytes, cancelled contexts and cold catalogs.
// OUTPUT: Exact original-byte capture, strict decode rejection, dimension budgets and no session or delivery.
// POS: [L7 Hub product acceptance] Never launches a model, decoder binary, window or real user file.
package product

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/QuincySx/Alva/apps/hub"
	productstore "github.com/QuincySx/Alva/apps/hub/sqlite"
	"github.com/QuincySx/Alva/platform/system/media"
)

func generatedPNG(t *testing.T) []byte {
	t.Helper()
	picture := image.NewRGBA(image.Rect(0, 0, 12, 8))
	picture.Set(1, 1, color.RGBA{R: 7, G: 200, B: 90, A: 255})
	var out bytes.Buffer
	if err := png.Encode(&out, picture); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

// pngHeader keeps a valid IHDR CRC so rejection exercises the dimension
// budget before any pixel allocation, rather than an unrelated syntax error.
func pngHeader(t *testing.T, width, height uint32) []byte {
	t.Helper()
	raw := append([]byte(nil), generatedPNG(t)[:33]...)
	binary.BigEndian.PutUint32(raw[16:20], width)
	binary.BigEndian.PutUint32(raw[20:24], height)
	binary.BigEndian.PutUint32(raw[29:33], crc32.ChecksumIEEE(raw[12:29]))
	return raw
}

func encodedJPEG(t *testing.T) []byte {
	t.Helper()
	var out bytes.Buffer
	if err := jpeg.Encode(&out, image.NewRGBA(image.Rect(0, 0, 1, 1)), nil); err != nil {
		t.Fatal(err)
	}
	return out.Bytes()
}

func TestCaptureComposerImageKeepsExactPastedPNGBytes(t *testing.T) {
	s, requests := fixture(t)
	scope := hub.ComposerDraftScope{Kind: "home", ID: "pasted-image"}
	data := generatedPNG(t)
	f, err := s.CaptureComposerImage(t.Context(), scope, data)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(data)
	if f.Name != "pasted-image.png" || f.MediaType != "image/png" || f.Text || f.Bytes != int64(len(data)) {
		t.Fatal("pasted PNG identity is wrong", f)
	}
	if f.SHA256 != hex.EncodeToString(digest[:]) || len(f.ChunkSHA256) != 1 || f.TextKey != "" {
		t.Fatal("pasted PNG original hash or derivative handling is wrong", f)
	}
	if !strings.Contains(f.Processing, "no text derivative, OCR") || !strings.Contains(f.Processing, "Original bytes retained") {
		t.Fatal("pasted PNG processing receipt is not honest", f.Processing)
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("pasting an image executed something", len(requests))
	}
	selection := SelectedComposerFile(f)
	path, err := s.ComposerFilePrivatePath(t.Context(), selection, false)
	if err != nil || f.SourcePath != path {
		t.Fatal("pasted PNG was not its retained private original", f, path, err)
	}
	stored, err := os.ReadFile(path)
	if err != nil || !bytes.Equal(stored, data) {
		t.Fatal("private original bytes differ from the pasted PNG", err)
	}
	if _, err = os.Stat(filepath.Join(filepath.Dir(path), "extracted.txt")); !os.IsNotExist(err) {
		t.Fatal("a PNG text derivative was created", err)
	}
	page, err := s.ReadComposerFile(t.Context(), selection, false, 0, 64<<10)
	if err != nil || !bytes.Equal(page.Data, data) || page.Info.SHA256 != f.SHA256 {
		t.Fatal("authenticated read-back differs", err)
	}
	manifests, input, err := s.PrepareComposerFileContext(t.Context(), []ComposerFileSelection{selection}, 16<<10)
	if err != nil || len(manifests) != 1 || manifests[0].InlineText != "" || manifests[0].TextReference != nil {
		t.Fatal("PNG original bytes were inlined as text", manifests, err)
	}
	if !strings.Contains(input, "no text derivative, OCR") || !strings.Contains(input, "Original bytes retained") {
		t.Fatal("manifest lost the capture receipt")
	}
	if _, err = s.ComposerFileRecord(t.Context(), ComposerFileSelection{Scope: hub.ComposerDraftScope{Kind: "home", ID: "other-draft"}, ID: f.ID, SHA256: f.SHA256}); err == nil {
		t.Fatal("another draft scope read the pasted PNG")
	}

	store := s.Store.(*productstore.Store)
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := productstore.Open(t.Context(), filepath.Join(s.DataDirectory, "product"))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	cold := &HubService{Store: reopened, DataDirectory: s.DataDirectory}
	coldFile, err := cold.ComposerFileRecord(t.Context(), selection)
	if err != nil || coldFile.SHA256 != f.SHA256 || coldFile.MediaType != "image/png" || !strings.HasPrefix(coldFile.ID, "file-") {
		t.Fatal("pasted PNG catalog entry did not survive a cold reopen", err)
	}
	coldPage, err := cold.ReadComposerFile(t.Context(), selection, false, 0, 64<<10)
	if err != nil || !bytes.Equal(coldPage.Data, data) {
		t.Fatal("cold read-back differs from the pasted PNG", err)
	}
	coldPath, err := cold.ComposerFilePrivatePath(t.Context(), selection, false)
	if err != nil || coldPath != path {
		t.Fatal("cold private path moved", err, coldPath, path)
	}
}

func TestCaptureComposerImageRejectsInvalidBudgetedAndCancelledInput(t *testing.T) {
	s, requests := fixture(t)
	scope := hub.ComposerDraftScope{Kind: "home", ID: "rejected-images"}
	data := generatedPNG(t)
	truncated := data[:len(data)-7]
	broken := append([]byte("not a png at all"), data...)
	cases := []struct {
		name string
		data []byte
		want string
	}{
		{"empty", nil, "1..20 MiB"},
		{"broken-header", broken, "invalid PNG/JPEG/GIF image header"},
		{"wrong-format", encodedJPEG(t), "does not match decoded image format"},
		{"truncated", truncated, "incomplete or invalid"},
		{"oversize", make([]byte, media.MaxInput+1), "1..20 MiB"},
		{"huge-edge", pngHeader(t, media.MaxEdge+1, 1), "exceeds 65535px edge"},
		{"huge-pixels", pngHeader(t, 8000, 8000), "16 megapixel"},
		{"zero-dimension", pngHeader(t, 0, 4), "invalid PNG/JPEG/GIF image header"},
	}
	store := s.Store.(hub.ComposerFileStore)
	for _, test := range cases {
		t.Run(test.name, func(t *testing.T) {
			if _, err := s.CaptureComposerImage(t.Context(), scope, test.data); err == nil || !strings.Contains(err.Error(), test.want) {
				t.Fatalf("got %v want %q", err, test.want)
			}
		})
	}
	for _, invalid := range []hub.ComposerDraftScope{{Kind: "", ID: "x"}, {Kind: "home", ID: ""}, {Kind: "nope", ID: "x"}} {
		if _, err := s.CaptureComposerImage(t.Context(), invalid, data); err == nil {
			t.Fatal("invalid draft scope was accepted", invalid)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := s.CaptureComposerImage(cancelled, scope, data); !errors.Is(err, context.Canceled) {
		t.Fatal("cancelled context captured an image")
	}
	listed, err := store.ListComposerFiles(t.Context(), scope, 32)
	if err != nil || len(listed) != 0 {
		t.Fatal("rejected captures left catalog rows", len(listed), err)
	}
	if _, err = store.ListComposerFiles(t.Context(), hub.ComposerDraftScope{Kind: "home", ID: "pasted-image"}, 32); err != nil {
		t.Fatal(err)
	}
	if len(requests) != 0 || s.Runtime.HasActive() {
		t.Fatal("rejections executed something", len(requests))
	}
}
