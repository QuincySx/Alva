package hub

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
)

// MediaFallback is opt-in per input kind. It carries no endpoint, secret or
// provider defaults. A changed connection always requires a fresh selection.
type MediaFallback struct {
	Image MediaReader `json:"image,omitzero"`
	Audio MediaReader `json:"audio,omitzero"`
	Video MediaReader `json:"video,omitzero"`
}

type MediaReader struct {
	ConnectionID string `json:"connection_id"`
	Revision     uint64 `json:"revision"`
	ModelID      string `json:"model_id"`
}

func (f MediaFallback) Validate() error {
	for _, r := range []MediaReader{f.Image, f.Audio, f.Video} {
		if r != (MediaReader{}) && (!connectionText(r.ConnectionID, 80) || r.Revision == 0 || !connectionText(r.ModelID, 256)) {
			return errors.New("media reader requires a saved connection revision and model")
		}
	}
	return nil
}

type MediaKind string

const (
	MediaImage MediaKind = "image"
	MediaAudio MediaKind = "audio"
	MediaVideo MediaKind = "video"
)

func InputMediaKind(mime string) MediaKind {
	kind, _, _ := strings.Cut(mime, "/")
	switch MediaKind(kind) {
	case MediaImage, MediaAudio, MediaVideo:
		return MediaKind(kind)
	}
	return ""
}

func (k MediaKind) Label() string {
	switch k {
	case MediaImage:
		return "图片识别"
	case MediaAudio:
		return "音频转写"
	case MediaVideo:
		return "视频理解"
	}
	return ""
}

func (f MediaFallback) Reader(k MediaKind) MediaReader {
	switch k {
	case MediaImage:
		return f.Image
	case MediaAudio:
		return f.Audio
	case MediaVideo:
		return f.Video
	}
	return MediaReader{}
}

func (c ModelConnection) SupportsInput(m ConnectionModel, k MediaKind) bool {
	switch k {
	case MediaImage:
		return m.ImageCapable
	case MediaAudio:
		return m.AudioCapable && (c.EffectiveProtocol(m) == "gemini" || c.EffectiveProtocol(m) == "openai_chat")
	case MediaVideo:
		return m.VideoCapable && c.EffectiveProtocol(m) == "gemini"
	}
	return false
}

func (c ModelConnection) Reader(m ConnectionModel) MediaReader {
	return MediaReader{ConnectionID: c.ID, Revision: c.Revision, ModelID: m.ID}
}

// Resolve requires both a declared model capability and a transport that
// accepts that modality. Never substitute a different account or model.
func (r MediaReader) Resolve(connections []ModelConnection, k MediaKind) (ModelConnection, ConnectionModel, error) {
	for _, c := range connections {
		if c.ID != r.ConnectionID || c.Revision != r.Revision || !c.Enabled {
			continue
		}
		for _, m := range c.Models {
			if m.ID == r.ModelID && m.Enabled && c.SupportsInput(m, k) {
				return c, m, nil
			}
		}
	}
	return ModelConnection{}, ConnectionModel{}, errors.New(k.Label() + "的连接已变更或模型不可用，请在媒体工具中重新选择")
}

// MediaInputs represents a specific resolved route, independently of saved
// fallback choices. A protocol alone never implies model capability.
type MediaInputs struct {
	Protocol            string
	Image, Audio, Video bool
}

func (c ModelConnection) MediaInputs(m ConnectionModel) MediaInputs {
	return MediaInputs{Protocol: c.EffectiveProtocol(m), Image: m.ImageCapable, Audio: m.AudioCapable, Video: m.VideoCapable}
}

func (s MediaInputs) Accepts(mime string) bool {
	switch InputMediaKind(mime) {
	case MediaImage:
		return s.Image
	case MediaAudio:
		if !s.Audio {
			return false
		}
		if s.Protocol == "gemini" {
			return true
		}
		if s.Protocol == "openai_chat" {
			switch mime {
			case "audio/mpeg", "audio/mp3", "audio/wav", "audio/x-wav", "audio/wave":
				return true
			}
		}
	case MediaVideo:
		return s.Video && s.Protocol == "gemini"
	}
	return false
}

