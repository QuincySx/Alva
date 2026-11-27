// INPUT: An explicit bootstrap recipe, the committed connections service and exact saved target.
// OUTPUT: An immutable per-attempt provider recipe, including declared image capability and the remaining saved keys for relay.
// POS: [L7 composition] Resolves current connection credentials without changing a process default or discovering accounts.
package bootstrap

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
	"github.com/QuincySx/Alva/apps/hub/product"
)

func resolveConnectionConfig(ctx context.Context, base Config, connections *product.ConnectionsService, target hub.Target) (Config, error) {
	if !product.IsConnectionTarget(target) {
		return base, nil
	}
	if connections == nil {
		return Config{}, errors.New("model connection service is unavailable")
	}
	resolved, err := connections.ResolveTargetKeys(ctx, target)
	if err != nil {
		return Config{}, err
	}
	base.Demo = false
	base.ProviderKind = resolved.Kind
	base.Provider = resolved.Config
	base.ImageCapable = resolved.ImageCapable
	base.FallbackKeys = resolved.FallbackKeys
	return base, nil
}
