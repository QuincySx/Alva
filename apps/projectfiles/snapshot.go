// INPUT: A selected file pin, the existing project guard and a caller-owned context.
// OUTPUT: One bounded stable read of the opened regular file for native media previews.
// POS: Filesystem ownership and identity checks shared by image and media preview reads.
package projectfiles

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"

	"github.com/QuincySx/Alva/apps/internal/projectpath"
)

func (b *Browser) withPinnedSource(ctx context.Context, file File, read func(io.Reader, int64) error) error {
	return b.WithPinnedFile(ctx, file, func(handle *os.File, size int64) error {
		return read(previewReader{ctx, handle}, size)
	})
}

// WithPinnedFile lends a read-only descriptor to a synchronous document reader.
// The caller must finish using it before returning. Identity is checked on both sides.
func (b *Browser) WithPinnedFile(ctx context.Context, file File, read func(*os.File, int64) error) error {
	if !projectpath.Valid(file.Path) || file.Directory != b.directory {
		return ErrChanged
	}
	if err := b.checkFilePath(ctx, file.Path); err != nil {
		return err
	}
	name := filepath.FromSlash(file.Path)
	before, err := b.root.Lstat(name)
	if err != nil {
		return err
	}
	if !before.Mode().IsRegular() || b.pinnedFile(file.Path, before) != file {
		return ErrChanged
	}
	handle, err := b.root.Open(name)
	if err != nil {
		return err
	}
	defer handle.Close()
	opened, err := handle.Stat()
	if err != nil || !sameFile(before, opened) {
		return ErrChanged
	}
	readErr := read(handle, opened.Size())
	if err := ctx.Err(); err != nil {
		return err
	}
	opened, err = handle.Stat()
	if err != nil || !sameFile(before, opened) {
		return ErrChanged
	}
	if err := b.revalidateFile(ctx, file.Path, before); err != nil {
		return err
	}
	return readErr
}

func readPreviewSnapshot(source io.Reader, size int64, prefix []byte) ([]byte, error) {
	data := make([]byte, int(size))
	copy(data, prefix)
	if err := readPreviewBytes(source, data[len(prefix):]); err != nil {
		return nil, err
	}
	return data, nil
}

func readPreviewBytes(source io.Reader, data []byte) error {
	_, err := io.ReadFull(source, data)
	if errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, io.EOF) {
		return ErrChanged
	}
	return err
}

type previewReader struct {
	ctx    context.Context
	source interface {
		io.Reader
		io.ReaderAt
	}
}

func (r previewReader) Read(p []byte) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.Read(p[:min(len(p), FilePageBytes)])
}

func (r previewReader) ReadAt(p []byte, off int64) (int, error) {
	if err := r.ctx.Err(); err != nil {
		return 0, err
	}
	return r.source.ReadAt(p, off)
}
