package bootstrap

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/storage"
)

const automationsModuleName = "automations"

func selectAutomationsStore(store CoreProductStorage, features FeatureSet) (hub.AutomationStore, error) {
	if !features.AutomationsEnabled() {
		return nil, nil
	}
	autoStore, ok := store.(hub.AutomationStore)
	if !ok || storage.Missing(autoStore) {
		return nil, errors.New(`hub module "automations" requires hub.AutomationStore`)
	}
	return autoStore, nil
}

func newAutomationsModule(coord *product.AutomationCoordinator, store hub.AutomationStore) Module {
	probe, hasProbe := store.(scheduledAutomationsReader)
	var hasWork func(context.Context) (bool, error)
	if hasProbe {
		hasWork = probe.HasScheduledAutomations
	}
	return Module{
		Name: automationsModuleName,
		Start: func(ctx context.Context) error {
			if err := ctx.Err(); err != nil {
				return err
			}
			return coord.Start()
		},
		HasWork: hasWork,
		Close:   coord.Close,
	}
}
