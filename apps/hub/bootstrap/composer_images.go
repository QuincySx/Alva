// INPUT: Admitted composer media selections, session-scoped references and authenticated captured originals
// OUTPUT: A native media source resolver for attachments explicitly submitted in this native session
// POS: [L7 Hub assembly] Retains only the selection on send and materializes native provenance on demand
package bootstrap

import (
	"context"
	"errors"
	"strings"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/integration/engine"
	"github.com/QuincySx/Alva/platform/storage"
)

const composerMediaReferenceKind = "composer-media-reference"

// ComposerFileReferences already verified each typed input against the product
// catalog and the actual owner. Retain the exact grants on the native session so
// a later turn can open the same attachment without resending it.
func (a *Application) composerMediaResolver(ctx context.Context, request engine.Request, nativeID string) (func(context.Context, string) (string, error), error) {
	for _, file := range request.InputFiles {
		kind, _, _ := strings.Cut(file.MediaType, "/")
		if kind != "image" && kind != "audio" && kind != "video" {
			continue
		}
		_, err := a.Repository.PutArtifact(ctx, request.OwnerID, nativeID, storage.ArtifactInput{Kind: composerMediaReferenceKind, Name: file.ID, MediaType: "text/plain", Processing: "Explicitly submitted composer file digest; no content delivered", Data: []byte(file.SHA256), Text: true})
		if err != nil {
			return nil, err
		}
	}
	references, err := a.Repository.PageArtifacts(ctx, request.OwnerID, nativeID, composerMediaReferenceKind, "", 0, 0, 1)
	if err != nil || len(references.Entries) == 0 {
		return nil, err
	}
	owner := request.OwnerID
	return func(ctx context.Context, uri string) (string, error) {
		return a.resolveComposerMedia(ctx, owner, nativeID, uri)
	}, nil
}

func (a *Application) resolveComposerMedia(ctx context.Context, owner, nativeID, uri string) (string, error) {
	id, ok := strings.CutPrefix(uri, "composer://")
	if !ok || !strings.HasPrefix(id, "file-") || strings.ContainsAny(id, "/\\\x00") {
		return "", storage.ErrNotFound
	}
	page, err := a.Repository.PageArtifacts(ctx, owner, nativeID, composerMediaReferenceKind, id, 0, 0, 1)
	if err != nil {
		return "", err
	}
	if len(page.Entries) != 1 {
		return "", storage.ErrNotFound
	}
	_, data, err := a.Repository.ReadArtifactFull(ctx, owner, nativeID, page.Entries[0].Info.Reference().URI, 1024)
	if err != nil {
		return "", err
	}
	catalog, ok := a.Service.Store.(hub.ComposerFileStore)
	if !ok {
		return "", errors.New("captured media catalog is unavailable")
	}
	file, err := catalog.ComposerFile(ctx, id)
	if err != nil {
		return "", err
	}
	if file.SHA256 != string(data) {
		return "", hub.ErrComposerFileChanged
	}
	if err = a.Service.ValidateComposerFileOwner(ctx, owner, file); err != nil {
		return "", err
	}
	selection := product.SelectedComposerFile(file)
	original := make([]byte, 0, file.Bytes)
	for offset := int64(0); offset < file.Bytes; {
		part, err := a.Service.ReadComposerFile(ctx, selection, false, offset, hub.ComposerFileReadBytes)
		if err != nil {
			return "", err
		}
		if part.NextOffset <= offset || part.NextOffset > file.Bytes || int64(len(part.Data)) != part.NextOffset-offset {
			return "", hub.ErrComposerFileChanged
		}
		original = append(original, part.Data...)
		offset = part.NextOffset
	}
	source, err := a.Repository.PutArtifact(ctx, owner, nativeID, storage.ArtifactInput{Kind: "input-attachment", Name: file.Name, MediaType: file.MediaType, Processing: "Composer original " + uri, Data: original})
	if err != nil {
		return "", err
	}
	if source.Bytes != file.Bytes || source.SHA256 != string(data) {
		return "", hub.ErrComposerFileChanged
	}
	return source.Reference().URI, nil
}
