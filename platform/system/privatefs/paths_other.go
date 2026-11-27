// INPUT: Explicit private directory paths, Unix file metadata and native ownership checks
// OUTPUT: EnsureDir, CheckDir and OpenFile with Unix mode, identity and ownership checks
// POS: [platform / OS primitive] Keep Unix permission semantics independent from Windows DACL implementation.
//go:build !windows

package privatefs

import (
	"errors"
	"os"
	"path/filepath"
)

func checkDirInfo(info os.FileInfo) error {
	if info.Mode()&os.ModeSymlink != 0 || !info.IsDir() {
		return errors.New("private filesystem directory must be a real directory")
	}
	if info.Mode().Perm()&0077 != 0 {
		return ErrSharedDirectory
	}
	return checkOwner(info, false)
}

// CheckDir validates an existing private directory without creating or modifying it.
func CheckDir(directory string) error {
	if directory == "" {
		return errors.New("explicit private data directory required")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return err
	}
	info, err := os.Lstat(absolute)
	if err != nil {
		return err
	}
	return checkDirInfo(info)
}

// EnsureDir returns a canonical private directory. A final symlink is
// rejected; legitimate ancestor aliases are resolved before further file access.
func EnsureDir(directory string) (string, error) {
	if directory == "" {
		return "", errors.New("explicit private data directory required")
	}
	absolute, err := filepath.Abs(directory)
	if err != nil {
		return "", err
	}
	info, err := os.Lstat(absolute)
	if errors.Is(err, os.ErrNotExist) {
		if err = os.MkdirAll(absolute, 0700); err != nil {
			return "", err
		}
		info, err = os.Lstat(absolute)
	}
	if err != nil {
		return "", err
	}
	if err = checkDirInfo(info); err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(absolute)
}

func OpenFile(path string) (*os.File, error) {
	file, err := os.OpenFile(path, os.O_RDWR|os.O_CREATE|os.O_EXCL, 0600)
	if err == nil {
		return file, nil
	}
	if !errors.Is(err, os.ErrExist) {
		return nil, err
	}
	file, err = openExistingPrivate(path)
	if err != nil {
		return nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Mode().Perm()&0077 != 0 {
		file.Close()
		return nil, errors.New("database file must be a private regular file")
	}
	if err = checkOwner(opened, true); err != nil {
		file.Close()
		return nil, err
	}
	return file, nil
}
