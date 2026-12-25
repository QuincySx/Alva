//go:build desktop && unix

package main

import (
	"errors"
	"github.com/QuincySx/Alva/platform/system/privatefs"
	"os"
	"syscall"
)

func lockDesktop(path string) (*os.File, error) {
	f, e := privatefs.OpenFile(path)
	if e != nil {
		return nil, e
	}
	if e = syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); e != nil {
		f.Close()
		return nil, errors.New("此工作台已有桌面连接")
	}
	return f, nil
}
