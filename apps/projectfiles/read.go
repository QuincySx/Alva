// INPUT: A bound project root, the read-only path guard and caller-owned context.
// OUTPUT: Reconstructible file pins, bounded preview and byte pages, and shared read-only media classification.
// POS: [L6 Application] Rechecks filesystem identity without owning a session, editing files or granting new access.
package projectfiles

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"mime"
	"os"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
	"github.com/QuincySx/Alva/sdk/kernel/abi"
)

// ErrChanged reports that a pin or the project's observed identity changed.
var ErrChanged = errors.New("workspace selection changed; search and select it again")

const (
	// FilePageBytes is the maximum number of bytes read at once.
	FilePageBytes = 64 << 10
	// FilePreviewBytes is the maximum extent of a file preview.
	FilePreviewBytes = 1 << 20
	sniffBytes       = 8 << 10
)

// File is an observed regular file. A caller may restore these fields from
// its own storage; the pin grants no access and is revalidated on every read.
type File struct {
	// Directory scopes a pin to its canonical project, independently of its relative path.
	Directory            string
	Path, Name, Revision string
	Bytes                int64
}

// Page carries one bounded range. A known binary's ordinary preview has no
// data; callers may explicitly request bytes. Text previews end on UTF-8
// boundaries and prefer a complete line. Explicit byte pages retain every byte.
type Page struct {
	MediaType                      string
	Data                           []byte
	Offset, NextOffset, TotalBytes int64
	HasMore, Binary, Limited       bool
}

// Revision identifies observed metadata, independently of a file's contents.
// The encoding is shared with existing workspace reference receipts.
func Revision(path string, info os.FileInfo) string {
	value := fmt.Sprintf("%s\x00%d\x00%d\x00%d", path, info.Size(), info.ModTime().UnixNano(), info.Mode())
	digest := sha256.Sum256([]byte(value))
	return hex.EncodeToString(digest[:])
}

func (b *Browser) pinnedFile(path string, info os.FileInfo) File {
	return File{Directory: b.directory, Path: path, Name: filepath.Base(path), Revision: Revision(path, info), Bytes: info.Size()}
}

// Pin observes a path in the bound project without reading file contents.
// It accepts a project-relative name or an absolute name within the project.
func (b *Browser) Pin(ctx context.Context, path string) (File, error) {
	if path == "" || len(path) > 4096 || !utf8.ValidString(path) || strings.ContainsRune(path, 0) {
		return File{}, errors.New("file path must be bounded UTF-8")
	}
	relative := filepath.Clean(path)
	if filepath.IsAbs(relative) {
		// The caller may report either spelling of a system alias such as /tmp.
		var err error
		relative, err = filepath.Rel(b.directory, resolvedPath(relative))
		if err != nil {
			return File{}, ErrChanged
		}
	}
	relative = filepath.ToSlash(relative)
	if relative == "." || !projectpath.Valid(relative) {
		return File{}, ErrChanged
	}
	if err := b.checkFilePath(ctx, relative); err != nil {
		return File{}, err
	}
	info, err := b.root.Lstat(filepath.FromSlash(relative))
	if err != nil || !info.Mode().IsRegular() {
		return File{}, ErrChanged
	}
	if err := b.revalidateFile(ctx, relative, info); err != nil {
		return File{}, err
	}
	return b.pinnedFile(relative, info), nil
}

func resolvedPath(path string) string {
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		return resolved
	}
	return path
}

// Read previews a pinned file. It only reads metadata for known binaries.
func (b *Browser) Read(ctx context.Context, file File, offset int64) (Page, error) {
	return b.read(ctx, file, offset, false)
}

// ReadBytes reads the exact bounded range, including partial lines and characters.
func (b *Browser) ReadBytes(ctx context.Context, file File, offset int64) (Page, error) {
	return b.read(ctx, file, offset, true)
}

