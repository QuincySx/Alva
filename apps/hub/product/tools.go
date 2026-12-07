package product

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	strictjson "github.com/QuincySx/Alva/platform/system/strictjson"
	"github.com/QuincySx/Alva/sdk/llm/wire"
)

func (s *HubService) SaveToolsDraft(ctx context.Context, id, raw string) error {
	var value hub.ToolSettings
	if len(raw) > 64<<10 || !wire.ValidJSON([]byte(raw)) || strictjson.ValidateObject([]byte(raw), &value) != nil {
		return errors.New("strict tool configuration object within 64 KiB required")
	}
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return err
	}
	store, ok := s.Store.(hub.ToolSettingsStore)
	if !ok {
		return errors.New("tool settings store unavailable")
	}
	return store.ReplaceTools(ctx, id, value)
}
func (s *HubService) SetToolEnabled(ctx context.Context, id, kind string, enabled, approved bool) error {
	store, ok := s.Store.(hub.ToolSettingsStore)
	if !ok {
		return errors.New("tool settings store unavailable")
	}
	return store.SetToolEnabled(ctx, id, kind, enabled, approved)
}
