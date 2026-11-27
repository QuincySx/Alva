// INPUT: A refused desktop startup error, the explicit data directory, and the private-directory and ownership sentinels.
// OUTPUT: The data-directory attribution and the Chinese explanation shown to a double-clicked app before it exits.
// POS: [L7 Hub product] Explains data directory and exclusive ownership refusals at the desktop entry point.
//go:build desktop

package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/platform/storage/sqlite"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

// dataDirectoryAccessError names the data directory whose own mode permits
// group or world access; the wrapped sentinel keeps errors.Is working.
type dataDirectoryAccessError struct {
	Path string
	Err  error
}

func (e *dataDirectoryAccessError) Error() string {
	return "data directory " + e.Path + ": " + e.Err.Error()
}
func (e *dataDirectoryAccessError) Unwrap() error { return e.Err }

// attributeDataDirectory names the data directory itself when it is the one
// refused for group/world access, so the explanation can give the exact fix.
func attributeDataDirectory(err error, directory string) error {
	if !errors.Is(err, privatefs.ErrSharedDirectory) || directory == "" {
		return err
	}
	absolute, absErr := filepath.Abs(directory)
	if absErr != nil {
		return err
	}
	info, statErr := os.Lstat(absolute)
	if statErr != nil || !info.IsDir() || info.Mode().Perm()&0077 == 0 {
		return err
	}
	return &dataDirectoryAccessError{Path: absolute, Err: err}
}

// startupFailureText is the alert a double-clicked app shows before exiting:
// a short Chinese headline and the reason with its fix.
func startupFailureText(err error) (message, detail string) {
	var shared *dataDirectoryAccessError
	switch {
	case errors.Is(err, sqlite.ErrLocked):
		return "另一个 Alva 实例正在使用这套数据", "请先退出正在使用这套数据的 Alva，再打开当前版本。"
	case errors.As(err, &shared):
		return "数据目录权限过宽，Alva 无法启动",
			"数据目录「" + shared.Path + "」允许同组用户或其他用户访问。为保护你的会话、文件和连接密钥，Alva 只使用仅你本人可以访问的数据目录，因此拒绝启动。\n\n" +
				"修复方法：打开「终端」，运行下面这行命令，然后重新打开 Alva：\nchmod 700 " + shellQuote(shared.Path)
	case errors.Is(err, privatefs.ErrSharedDirectory):
		return "数据目录权限过宽，Alva 无法启动",
			"Alva 数据目录中的某个文件夹允许同组用户或其他用户访问。为保护你的会话、文件和连接密钥，Alva 拒绝启动。\n\n" +
				"修复方法：在「终端」里用 chmod 700 把该文件夹改为仅你本人可访问，然后重新打开 Alva。\n\n原始信息：" + err.Error()
	}
	return "Alva 无法启动", "启动时出现错误：" + err.Error() + "\n\n请重新打开 Alva；如果仍然失败，请把这段信息发给开发者。"
}

// shellQuote quotes a path for a POSIX shell command line.
func shellQuote(path string) string {
	return "'" + strings.ReplaceAll(path, "'", `'\''`) + "'"
}
