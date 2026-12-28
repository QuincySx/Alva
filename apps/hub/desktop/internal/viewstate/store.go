package viewstate

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"

	"github.com/QuincySx/Alva/platform/system/privatefs"
)

// One bounded, disposable file per local client profile. Never write into
// the project directory or turn a cache failure into a failed Hub operation.
const (
	layoutFile  = "panel-layouts-v1.json"
	maxSessions = 128
	maxBytes    = 2 << 20
)

type Store struct {
	mu            sync.Mutex
	directory     string
	importDesktop bool
	loaded        bool
	recent        []layout
}

func New(directory string, importDesktop bool) *Store {
	return &Store{directory: directory, importDesktop: importDesktop}
}

func (s *Store) load() {
	if s.loaded {
		return
	}
	s.loaded = true
	if s.directory == "" || privatefs.CheckDir(s.directory) != nil {
		return
	}
	path := filepath.Join(s.directory, layoutFile)
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxBytes {
		return
	}
	f, err := os.Open(path)
	if err != nil {
		return
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxBytes+1))
	var recent []layout
	if err != nil || len(data) > maxBytes || json.Unmarshal(data, &recent) != nil || len(recent) > maxSessions {
		return
	}
	for _, l := range recent {
		if len(l.Tabs) > 12 {
			return
		}
	}
	s.recent = recent
}

func (s *Store) get(id string) (layout, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	for _, l := range s.recent {
		if l.Session == id {
			return l, true
		}
	}
	return layout{}, false
}

func (s *Store) put(l layout) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.load()
	s.recent = slices.DeleteFunc(s.recent, func(prev layout) bool { return prev.Session == l.Session })
	if len(s.recent) >= maxSessions {
		s.recent = slices.Delete(s.recent, 0, 1)
	}
	s.recent = append(s.recent, l)
	if s.directory == "" {
		return
	}
	dir, err := privatefs.EnsureDir(s.directory)
	if err != nil {
		return
	}
	data, err := json.Marshal(s.recent)
	for err == nil && len(data) > maxBytes && len(s.recent) > 1 {
		s.recent = slices.Delete(s.recent, 0, len(s.recent)/2)
		data, err = json.Marshal(s.recent)
	}
	if err != nil || len(data) > maxBytes {
		return
	}
	f, err := os.CreateTemp(dir, ".layout-*")
	if err != nil {
		return
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	if closeErr := f.Close(); err != nil || closeErr != nil {
		return
	}
	_ = os.Rename(f.Name(), filepath.Join(dir, layoutFile))
}
