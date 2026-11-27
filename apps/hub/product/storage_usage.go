// INPUT: The application data directory and a bounded, symlink-free directory walk
// OUTPUT: StorageUsage/StorageArea per area (sessions, savepoints, pending attachments, local engines, other) and HubService.StorageUsage
// POS: [L7 Hub product] Read-only measurement; never deletes, cleans, opens databases or follows links out of the data directory
package product

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

// StorageArea is the space one part of the data directory takes.
type StorageArea struct {
	Key   string // sessions, savepoints, attachments, engines, other
	Title string
	Note  string
	Bytes int64
	Files int
}

// StorageUsage is one measurement of the data directory. Partial means the
// walk stopped at its entry budget or skipped unreadable folders, so every
// number is a lower bound.
type StorageUsage struct {
	Directory string
	Areas     []StorageArea
	Total     int64
	Partial   bool
}

// StorageUsageEntries bounds one measurement walk (files and folders).
const StorageUsageEntries = 200000

// storageAreas maps the data directory's top-level entries to areas; anything
// not listed is "other". The names are the ones bootstrap and the product
// services create (bootstrap.LocalStores, TurnSnapshots, composer files,
// local engine state).
var storageAreas = []struct {
	key, title, note string
	names            []string
}{
	{"sessions", "会话记录", "会话、消息与设置数据库，含会话里已发送附件的原件", []string{"product", "native"}},
	{"savepoints", "改动保存点", "每一轮的文件快照（turn-changes）", []string{"turn-changes"}},
	{"attachments", "待发送附件", "新任务首次发送前选中的文件（composer-files）", []string{"composer-files"}},
	{"engines", "本机引擎状态", "本机 Codex、Pi 等引擎的会话与状态（engines）", []string{"engines"}},
	{"other", "其他", "Worker 工作树、私有工作区、导出与浏览器、媒体缓存等", nil},
}

// StorageUsage measures the data directory. It runs a bounded walk; call it off
// the UI thread.
func (s *HubService) StorageUsage(ctx context.Context) (StorageUsage, error) {
	return MeasureStorage(ctx, s.DataDirectory, StorageUsageEntries)
}

// MeasureStorage walks directory without following symbolic links, counting
// regular file sizes per area, and stops after budget entries.
func MeasureStorage(ctx context.Context, directory string, budget int) (StorageUsage, error) {
	usage := StorageUsage{Directory: directory}
	if directory == "" || !filepath.IsAbs(directory) {
		return usage, errors.New("应用没有声明数据目录")
	}
	if budget < 1 {
		return usage, errors.New("storage walk budget required")
	}
	index := map[string]int{}
	for i, area := range storageAreas {
		usage.Areas = append(usage.Areas, StorageArea{Key: area.key, Title: area.title, Note: area.note})
		for _, name := range area.names {
			index[name] = i
		}
	}
	other := len(storageAreas) - 1
	info, err := os.Lstat(directory)
	if err != nil {
		return usage, err
	}
	if !info.IsDir() {
		return usage, errors.New("数据目录不是文件夹")
	}
	visited := 0
	stop := errors.New("storage walk budget reached")
	err = filepath.WalkDir(directory, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			if path == directory {
				return err
			}
			usage.Partial = true // unreadable folder: keep measuring the rest
			if entry != nil && entry.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if path == directory {
			return nil
		}
		if visited++; visited > budget {
			usage.Partial = true
			return stop
		}
		if visited%256 == 0 {
			if err := ctx.Err(); err != nil {
				return err
			}
		}
		if !entry.Type().IsRegular() {
			return nil // folders cost an entry; links and special files are not followed or counted
		}
		info, err := entry.Info()
		if err != nil {
			usage.Partial = true
			return nil
		}
		rel, _ := filepath.Rel(directory, path)
		top, _, _ := strings.Cut(filepath.ToSlash(rel), "/")
		area, known := index[top]
		if !known {
			area = other
		}
		usage.Areas[area].Bytes += info.Size()
		usage.Areas[area].Files++
		usage.Total += info.Size()
		return nil
	})
	if errors.Is(err, stop) {
		err = nil
	}
	if err != nil {
		return usage, err
	}
	return usage, ctx.Err()
}
