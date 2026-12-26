//go:build !unix

package product

import (
	"io/fs"
	"os"
)

func openRegularNoFollowInRoot(root *os.Root, rel string) (*os.File, fs.FileInfo, error) {
	before, err := root.Lstat(rel)
	if err != nil {
		return nil, nil, err
	}
	if before.Mode()&os.ModeSymlink != 0 || !before.Mode().IsRegular() {
		return nil, nil, errKnowledgeSourceDenied
	}
	f, err := root.Open(rel)
	if err != nil {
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
	return f, actual, nil
}
