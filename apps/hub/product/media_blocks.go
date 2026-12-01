// INPUT: Strict bounded JSON, relative project paths and branch-owned artifact references
// OUTPUT: MediaBlock, ParseMediaBlock, MediaInstructions and bounded committed artifact reads
// POS: [L7 Hub product] Validates inline media selections before any desktop decoder sees bytes.
package product

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io/fs"
	"path/filepath"
	"regexp"
	"strings"
	"unicode"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/system/strictjson"
)

const MediaInstructions = "For inline local media use a fenced media block containing JSON: kind (image, gif, audio or video), one workspace-relative path or committed artifact uri, and optional title, caption, alt, media_type. Never use a URL to remote media."

type MediaBlock struct {
	Kind      string `json:"kind"`
	Path      string `json:"path,omitempty"`
	URI       string `json:"uri,omitempty"`
	Title     string `json:"title,omitempty"`
	Caption   string `json:"caption,omitempty"`
	Alt       string `json:"alt,omitempty"`
	MediaType string `json:"media_type,omitempty"`
}

var mediaArtifactID = regexp.MustCompile(`^(alva-artifact://|alva://artifact/)([a-f0-9]{32})$`)

func ParseMediaBlock(source string) (MediaBlock, error) {
	v, err := strictjson.DecodeObject[MediaBlock]([]byte(source), strictjson.DecodeOptions{MaxBytes: 8 << 10, Required: []string{"kind"}, RejectNull: true})
	if err != nil {
		return MediaBlock{}, errors.New("媒体 JSON 格式无效")
	}
	switch v.Kind {
	case "image", "gif", "audio", "video":
	default:
		return MediaBlock{}, errors.New("不支持的媒体类型")
	}
	for _, text := range []string{v.Path, v.URI, v.Title, v.Caption, v.Alt, v.MediaType} {
		for _, r := range text {
			if unicode.IsControl(r) || unicode.Is(unicode.Bidi_Control, r) {
				return MediaBlock{}, errors.New("媒体字段包含控制字符")
			}
		}
	}
	if (v.Path == "") == (v.URI == "") {
		return MediaBlock{}, errors.New("请选择一个项目路径或产物引用")
	}
	if v.Path != "" && (!fs.ValidPath(v.Path) || v.Path == "." || strings.ContainsAny(v.Path, "\\:") || !hub.ValidGitReviewPath(filepath.FromSlash(v.Path))) {
		return MediaBlock{}, errors.New("媒体需要项目内的相对路径")
	}
	if v.URI != "" {
		match := mediaArtifactID.FindStringSubmatch(v.URI)
		if match == nil {
			return MediaBlock{}, errors.New("媒体需要已保存的产物引用")
		}
		v.URI = "alva-artifact://" + match[2]
	}
	return v, nil
}

// ReadMediaArtifact reads only immutable, owned bytes and checks the committed digest.
func (s *HubService) ReadMediaArtifact(ctx context.Context, session, branchID, uri string) ([]byte, error) {
	branch, err := s.workspaceArtifactBranch(ctx, session, branchID)
	if err != nil {
		return nil, err
	}
	var out []byte
	var size int64
	var digest string
	for {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		offset := int64(len(out))
		page, err := s.Repository.ReadArtifact(ctx, session, branch.NativeSessionID, uri, offset, 4096)
		if err != nil {
			return nil, err
		}
		if offset == 0 {
			size, digest = page.Info.Bytes, page.Info.SHA256
			if size <= 0 || size > 20<<20 {
				return nil, errors.New("媒体产物大小超出范围")
			}
		}
		if page.Info.Bytes != size || page.Info.SHA256 != digest || page.Offset != offset || len(page.Data) == 0 || len(page.Data) > 4096 || page.NextOffset != offset+int64(len(page.Data)) || page.NextOffset > size || page.Truncated != (page.NextOffset < size) {
			return nil, errors.New("媒体产物分页校验失败")
		}
		out = append(out, page.Data...)
		if !page.Truncated {
			break
		}
	}
	sum := sha256.Sum256(out)
	if hex.EncodeToString(sum[:]) != digest {
		return nil, errors.New("媒体产物内容校验失败")
	}
	return out, nil
}
