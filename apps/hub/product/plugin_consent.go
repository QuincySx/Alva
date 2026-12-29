package product

import (
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"
)

const (
	MaxPluginTreeFiles = 2000
	MaxPluginTreeBytes = 50 << 20
	ConsentCooldown    = 30 * time.Second
)

// PluginConsentInput binds every security-relevant property of a plugin package
// into a single cryptographic consent fingerprint.
type PluginConsentInput struct {
	PluginID      string
	ExecutionTier string // data | declarative | sandboxed-ui | trusted-worker
	Capabilities  []string
	ContentHash   string
}

// HashPluginTree deterministically computes a domain-prefixed SHA-256 over all
// regular files under rootDir using lexicographic POSIX path order and 8-byte
// big-endian length frames (preventing delimiter collisions). Symlinks are rejected.
func HashPluginTree(rootDir string) (string, error) {
	info, err := os.Lstat(rootDir)
	if err != nil {
		return "", err
	}
	if !info.IsDir() {
		return "", errors.New("plugin path must be a directory")
	}

	var relPaths []string
	var totalBytes int64
	err = filepath.WalkDir(rootDir, func(path string, d fs.DirEntry, walkErr error) error {
		if walkErr != nil {
			return walkErr
		}
		if path == rootDir {
			return nil
		}
		if d.Type()&os.ModeSymlink != 0 {
			return fmt.Errorf("symlink forbidden in plugin tree: %s", path)
		}
		if d.IsDir() {
			return nil
		}
		fi, err := d.Info()
		if err != nil {
			return err
		}
		if !fi.Mode().IsRegular() {
			return fmt.Errorf("non-regular file forbidden in plugin tree: %s", path)
		}
		totalBytes += fi.Size()
		if totalBytes > MaxPluginTreeBytes {
			return fmt.Errorf("plugin tree exceeds %d bytes", MaxPluginTreeBytes)
		}
		rel, err := filepath.Rel(rootDir, path)
		if err != nil {
			return err
		}
		relPaths = append(relPaths, filepath.ToSlash(rel))
		if len(relPaths) > MaxPluginTreeFiles {
			return fmt.Errorf("plugin tree exceeds %d files", MaxPluginTreeFiles)
		}
		return nil
	})
	if err != nil {
		return "", err
	}
	sort.Strings(relPaths)

	h := sha256.New()
	_, _ = h.Write([]byte("alva-plugin-tree-v1\x00"))
	var lenBuf [8]byte
	for _, rel := range relPaths {
		data, err := os.ReadFile(filepath.Join(rootDir, filepath.FromSlash(rel)))
		if err != nil {
			return "", err
		}
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(rel)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write([]byte(rel))
		binary.BigEndian.PutUint64(lenBuf[:], uint64(len(data)))
		_, _ = h.Write(lenBuf[:])
		_, _ = h.Write(data)
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// ComputeConsentFingerprint welds plugin identity, execution tier, sorted
// capabilities, and contentHash into one canonical sha256-base64 fingerprint.
// Changing even 1 byte of plugin code invalidates prior approval.
func ComputeConsentFingerprint(in PluginConsentInput) string {
	caps := make([]string, 0, len(in.Capabilities))
	for _, c := range in.Capabilities {
		if t := strings.TrimSpace(c); t != "" {
			caps = append(caps, t)
		}
	}
	sort.Strings(caps)

	h := sha256.New()
	_, _ = h.Write([]byte("alva-consent-v1\x00"))
	_, _ = h.Write([]byte(strings.TrimSpace(in.PluginID)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.TrimSpace(in.ExecutionTier)))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.Join(caps, ",")))
	_, _ = h.Write([]byte{0})
	_, _ = h.Write([]byte(strings.TrimSpace(in.ContentHash)))
	return "sha256-" + base64.StdEncoding.EncodeToString(h.Sum(nil))
}

// ConsentCooldownGate prevents prompt-flooding after a user rejects a plugin
// confirmation dialog (30-second cooldown per pluginID).
type ConsentCooldownGate struct {
	mu          sync.Mutex
	rejectedAt  map[string]time.Time
	cooldown    time.Duration
}

func NewConsentCooldownGate(cooldown time.Duration) *ConsentCooldownGate {
	if cooldown <= 0 {
		cooldown = ConsentCooldown
	}
	return &ConsentCooldownGate{rejectedAt: make(map[string]time.Time), cooldown: cooldown}
}

func (g *ConsentCooldownGate) RecordRejection(pluginID string, now time.Time) {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	g.mu.Lock()
	g.rejectedAt[strings.TrimSpace(pluginID)] = now
	g.mu.Unlock()
}

func (g *ConsentCooldownGate) AllowPrompt(pluginID string, now time.Time) bool {
	if now.IsZero() {
		now = time.Now().UTC()
	}
	g.mu.Lock()
	defer g.mu.Unlock()
	last, ok := g.rejectedAt[strings.TrimSpace(pluginID)]
	if !ok {
		return true
	}
	return now.Sub(last) >= g.cooldown
}
