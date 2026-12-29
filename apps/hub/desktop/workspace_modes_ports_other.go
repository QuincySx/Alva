//go:build desktop && !darwin

package hubdesktop

import (
	"context"

	"github.com/QuincySx/Alva/apps/hub/workbench"
)

func scanLocalListeningPorts(_ context.Context) []workbench.ListeningPort {
	return nil
}
