package product

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/integration/engine"
)

func (s *HubService) SubmitComposerFileDraft(ctx context.Context, id, prompt string, selections []ComposerPreparation, legacy []DraftReferenceSelection, captured []ComposerFileSelection) (string, error) {
	return s.SubmitTranslatedComposerFileDraft(ctx, id, prompt, prompt, selections, legacy, captured)
}

// SubmitTranslatedComposerFileDraft records displayText as the user's visible
// transcript message while delivering enginePrompt to the active engine once
// (preserving prompt prefix cache stability across future turns).
func (s *HubService) SubmitTranslatedComposerFileDraft(ctx context.Context, id, displayText, enginePrompt string, selections []ComposerPreparation, legacy []DraftReferenceSelection, captured []ComposerFileSelection) (string, error) {
	if displayText == "" {
		displayText = enginePrompt
	}
	if len(captured) == 0 {
		if displayText == enginePrompt {
			return s.submitDraft(ctx, id, enginePrompt, selections, legacy)
		}
		return s.submitTranslatedDraftWithFiles(ctx, id, enginePrompt, selections, legacy, nil, displayText)
	}
	modelPrompt, inputs, err := s.prepareComposerFileDraft(ctx, id, enginePrompt, legacy, captured)
	if err != nil {
		return "", err
	}
	if displayText == enginePrompt {
		return s.submitDraftWithFiles(ctx, id, modelPrompt, selections, legacy, inputs, displayText)
	}
	return s.submitTranslatedDraftWithFiles(ctx, id, modelPrompt, selections, legacy, inputs, displayText)
}

func (s *HubService) prepareComposerFileDraft(ctx context.Context, id, prompt string, legacy []DraftReferenceSelection, captured []ComposerFileSelection) (string, []engine.InputFile, error) {
	if len(captured) == 0 {
		return prompt, nil, nil
	}
	if len(captured)+len(legacy) > 8 {
		return "", nil, errors.New("at most eight captured files or legacy references may be submitted")
	}
	for _, selection := range captured {
		file, err := s.selectedComposerFile(ctx, selection)
		if err != nil {
			return "", nil, err
		}
		if err = s.ValidateComposerFileOwner(ctx, id, file); err != nil {
			return "", nil, err
		}
	}
	detail, err := s.Store.Detail(ctx, id)
	if err != nil {
		return "", nil, err
	}
	branch, err := ActiveBranch(detail)
	if err != nil {
		return "", nil, err
	}
	descriptor, ok := s.Runtime.Descriptor(branch.Target.EngineID)
	if !ok || descriptor.Runtime == nil || !descriptor.Runtime.Capabilities().FileInputs {
		return "", nil, engine.ErrUnsupported
	}
	// Keep capture/verification facts in the typed inputs. Only expose the
	// identifiers the agent needs to decide which attachment to inspect.
	type attachment struct {
		Name    string `json:"name"`
		Type    string `json:"media_type"`
		Bytes   int64  `json:"bytes"`
		URI     string `json:"uri"`
		TextURI string `json:"text_uri,omitempty"`
	}
	var index []attachment
	var inputs []engine.InputFile
	for _, selection := range captured {
		f, err := s.selectedComposerFile(ctx, selection)
		if err != nil {
			return "", nil, err
		}
		path, err := s.ComposerFilePrivatePath(ctx, selection, false)
		if err != nil {
			return "", nil, err
		}
		reference := composerReference(f, false)
		input := engine.InputFile{DeliveryFingerprint: selection.DeliveryFingerprint, ID: f.ID, Name: f.Name, URI: reference.URI, Path: path, MediaType: f.MediaType, SHA256: f.SHA256, Bytes: f.Bytes}
		if f.Text {
			input.TextURI, input.TextPath, input.TextSHA256, input.TextBytes = input.URI, input.Path, input.SHA256, input.Bytes
		} else if f.TextKey != "" {
			textPath, err := s.ComposerFilePrivatePath(ctx, selection, true)
			if err != nil {
				return "", nil, err
			}
			input.TextURI = composerReference(f, true).URI
			input.TextPath = textPath
			input.TextSHA256 = f.TextSHA256
			input.TextBytes = f.TextBytes
		}
		inputs = append(inputs, input)
		entry := attachment{Name: f.Name, Type: f.MediaType, Bytes: f.Bytes, URI: input.URI}
		if input.TextURI != input.URI {
			entry.TextURI = input.TextURI
		}
		index = append(index, entry)
	}
	if err = engine.ValidateInputFiles(inputs); err != nil {
		return "", nil, err
	}
	if err := s.bindMediaDeliveries(ctx, id, branch.Target, inputs); err != nil {
		return "", nil, err
	}
	manifest, err := json.Marshal(index)
	if err != nil {
		return "", nil, err
	}
	return prompt + "\n\n[Attached files. Read or search only as needed for the task.]\n" + string(manifest), inputs, nil
}

// Compare the composer's preview to current settings before consuming its
// draft. For non-UI submissions this is the first delivery decision. Pin it
// on the typed file, including for workers that may run much later.
func (s *HubService) bindMediaDeliveries(ctx context.Context, id string, target hub.Target, files []engine.InputFile) error {
	var entries []hub.ModelConnection
	var support hub.MediaInputs
	var readers hub.MediaFallback
	var budget hub.MediaInputBudget
	loaded := false
	for i := range files {
		file := &files[i]
		if !hub.NativeMediaTarget(target) || hub.InputMediaKind(file.MediaType) == "" {
			if file.DeliveryFingerprint != "" {
				return hub.ErrMediaDeliveryChanged
			}
			continue
		}
		if !loaded {
			settings, err := s.EffectiveSettings(ctx, id)
			if err != nil {
				return err
			}
			readers = settings.MediaFallback
			if s.Connections != nil {
				entries = s.Connections.Snapshot()
			}
			support = hub.MediaInputsFor(target, entries, s.launchImageCapable)
			loaded = true
		}
		reader, send := readers.Delivery(support, file.MediaType)
		key := hub.MediaDeliveryFingerprint(target, reader, send)
		if file.DeliveryFingerprint != "" && file.DeliveryFingerprint != key {
			return hub.ErrMediaDeliveryChanged
		}
		file.DeliveryFingerprint = key
		if !send {
			continue
		}
		if reader != (hub.MediaReader{}) {
			if _, _, err := reader.ResolveFile(entries, file.MediaType); err != nil {
				return err
			}
		}
		if err := budget.Include(file.Bytes); err != nil {
			return err
		}
	}
	return nil
}
