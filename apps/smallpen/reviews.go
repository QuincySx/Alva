package smallpen

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const reviewsFileName = ".alva-reviews.json"

var ErrReviewNotFound = errors.New("smallpen review note not found")

type reviewsDocument struct {
	Version int          `json:"version"`
	Reviews []ReviewNote `json:"reviews"`
}

// ListReviews returns all companion review notes for the specified package.
func ListReviews(root, pkgRel string) ([]ReviewNote, error) {
	_, pkgDir, _, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return nil, err
	}
	return readReviewsFile(filepath.Join(pkgDir, reviewsFileName))
}

// AddReview appends a review note to <pkg>/.alva-reviews.json atomically.
// It never mutates index.html, tokens.css, components/*.html, or pages/**/*.html.
func AddReview(root, pkgRel, targetKind, target, body, author string) (ReviewNote, error) {
	_, pkgDir, _, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return ReviewNote{}, err
	}
	body = strings.TrimSpace(body)
	if body == "" {
		return ReviewNote{}, errors.New("review body is required")
	}
	targetKind = normalizeTargetKind(targetKind)
	target = strings.TrimSpace(target)
	if target == "" {
		target = "package"
	}
	reviewsPath := filepath.Join(pkgDir, reviewsFileName)
	reviews, err := readReviewsFile(reviewsPath)
	if err != nil {
		return ReviewNote{}, err
	}
	note := ReviewNote{
		ID:         newReviewID(),
		TargetKind: targetKind,
		Target:     target,
		Author:     strings.TrimSpace(author),
		Body:       body,
		Resolved:   false,
		CreatedAt:  time.Now().UTC(),
	}
	reviews = append(reviews, note)
	if err := writeReviewsFileAtomic(reviewsPath, reviews); err != nil {
		return ReviewNote{}, err
	}
	return note, nil
}

// ResolveReview toggles the resolved state of a review note by ID.
func ResolveReview(root, pkgRel, id string, resolved bool) (ReviewNote, error) {
	_, pkgDir, _, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return ReviewNote{}, err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ReviewNote{}, ErrReviewNotFound
	}
	reviewsPath := filepath.Join(pkgDir, reviewsFileName)
	reviews, err := readReviewsFile(reviewsPath)
	if err != nil {
		return ReviewNote{}, err
	}
	found := -1
	for i := range reviews {
		if reviews[i].ID == id {
			found = i
			break
		}
	}
	if found < 0 {
		return ReviewNote{}, fmt.Errorf("%w: %s", ErrReviewNotFound, id)
	}
	reviews[found].Resolved = resolved
	if resolved {
		now := time.Now().UTC()
		reviews[found].ResolvedAt = &now
	} else {
		reviews[found].ResolvedAt = nil
	}
	if err := writeReviewsFileAtomic(reviewsPath, reviews); err != nil {
		return ReviewNote{}, err
	}
	return reviews[found], nil
}

// DeleteReview removes a review note by ID from <pkg>/.alva-reviews.json.
func DeleteReview(root, pkgRel, id string) error {
	_, pkgDir, _, err := resolvePackageDir(root, pkgRel)
	if err != nil {
		return err
	}
	id = strings.TrimSpace(id)
	if id == "" {
		return ErrReviewNotFound
	}
	reviewsPath := filepath.Join(pkgDir, reviewsFileName)
	reviews, err := readReviewsFile(reviewsPath)
	if err != nil {
		return err
	}
	next := make([]ReviewNote, 0, len(reviews))
	removed := false
	for _, r := range reviews {
		if r.ID == id {
			removed = true
			continue
		}
		next = append(next, r)
	}
	if !removed {
		return fmt.Errorf("%w: %s", ErrReviewNotFound, id)
	}
	return writeReviewsFileAtomic(reviewsPath, next)
}

// FormatFeedback builds a concise structured prompt for staging into Alva's
// Composer draft without auto-sending.
func FormatFeedback(pkgName, item string, notes []ReviewNote, extra string) string {
	header := pkgName
	if strings.TrimSpace(item) != "" {
		header += " / " + strings.TrimSpace(item)
	}
	var parts []string
	for _, n := range notes {
		if n.Resolved {
			continue
		}
		line := strings.TrimSpace(n.Body)
		if line == "" {
			continue
		}
		if n.Target != "" && n.Target != item && n.Target != "package" {
			line = "[" + n.Target + "] " + line
		}
		parts = append(parts, line)
	}
	if trimmed := strings.TrimSpace(extra); trimmed != "" {
		parts = append(parts, trimmed)
	}
	if len(parts) == 0 {
		return fmt.Sprintf("设计稿反馈（%s）：请结合该设计稿调整实现。", header)
	}
	return fmt.Sprintf("设计稿反馈（%s）：%s", header, strings.Join(parts, "；"))
}

func normalizeTargetKind(kind string) string {
	switch strings.ToLower(strings.TrimSpace(kind)) {
	case "page", "component", "token", "package":
		return strings.ToLower(strings.TrimSpace(kind))
	default:
		return "page"
	}
}

func newReviewID() string {
	var b [6]byte
	if _, err := rand.Read(b[:]); err == nil {
		return "rev_" + hex.EncodeToString(b[:])
	}
	return fmt.Sprintf("rev_%d", time.Now().UnixNano())
}

func readReviewsFile(path string) ([]ReviewNote, error) {
	raw, _, err := readBoundedFile(path, maxParseFileBytes)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil, nil
		}
		return nil, err
	}
	if len(strings.TrimSpace(string(raw))) == 0 {
		return nil, nil
	}
	var doc reviewsDocument
	if err := json.Unmarshal(raw, &doc); err == nil && (doc.Version > 0 || doc.Reviews != nil) {
		return doc.Reviews, nil
	}
	var list []ReviewNote
	if err := json.Unmarshal(raw, &list); err != nil {
		return nil, err
	}
	return list, nil
}

func writeReviewsFileAtomic(path string, reviews []ReviewNote) error {
	if reviews == nil {
		reviews = []ReviewNote{}
	}
	data, err := json.MarshalIndent(reviewsDocument{
		Version: 1,
		Reviews: reviews,
	}, "", "  ")
	if err != nil {
		return err
	}
	data = append(data, '\n')
	return atomicWriteFile(path, data, 0o644)
}

func atomicWriteFile(path string, data []byte, perm os.FileMode) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	tmp, err := os.CreateTemp(dir, ".smallpen-tmp-*")
	if err != nil {
		return err
	}
	tmpName := tmp.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpName)
		}
	}()
	if _, err := tmp.Write(data); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Chmod(perm); err != nil {
		_ = tmp.Close()
		return err
	}
	if err := tmp.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmpName, path); err != nil {
		return err
	}
	cleanup = false
	return nil
}