// Delivery reports whether the original must be sent with this turn.
// A zero reader with send=true means native audio/video on the primary.
// Capable image routes already have a scaled view available on demand.
func (f MediaFallback) Delivery(primary MediaInputs, mime string) (reader MediaReader, send bool) {
	kind := InputMediaKind(mime)
	if primary.Accepts(mime) {
		return MediaReader{}, kind != MediaImage
	}
	reader = f.Reader(kind)
	return reader, reader != (MediaReader{})
}

// A native provider comes either from this process's single explicit launch
// route or from a saved account. A CLI using the same account is a separate
// transport and must not opt into native media delivery.
const ExplicitProviderAccount = "explicit-stdin-or-unauthenticated"

func NativeMediaTarget(t Target) bool {
	_, saved := ConnectionAccount(t)
	return saved || t.EngineID == "alva" && t.AccountSource == ExplicitProviderAccount
}

func MediaInputsFor(target Target, connections []ModelConnection, launchImage bool) MediaInputs {
	if target.EngineID == "alva" && target.AccountSource == ExplicitProviderAccount {
		return MediaInputs{Protocol: target.ProviderID, Image: launchImage}
	}
	id, ok := ConnectionAccount(target)
	if !ok {
		return MediaInputs{}
	}
	for _, c := range connections {
		if !c.Enabled || c.ID != id {
			continue
		}
		for _, m := range c.Models {
			if m.Enabled && m.ID == target.ModelID && c.EffectiveProtocol(m) == target.ProviderID {
				return c.MediaInputs(m)
			}
		}
	}
	return MediaInputs{}
}

// MediaDeliveryFingerprint records only where this file's original may go.
// It also pins a reference-only decision, so enabling a reader in a second
// window or after queueing cannot silently authorize an additional request.
func MediaDeliveryFingerprint(target Target, reader MediaReader, send bool) string {
	var direct string
	if send && reader == (MediaReader{}) {
		target.RequiredCapabilities = nil
		direct = RouteKey(target)
	}
	payload, _ := json.Marshal(struct {
		Reader MediaReader
		Direct string
	}{reader, direct})
	sum := sha256.Sum256(payload)
	return hex.EncodeToString(sum[:])
}

var ErrMediaDeliveryChanged = errors.New("附件接收模型已变更，请核对后重新发送")

// The budget is shared by the composer, draft admission and the actual
// dispatch. Reference-only inputs and on-demand image views do not spend it.
const MaxMediaInputBytes = 20 << 20

type MediaInputBudget struct {
	count int
	total int64
}

func (b *MediaInputBudget) Include(size int64) error {
	if b.count >= 4 || size <= 0 || size > MaxMediaInputBytes-b.total {
		return errors.New("一次最多处理 4 个非空媒体附件，合计不超过 20 MiB")
	}
	b.count++
	b.total += size
	return nil
}

func (r MediaReader) ResolveFile(connections []ModelConnection, mime string) (Target, string, error) {
	kind := InputMediaKind(mime)
	c, m, err := r.Resolve(connections, kind)
	if err != nil {
		return Target{}, "", err
	}
	inputs := c.MediaInputs(m)
	if !inputs.Accepts(mime) || !inputs.acceptsOriginal(kind, mime) {
		return Target{}, "", fmt.Errorf("%s不支持 %s，请更换附件或托底模型", kind.Label(), mime)
	}
	return c.Target(m), c.Name + " · " + m.ID, nil
}

// The native image viewer may convert an original into a scaled PNG. A
// selected reader receives the original bytes, so enforce its wire format.
func (s MediaInputs) acceptsOriginal(kind MediaKind, mime string) bool {
	if kind == MediaImage && s.Protocol == "anthropic" {
		switch mime {
		case "image/jpeg", "image/png", "image/gif", "image/webp":
			return true
		default:
			return false
		}
	}
	return true
}