func (b *Browser) read(ctx context.Context, file File, offset int64, raw bool) (Page, error) {
	if !projectpath.Valid(file.Path) || offset < 0 {
		return Page{}, errors.New("pinned project file and nonnegative offset required")
	}
	if file.Directory != b.directory {
		return Page{}, ErrChanged
	}
	if err := b.checkFilePath(ctx, file.Path); err != nil {
		return Page{}, err
	}
	name := filepath.FromSlash(file.Path)
	before, err := b.root.Lstat(name)
	if err != nil {
		return Page{}, err
	}
	if !before.Mode().IsRegular() || b.pinnedFile(file.Path, before) != file {
		return Page{}, ErrChanged
	}
	if !raw && (binaryExts[strings.ToLower(filepath.Ext(file.Path))] || IsCompiledBinary(file.Path, nil)) {
		if err := b.revalidateFile(ctx, file.Path, before); err != nil {
			return Page{}, err
		}
		media := mime.TypeByExtension(filepath.Ext(file.Path))
		if media == "" {
			media = "application/octet-stream"
		}
		return Page{MediaType: media, TotalBytes: file.Bytes, Binary: true}, nil
	}
	if offset > file.Bytes {
		return Page{}, errors.New("file position exceeds current source length")
	}
	if offset >= FilePreviewBytes {
		return Page{}, errors.New("file preview reads at most 1 MiB")
	}
	handle, err := b.root.Open(name)
	if err != nil {
		return Page{}, err
	}
	defer handle.Close()
	opened, err := handle.Stat()
	if err != nil || !sameFile(before, opened) {
		return Page{}, ErrChanged
	}
	data := make([]byte, min(FilePageBytes, FilePreviewBytes-offset))
	n, err := handle.ReadAt(data, offset)
	if err != nil && !errors.Is(err, io.EOF) {
		return Page{}, err
	}
	if err = ctx.Err(); err != nil {
		return Page{}, err
	}
	opened, err = handle.Stat()
	if err != nil || !sameFile(before, opened) {
		return Page{}, ErrChanged
	}
	if err = b.revalidateFile(ctx, file.Path, before); err != nil {
		return Page{}, err
	}
	end := offset + int64(n)
	more := end < file.Bytes
	page := Page{Data: data[:n], Offset: offset, NextOffset: end, TotalBytes: file.Bytes,
		HasMore: more, Limited: more && end >= FilePreviewBytes}
	if raw {
		return identifyPage(file.Path, page), nil
	}
	page = ClassifyPage(file.Path, page)
	if !page.Binary && page.HasMore {
		if i := bytes.LastIndexByte(page.Data, '\n'); i >= 0 && i+1 < len(page.Data) {
			page.Data = page.Data[:i+1]
			page.NextOffset = offset + int64(i+1)
		}
	}
	return page, nil
}

func (b *Browser) checkFilePath(ctx context.Context, path string) error {
	resolved, err := b.guard.CheckPath(ctx, path, abi.AccessRead)
	if err != nil {
		return err
	}
	if resolved != filepath.Join(b.directory, filepath.FromSlash(path)) {
		return ErrChanged
	}
	return b.checkRoot(ctx)
}

func (b *Browser) checkRoot(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	canonical, err := filepath.EvalSymlinks(b.directory)
	if err != nil || canonical != b.directory {
		return ErrChanged
	}
	bound, err := b.root.Stat(".")
	if err != nil {
		return err
	}
	current, err := os.Lstat(b.directory)
	if err != nil || !current.IsDir() || !os.SameFile(bound, current) {
		return ErrChanged
	}
	return ctx.Err()
}

func (b *Browser) revalidateFile(ctx context.Context, path string, before os.FileInfo) error {
	if err := b.checkFilePath(ctx, path); err != nil {
		if errors.Is(err, os.ErrNotExist) && ctx.Err() == nil {
			return ErrChanged
		}
		return err
	}
	after, err := b.root.Lstat(filepath.FromSlash(path))
	if err != nil || !sameFile(before, after) {
		return ErrChanged
	}
	return ctx.Err()
}

func sameFile(before, after os.FileInfo) bool {
	return os.SameFile(before, after) && before.Mode() == after.Mode() && before.Size() == after.Size() && before.ModTime().Equal(after.ModTime())
}

// Following mojian's filekind (github.com/ox0pine/mojian@fcd3c513,
// internal/filekind): these names are bytes without looking at them, these
// are text, and any other name is text unless its range has a NUL or
// control characters in at least 1% of its bytes. Common source extensions are listed without requiring a renderer.
var (
	binaryExts = map[string]bool{
		".png": true, ".jpg": true, ".jpeg": true, ".gif": true, ".webp": true, ".bmp": true,
		".tif": true, ".tiff": true, ".ico": true, ".icns": true, ".pdf": true, ".zip": true,
		".gz": true, ".tgz": true, ".tar": true, ".7z": true, ".rar": true, ".dmg": true,
		".mp3": true, ".wav": true, ".mp4": true, ".mov": true, ".woff": true, ".woff2": true,
		".ttf": true, ".otf": true, ".exe": true, ".dylib": true, ".so": true, ".a": true,
		".o": true, ".class": true, ".jar": true, ".wasm": true, ".sqlite": true, ".db": true,
		".pt": true, ".pth": true, ".ckpt": true, ".npy": true, ".npz": true, ".h5": true,
		".pkl": true, ".onnx": true, ".safetensors": true, ".parquet": true,
		".docx": true, ".xlsx": true, ".pptx": true, ".odt": true, ".ods": true, ".epub": true,
		".apk": true, ".gzip": true, ".sqlite3": true, ".avif": true, ".heic": true,
		".flac": true, ".ogg": true, ".webm": true, ".m4a": true, ".mkv": true,
	}
	textExts = map[string]bool{
		".txt": true, ".text": true, ".log": true, ".csv": true, ".tsv": true, ".rst": true,
		".org": true, ".tex": true, ".go": true, ".mod": true,
		".sum": true, ".js": true, ".mjs": true, ".cjs": true, ".ts": true, ".tsx": true,
		".jsx": true, ".json": true, ".yaml": true, ".yml": true, ".toml": true, ".ini": true,
		".xml": true, ".html": true, ".htm": true, ".css": true, ".scss": true, ".svg": true,
		".py": true, ".rb": true, ".rs": true, ".c": true, ".h": true, ".cc": true, ".cpp": true,
		".hpp": true, ".java": true, ".kt": true, ".swift": true, ".m": true, ".cs": true,
		".php": true, ".sh": true, ".bash": true, ".zsh": true, ".sql": true, ".proto": true,
		".lua": true, ".dart": true, ".scala": true, ".vue": true, ".svelte": true,
	}
)

