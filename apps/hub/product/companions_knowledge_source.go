package product

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"github.com/QuincySx/Alva/apps/hub"
)

var (
	errKnowledgeSourceDenied  = errors.New("knowledge source path or file type is denied")
	errKnowledgeSourceMissing = errors.New("knowledge source file is missing")
	errKnowledgeSourceChanged = errors.New("knowledge source content changed since review")
)

// CompanionKnowledgeFilePreview is the bounded UTF-8 preview + exact SHA-256
// pin returned before explicitly pinning or refreshing a group workspace file.
type CompanionKnowledgeFilePreview struct {
	Path      string `json:"path"`
	Content   string `json:"content"`
	SHA256    string `json:"sha256"`
	Bytes     int64  `json:"bytes"`
	Truncated bool   `json:"truncated,omitempty"`
}

func validateCompanionKnowledgeRelPath(rel string) (string, error) {
	trimmed := strings.TrimSpace(rel)
	if !hub.ValidPluginRelPath(trimmed) || len(trimmed) > hub.MaxCompanionKnowledgeSourcePathBytes {
		return "", fmt.Errorf("%w: invalid relative path %q", errKnowledgeSourceDenied, rel)
	}
	segments := strings.Split(trimmed, "/")
	for _, seg := range segments {
		if seg == "" || seg == "." || seg == ".." {
			return "", fmt.Errorf("%w: invalid path segment %q", errKnowledgeSourceDenied, rel)
		}
		// Reject all hidden/reserved directories and dotfiles (.git, .alva, .env, .ssh, etc.).
		if strings.HasPrefix(seg, ".") {
			return "", fmt.Errorf("%w: hidden or reserved path %q is not allowed", errKnowledgeSourceDenied, rel)
		}
		lowerSeg := strings.ToLower(seg)
		switch lowerSeg {
		case "id_rsa", "id_ed25519", "credentials", "credentials.json", "secrets", "secrets.json":
			return "", fmt.Errorf("%w: sensitive file %q is not allowed", errKnowledgeSourceDenied, rel)
		}
	}
	ext := strings.ToLower(path.Ext(trimmed))
	switch ext {
	case ".md", ".markdown", ".txt":
	default:
		return "", fmt.Errorf("%w: only .md, .markdown, and .txt files are allowed", errKnowledgeSourceDenied)
	}
	return trimmed, nil
}

type knowledgeSourceRead struct {
	Path      string
	Content   string
	SHA256    string
	Bytes     int64
	Truncated bool
}

// readCompanionKnowledgeSource strictly opens relPath inside the group's
// canonical workspace via *os.Root, walking every parent component to reject
// symlinks, opening the leaf with O_NOFOLLOW + nlink==1, enforcing <=512 KiB
// valid UTF-8 without NUL bytes, and returning exact SHA-256 + bounded preview.
func readCompanionKnowledgeSource(ctx context.Context, workspace, relPath string) (knowledgeSourceRead, string, error) {
	if err := ctx.Err(); err != nil {
		return knowledgeSourceRead{}, "", err
	}
	cleanRel, err := validateCompanionKnowledgeRelPath(relPath)
	if err != nil {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, err
	}
	ws := strings.TrimSpace(workspace)
	if ws == "" || !filepath.IsAbs(ws) || filepath.Clean(ws) != ws {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: group requires an explicit canonical workspace", errKnowledgeSourceDenied)
	}
	wsBefore, err := os.Lstat(ws)
	if errors.Is(err, os.ErrNotExist) {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceMissing, fmt.Errorf("%w: group workspace does not exist", errKnowledgeSourceMissing)
	}
	if err != nil {
		if errors.Is(err, os.ErrPermission) {
			return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, err
		}
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, err
	}
	if !wsBefore.IsDir() || wsBefore.Mode()&os.ModeSymlink != 0 {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: group workspace must be a real directory", errKnowledgeSourceDenied)
	}
	root, err := os.OpenRoot(ws)
	if err != nil {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, err
	}
	defer root.Close()
	wsActual, err := root.Stat(".")
	if err != nil || !os.SameFile(wsBefore, wsActual) {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: group workspace changed during open", errKnowledgeSourceDenied)
	}

	// Walk every parent directory component strictly inside *os.Root to reject symlinked directories.
	parts := strings.Split(cleanRel, "/")
	cur := ""
	for i := 0; i < len(parts)-1; i++ {
		if cur == "" {
			cur = parts[i]
		} else {
			cur += "/" + parts[i]
		}
		st, statErr := root.Lstat(cur)
		if errors.Is(statErr, os.ErrNotExist) {
			return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceMissing, fmt.Errorf("%w: %s", errKnowledgeSourceMissing, cleanRel)
		}
		if statErr != nil {
			return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, statErr
		}
		if st.Mode()&os.ModeSymlink != 0 || !st.IsDir() {
			return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: parent component is not a real directory", errKnowledgeSourceDenied)
		}
	}

	f, info, err := openRegularNoFollowInRoot(root, cleanRel)
	if errors.Is(err, os.ErrNotExist) {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceMissing, fmt.Errorf("%w: %s", errKnowledgeSourceMissing, cleanRel)
	}
	if err != nil {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, err
	}
	defer f.Close()

	if info.Size() > hub.MaxCompanionKnowledgeSourceBytes {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: file exceeds 512 KiB budget", errKnowledgeSourceDenied)
	}
	raw, err := io.ReadAll(io.LimitReader(f, hub.MaxCompanionKnowledgeSourceBytes+1))
	if err != nil {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, err
	}
	if int64(len(raw)) > hub.MaxCompanionKnowledgeSourceBytes {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: file exceeds 512 KiB budget", errKnowledgeSourceDenied)
	}
	if bytes.IndexByte(raw, 0) >= 0 || !utf8.Valid(raw) {
		return knowledgeSourceRead{}, hub.CompanionKnowledgeStaleSourceDenied, fmt.Errorf("%w: file must be valid UTF-8 text", errKnowledgeSourceDenied)
	}

	sum := sha256.Sum256(raw)
	content, truncated := truncateUTF8Bytes(string(raw), hub.MaxCompanionKnowledgeContentBytes)
	return knowledgeSourceRead{
		Path:      cleanRel,
		Content:   content,
		SHA256:    hex.EncodeToString(sum[:]),
		Bytes:     int64(len(raw)),
		Truncated: truncated,
	}, "", nil
}

func truncateUTF8Bytes(s string, maxBytes int) (string, bool) {
	if len(s) <= maxBytes {
		return s, false
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut], true
}
