package bootstrap

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
	"github.com/QuincySx/Alva/platform/storage"
)

const (
	teamsModuleName       = "teams"
	companionsModuleName  = "companions"
	botTriggersModuleName = "bot-triggers"
)

type botSelection struct {
	teamStore       hub.TeamStore
	companionStore  hub.CompanionStore
	botTriggerStore hub.BotTriggerClaimStore
}

func selectBotStores(store CoreProductStorage, features FeatureSet) (botSelection, error) {
	var sel botSelection
	if !features.Bot {
		if features.BotTriggers == FeatureEnabled {
			return sel, errors.New(`hub module "bot-triggers" requires Bot (CompanionService) to be enabled`)
		}
		return sel, nil
	}
	teamStore, ok := store.(hub.TeamStore)
	if !ok || storage.Missing(teamStore) {
		return sel, errors.New(`hub module "bot" requires hub.TeamStore`)
	}
	companionStore, ok := store.(hub.CompanionStore)
	if !ok || storage.Missing(companionStore) {
		return sel, errors.New(`hub module "bot" requires hub.CompanionStore`)
	}
	sel.teamStore = teamStore
	sel.companionStore = companionStore

	switch features.BotTriggers {
	case FeatureDisabled:
		return sel, nil
	case FeatureEnabled:
		trigStore, ok := store.(hub.BotTriggerClaimStore)
		if !ok || storage.Missing(trigStore) {
			return sel, errors.New(`hub module "bot-triggers" requires hub.BotTriggerClaimStore`)
		}
		sel.botTriggerStore = trigStore
	default:
		if trigStore, ok := store.(hub.BotTriggerClaimStore); ok && !storage.Missing(trigStore) {
			sel.botTriggerStore = trigStore
		}
	}
	return sel, nil
}

func newCompanionsModule(service *product.CompanionService) Module {
	return Module{
		Name:  companionsModuleName,
		Close: service.Close,
	}
}

func newTeamsModule(coord *product.TeamCoordinator) Module {
	return Module{
		Name:  teamsModuleName,
		Close: coord.Close,
	}
}

func newBotTriggersModule(coord *product.BotTriggerCoordinator, store hub.BotTriggerClaimStore) Module {
	probe, hasProbe := store.(scheduledBotTriggersReader)
	var hasWork func(context.Context) (bool, error)
	if hasProbe {
		hasWork = probe.HasScheduledBotTriggers
	}
	return Module{
		Name:  botTriggersModuleName,
		After: []string{companionsModuleName},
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
