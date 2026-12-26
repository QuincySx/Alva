package projectfiles

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// ErrPathDenied reports that a requested path violates project boundary,
// symlink confinement, or sensitive-file exclusions.
var ErrPathDenied = errors.New("project path access denied")

// PathGuard checks whether a path within the pinned project may be read and
// returns its clean absolute path within the project root.
type PathGuard interface {
	CheckRead(ctx context.Context, path string) (string, error)
}

// PathGuardFunc adapts a plain function to PathGuard.
type PathGuardFunc func(ctx context.Context, path string) (string, error)

func (fn PathGuardFunc) CheckRead(ctx context.Context, path string) (string, error) {
	if fn == nil {
		return "", errors.New("project path guard unavailable")
	}
	return fn(ctx, path)
}

// IsSensitivePath matches credentials, private keys, and secret-bearing config
// paths that project browsing must never expose or read.
func IsSensitivePath(path string) bool {
	parts := strings.FieldsFunc(strings.ToLower(filepath.ToSlash(path)), func(r rune) bool { return r == '/' || r == '\\' })
	for _, part := range parts {
		switch part {
		case ".ssh", ".aws", ".gnupg", ".azure", ".kube", "keychains", "credentials", "id_rsa", "id_ed25519", ".npmrc", ".netrc", ".pypirc":
			return true
		}
		if part == ".env" || strings.HasPrefix(part, ".env.") {
			return true
		}
	}
	base := strings.ToLower(filepath.Base(path))
	for _, extension := range []string{".pem", ".key", ".p12", ".pfx", ".keystore"} {
		if strings.HasSuffix(base, extension) {
			return true
		}
	}
	return false
}

func openPinnedRoot(directory string) (*os.Root, error) {
	if !filepath.IsAbs(directory) {
		return nil, errors.New("saved workspace must be an absolute directory")
	}
	canonical, err := filepath.EvalSymlinks(directory)
	if err != nil || canonical != directory {
		return nil, errors.New("saved workspace must remain a canonical real directory")
	}
	observed, err := os.Lstat(directory)
	if err != nil {
		return nil, err
	}
	if !observed.IsDir() || observed.Mode()&os.ModeSymlink != 0 {
		return nil, errors.New("saved workspace must be a real directory")
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return nil, err
	}
	pinned, err := root.Stat(".")
	if err != nil || !os.SameFile(observed, pinned) {
		return nil, errors.Join(errors.New("project directory changed while opening"), err, root.Close())
	}
	return root, nil
}

type rootPathGuard struct {
	directory string
	root      *os.Root
}

func newRootPathGuard(directory string, root *os.Root) PathGuard {
	return &rootPathGuard{directory: filepath.Clean(directory), root: root}
}

func (g *rootPathGuard) CheckRead(ctx context.Context, target string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	if target == "" || strings.ContainsRune(target, 0) {
		return "", errors.New("invalid requested path")
	}
	if IsSensitivePath(target) {
		return "", ErrPathDenied
	}
	full := target
	if !filepath.IsAbs(full) {
		full = filepath.Join(g.directory, full)
	}
	full = filepath.Clean(full)
	if IsSensitivePath(full) {
		return "", ErrPathDenied
	}
	relative, err := filepath.Rel(g.directory, full)
	if err != nil || relative == ".." || strings.HasPrefix(relative, ".."+string(filepath.Separator)) || filepath.IsAbs(relative) {
		return "", ErrPathDenied
	}
	if relative != "." {
		parts := strings.Split(filepath.ToSlash(relative), "/")
		for i := range parts {
			st, statErr := g.root.Lstat(filepath.FromSlash(strings.Join(parts[:i+1], "/")))
			if statErr != nil {
				return "", statErr
			}
			if st.Mode()&os.ModeSymlink != 0 {
				return "", ErrPathDenied
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return "", err
	}
	return filepath.Join(g.directory, relative), nil
}
