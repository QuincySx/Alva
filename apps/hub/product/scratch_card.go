package product

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const (
	// MaxScratchHTMLBytes limits a single inline HTML card document (512 KiB).
	MaxScratchHTMLBytes = 512 << 10
	// MaxScratchImageBytes limits one local image referenced by a scratch card (8 MiB).
	MaxScratchImageBytes = 8 << 20
	// MaxScratchImagesPerCard caps total local images embedded in one card.
	MaxScratchImagesPerCard = 32
)

var (
	scratchFileNameRE = regexp.MustCompile(`^[A-Za-z0-9._-]+$`)
	localImgRefRE     = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["']([^"']+\.(?:png|jpe?g|gif|webp|avif|svg|bmp))["']`)
	externalURLRE     = regexp.MustCompile(`(?i)(?:src|href)\s*=\s*["'](https?://[^"']+)["']`)
)

// AllowedScratchCDNs lists the only external script/style/font CDNs allowed
// when a scratch card has NO local image references.
var AllowedScratchCDNs = []string{
	"https://cdn.jsdelivr.net",
	"https://unpkg.com",
	"https://cdnjs.cloudflare.com",
	"https://esm.sh",
	"https://fonts.googleapis.com",
	"https://fonts.gstatic.com",
}

// ScratchCardDocument is a validated, CSP-bound local HTML visual card ready
// for sandboxed WebView rendering on Desktop or Mobile.
type ScratchCardDocument struct {
	SessionID         string   `json:"sessionId"`
	FileName          string   `json:"fileName"`
	Title             string   `json:"title"`
	Revision          string   `json:"revision"`
	HTML              string   `json:"html"`
	CSP               string   `json:"csp"`
	HasLocalImages    bool     `json:"hasLocalImages"`
	LocalImages       []string `json:"localImages,omitempty"`
	ExternalCDNLoaded bool     `json:"externalCdnLoaded"`
}

// LoadScratchCard safely reads a session-scoped HTML card from scratchDir with
// strict path containment (rejecting symlinks & escapes) and enforces mutually
// exclusive CSP:
//   - Cards referencing local images forbid ALL external CDN/scripts (blocks exfiltration);
//   - Cards loading allowlisted CDN libraries forbid local image reads.
func LoadScratchCard(scratchDir, sessionID, fileName, title string) (ScratchCardDocument, error) {
	sessionID = strings.TrimSpace(sessionID)
	fileName = strings.TrimSpace(fileName)
	if sessionID == "" {
		return ScratchCardDocument{}, errors.New("session id is required")
	}
	if !scratchFileNameRE.MatchString(fileName) || strings.Contains(fileName, "..") || !strings.HasSuffix(strings.ToLower(fileName), ".html") {
		return ScratchCardDocument{}, fmt.Errorf("invalid scratch html filename %q", fileName)
	}
	rootReal, err := filepath.EvalSymlinks(scratchDir)
	if err != nil {
		return ScratchCardDocument{}, fmt.Errorf("resolve scratch dir: %w", err)
	}
	fullPath := filepath.Join(rootReal, fileName)
	info, err := os.Lstat(fullPath)
	if err != nil {
		return ScratchCardDocument{}, err
	}
	if info.Mode()&os.ModeSymlink != 0 {
		return ScratchCardDocument{}, errors.New("symlinks are forbidden inside scratch directory")
	}
	if !info.Mode().IsRegular() {
		return ScratchCardDocument{}, errors.New("scratch target must be a regular file")
	}
	if info.Size() > MaxScratchHTMLBytes {
		return ScratchCardDocument{}, fmt.Errorf("scratch html exceeds %d bytes", MaxScratchHTMLBytes)
	}
	raw, err := os.ReadFile(fullPath)
	if err != nil {
		return ScratchCardDocument{}, err
	}
	for _, b := range raw {
		if b == 0 {
			return ScratchCardDocument{}, errors.New("scratch html contains NUL byte")
		}
	}
	html := string(raw)

	var localImgs []string
	seenImg := map[string]bool{}
	for _, m := range localImgRefRE.FindAllStringSubmatch(html, -1) {
		ref := strings.TrimSpace(m[1])
		if strings.HasPrefix(ref, "http://") || strings.HasPrefix(ref, "https://") || strings.HasPrefix(ref, "data:") {
			continue
		}
		if !scratchFileNameRE.MatchString(ref) || strings.Contains(ref, "..") {
			return ScratchCardDocument{}, fmt.Errorf("disallowed local image path %q", ref)
		}
		imgPath := filepath.Join(rootReal, ref)
		imgInfo, err := os.Lstat(imgPath)
		if err != nil || imgInfo.Mode()&os.ModeSymlink != 0 || !imgInfo.Mode().IsRegular() {
			return ScratchCardDocument{}, fmt.Errorf("invalid local image %q", ref)
		}
		if imgInfo.Size() > MaxScratchImageBytes {
			return ScratchCardDocument{}, fmt.Errorf("local image %q exceeds %d bytes", ref, MaxScratchImageBytes)
		}
		if !seenImg[ref] {
			seenImg[ref] = true
			localImgs = append(localImgs, ref)
		}
	}
	if len(localImgs) > MaxScratchImagesPerCard {
		return ScratchCardDocument{}, fmt.Errorf("too many local images (%d > %d)", len(localImgs), MaxScratchImagesPerCard)
	}

	var externalURLs []string
	for _, m := range externalURLRE.FindAllStringSubmatch(html, -1) {
		u := strings.TrimSpace(m[1])
		externalURLs = append(externalURLs, u)
	}

	hasLocal := len(localImgs) > 0
	hasExternal := len(externalURLs) > 0
	if hasLocal && hasExternal {
		return ScratchCardDocument{}, errors.New("mutually exclusive CSP violation: scratch cards with local images cannot load external URLs/CDNs")
	}
	if hasExternal {
		for _, u := range externalURLs {
			if !isAllowedScratchCDN(u) {
				return ScratchCardDocument{}, fmt.Errorf("disallowed external CDN URL %q", u)
			}
		}
	}

	csp := buildScratchCardCSP(hasLocal, hasExternal)
	sum := sha256.Sum256(raw)
	if strings.TrimSpace(title) == "" {
		title = strings.TrimSuffix(fileName, filepath.Ext(fileName))
	}
	return ScratchCardDocument{
		SessionID:         sessionID,
		FileName:          fileName,
		Title:             strings.TrimSpace(title),
		Revision:          hex.EncodeToString(sum[:16]),
		HTML:              html,
		CSP:               csp,
		HasLocalImages:    hasLocal,
		LocalImages:       localImgs,
		ExternalCDNLoaded: hasExternal,
	}, nil
}

func isAllowedScratchCDN(u string) bool {
	lower := strings.ToLower(u)
	for _, prefix := range AllowedScratchCDNs {
		if strings.HasPrefix(lower, prefix+"/") || lower == prefix {
			return true
		}
	}
	return false
}

func buildScratchCardCSP(hasLocalImages, hasExternalCDN bool) string {
	if hasLocalImages {
		return "default-src 'none'; img-src 'self' data:; style-src 'unsafe-inline'; script-src 'none'; connect-src 'none'; font-src 'none';"
	}
	if hasExternalCDN {
		cdns := strings.Join(AllowedScratchCDNs, " ")
		return fmt.Sprintf("default-src 'none'; img-src data: blob:; style-src 'unsafe-inline' %s; script-src 'unsafe-inline' %s; font-src %s; connect-src 'none';", cdns, cdns, cdns)
	}
	return "default-src 'none'; img-src data: blob:; style-src 'unsafe-inline'; script-src 'unsafe-inline'; connect-src 'none';"
}