// IsBinary reports whether a range of the resource named name
// (of mediaType, when the source records one) shows as bytes.
func IsBinary(name, mediaType string, data []byte) bool {
	media := strings.ToLower(mediaType)
	ext := strings.ToLower(filepath.Ext(name))
	switch {
	case strings.HasPrefix(media, "text/") || strings.Contains(media, "json") || strings.Contains(media, "xml"):
		return false
	case strings.HasPrefix(media, "image/") || strings.HasPrefix(media, "audio/") || strings.HasPrefix(media, "video/") ||
		strings.HasPrefix(media, "font/") || media == "application/pdf" || media == "application/zip" || media == "application/gzip":
		return true
	case binaryExts[ext] || IsCompiledBinary(name, data):
		return true
	case textExts[ext] || IsMarkdown(name, mediaType):
		return false
	}
	// A PDF can consist entirely of printable ASCII, including its objects
	// and cross-reference table. Keep extensionless PDFs in the byte viewer.
	if bytes.HasPrefix(data, []byte("%PDF-")) {
		return true
	}
	// The first 8 KiB decide: a NUL, control characters in at least 1% of
	// its bytes, or text that is not UTF-8 apart from a character the
	// range cuts at either end.
	if len(data) > sniffBytes {
		data = data[:sniffBytes]
	}
	controls := 0
	for _, b := range data {
		if b == 0 {
			return true
		}
		if b < 0x09 || b > 0x0d && b < 0x20 {
			controls++
		}
	}
	if len(data) > 0 && controls*100 >= len(data) {
		return true
	}
	for i := 0; i < utf8.UTFMax-1 && len(data) > 0 && !utf8.RuneStart(data[0]); i++ {
		data = data[1:]
	}
	for i := 1; i < utf8.UTFMax && i <= len(data); i++ {
		if at := len(data) - i; utf8.RuneStart(data[at]) {
			if !utf8.FullRune(data[at:]) {
				data = data[:at]
			}
			break
		}
	}
	return !utf8.Valid(data)
}

// IsMarkdown recognizes Markdown media types and the usual filename extensions.
func IsMarkdown(name, mediaType string) bool {
	media, _, _ := strings.Cut(mediaType, ";")
	if strings.EqualFold(strings.TrimSpace(media), "text/markdown") || strings.EqualFold(strings.TrimSpace(media), "text/x-markdown") {
		return true
	}
	switch strings.ToLower(filepath.Ext(name)) {
	case ".md", ".markdown", ".mkd", ".mdown", ".mkdn":
		return true
	}
	return false
}

func identifyPage(name string, body Page) Page {
	body.Binary = IsBinary(name, body.MediaType, body.Data)
	if body.MediaType == "" {
		switch {
		case body.Binary:
			body.MediaType = detectFileMediaType(body.Data)
		case IsMarkdown(name, ""):
			body.MediaType = "text/markdown"
		default:
			body.MediaType = "text/plain"
		}
	}
	return body
}

// ClassifyPage adds text/binary classification and a fallback media type.
// A nonfinal text range ends on a whole UTF-8 character.
func ClassifyPage(name string, body Page) Page {
	body = identifyPage(name, body)
	if body.Binary || !body.HasMore {
		return body
	}
	for i := 1; i < utf8.UTFMax && i <= len(body.Data); i++ {
		if at := len(body.Data) - i; utf8.RuneStart(body.Data[at]) {
			if at > 0 && !utf8.FullRune(body.Data[at:]) {
				body.Data = body.Data[:at]
				body.NextOffset = body.Offset + int64(at)
			}
			break
		}
	}
	return body
}
