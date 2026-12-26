//go:build unix

package product

import (
	"errors"
	"io/fs"
	"os"
	"syscall"
)

func openRegularNoFollowInRoot(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	before, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
		return nil, nil, errKnowledgeSourceDenied
	}
	f, err := root.OpenFile(rel, os.O_RDONLY|syscall.O_NOFOLLOW, 0)
	if err != nil {
		if errors.Is(err, syscall.ELOOP) {
			return nil, nil, errKnowledgeSourceDenied
		}
		return nil, nil, err
	}
	actual, err := f.Stat()
	if err != nil {
		_ = f.Close()
		return nil, nil, err
	}
	if !actual.Mode().IsRegular() || !os.SameFile(before, actual) {
		_ = f.Close()
		return nil, nil, errKnowledgeSourceDenied
	}
	if st, ok := actual.Sys().(*syscall.Stat_t); ok && st.Nlink > 1 {
		_ = f.Close()
		return nil, nil, errKnowledgeSourceDenied
	}
	return f, actual, nil
}
