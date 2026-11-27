// INPUT: The canonical standalone HTML asset, the program's private data directory and explicit audit export paths.
// OUTPUT: Local materialization of bundled HTML and a separate opt-in report export.
// POS: [application developer tools] Serves the same offline workbench with or without a current T06 result.
package workbench

import (
	"crypto/rand"
	"crypto/sha256"
	_ "embed"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/QuincySx/Alva/apps/developer"
	"github.com/QuincySx/Alva/platform/system/privatefs"
)

//go:embed index.html
var page string

const auditMarker = `<script id="alva-audit-input" type="application/json">`

// Bundled returns a local copy of the embedded, report-free asset. A cache hit
// is accepted only when the entire regular file matches the embedded bytes.
func Bundled(dataDirectory string) (string, error) {
	if !filepath.IsAbs(dataDirectory) {
		return "", errors.New("未设置应用数据目录")
	}
	directory, err := privatefs.EnsureDir(filepath.Join(dataDirectory, "eval-workbench"))
	if err != nil {
		return "", err
	}
	root, err := os.OpenRoot(directory)
	if err != nil {
		return "", err
	}
	defer root.Close()
	name := fmt.Sprintf("alva-eval-workbench-%x.html", sha256.Sum256([]byte(page)))
	if _, err = root.Lstat(name); errors.Is(err, os.ErrNotExist) {
		err = writeNew(root, name, page)
	} else if err == nil {
		err = os.ErrExist
	}
	if errors.Is(err, os.ErrExist) {
		err = checkBundled(root, name)
	}
	if err != nil {
		return "", err
	}
	return filepath.Join(directory, name), nil
}

// Save exports a T06 audit view to a new, explicitly selected HTML file.
// Persisting a view leaves the source report and any existing file untouched.
func Save(path string, report *developer.Report) error {
	if !filepath.IsAbs(path) || !strings.EqualFold(filepath.Ext(path), ".html") {
		return errors.New("请选择新的 .html 文件路径")
	}
	data, err := projectAudit(report)
	if err != nil {
		return err
	}
	marker := auditMarker + `</script>`
	if strings.Count(page, marker) != 1 {
		return errors.New("HTML 工作台缺少报告插入位置")
	}
	root, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return err
	}
	defer root.Close()
	return writeNew(root, filepath.Base(path), strings.Replace(page, marker, auditMarker+string(data)+`</script>`, 1))
}

func checkBundled(root *os.Root, name string) error {
	conflict := errors.New("应用数据目录中的 HTML 工作台内容与内置版本不一致")
	before, err := root.Lstat(name)
	if err != nil || !before.Mode().IsRegular() || before.Size() != int64(len(page)) {
		return conflict
	}
	file, err := root.Open(name)
	if err != nil {
		return err
	}
	defer file.Close()
	opened, err := file.Stat()
	if err != nil || !os.SameFile(before, opened) {
		return conflict
	}
	content, err := io.ReadAll(io.LimitReader(file, int64(len(page))+1))
	if err != nil || string(content) != page {
		return conflict
	}
	return nil
}

func writeNew(root *os.Root, name, content string) error {
	temporary := ".alva-workbench-" + rand.Text()
	file, err := root.OpenFile(temporary, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(temporary)
	_, writeErr := io.WriteString(file, content)
	if err := errors.Join(writeErr, file.Sync(), file.Close()); err != nil {
		return err
	}
	if err := root.Link(temporary, name); err != nil {
		if errors.Is(err, os.ErrExist) {
			return fmt.Errorf("文件已存在，请选择新文件名: %w", os.ErrExist)
		}
		return err
	}
	return nil
}
