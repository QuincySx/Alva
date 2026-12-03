// INPUT: Explicit user-pasted PNG bytes, draft scope, durable file catalog and private capture directory.
// OUTPUT: Immutable original-byte capture with SHA-256 chunk receipts, or a bounded validation rejection.
// POS: [L7 Hub product] Pasted images store original bytes only; no compression, model delivery, session or host path grant.
package product

import (
	"bytes"
	"context"
	"errors"
	"image/png"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/platform/system/media"
)

// CaptureComposerImage retains PNG bytes the user explicitly pasted. Header
// probing bounds the declared dimensions first, so the strict full decode
// allocates inside the same 65535px edge and 16 megapixel budget. The shared
// capture path keeps the original bytes and chunk hashes unchanged; nothing is
// compressed, delivered to a model or granted any authority beyond the private
// original. Decode itself is not OS-cancellable, so cancellation is checked
// before probing and again before the catalog commit.
// Decoded pixels are used only for validation and discarded; no derivative is produced.
func (s *HubService) CaptureComposerImage(ctx context.Context, scope hub.ComposerDraftScope, data []byte) (hub.ComposerFile, error) {
	if err := ctx.Err(); err != nil {
		return hub.ComposerFile{}, err
	}
	if err := scope.Validate(); err != nil {
		return hub.ComposerFile{}, err
	}
	if len(data) == 0 || len(data) > media.MaxInput {
		return hub.ComposerFile{}, errors.New("pasted image must be PNG bytes of 1..20 MiB")
	}
	probe, err := media.ProbeImage(ctx, data, "image/png")
	if err != nil {
		return hub.ComposerFile{}, err
	}
	decoded, err := png.Decode(bytes.NewReader(data))
	if err != nil {
		return hub.ComposerFile{}, errors.New("pasted PNG is incomplete or invalid; capture was not saved")
	}
	if decoded.Bounds().Dx() != probe.Width || decoded.Bounds().Dy() != probe.Height {
		return hub.ComposerFile{}, errors.New("pasted PNG header and decoded pixels disagree; capture was not saved")
	}
	if err = ctx.Err(); err != nil {
		return hub.ComposerFile{}, err
	}
	store, err := s.composerFileStore()
	if err != nil {
		return hub.ComposerFile{}, err
	}
	return s.captureComposerInput(ctx, store, scope, "pasted-image.png", "", int64(len(data)), bytes.NewReader(data), false, nil)
}
