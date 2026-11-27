// INPUT: context, errors, platform/host Controller admission, harness PendingService, kernel/bus.
// OUTPUT: Steer and Messages for optional steering of the admitted active root run.
// POS: [L6 application shared] Application-owned adapter that keeps harness types out of the native execution host.
package steering

import (
	"context"
	"errors"

	"github.com/QuincySx/Alva/harness"
	"github.com/QuincySx/Alva/platform/host"
	"github.com/QuincySx/Alva/sdk/kernel/bus"
)

// ErrUnavailable means the admitted runner exposes no pending message service.
var ErrUnavailable = errors.New("runner has no pending message plugin")

// Steer enqueues text for the next model boundary of the active root run id.
// The host admits the run; the pending service enforces its own run ownership,
// so a run that ends between admission and enqueue is rejected, never replayed.
func Steer(ctx context.Context, controller *host.Controller, id, text string) (harness.PendingMessage, error) {
	service, err := resolve(controller, id)
	if err != nil {
		return harness.PendingMessage{}, err
	}
	return service.Enqueue(ctx, text)
}

// Messages returns the pending snapshot of the active root run id.
func Messages(controller *host.Controller, id string) ([]harness.PendingMessage, error) {
	service, err := resolve(controller, id)
	if err != nil {
		return nil, err
	}
	return service.Snapshot(false), nil
}

func resolve(controller *host.Controller, id string) (*harness.PendingService, error) {
	if controller == nil {
		return nil, host.ErrControllerClosed
	}
	handle, err := controller.ActiveRunBus(id)
	if errors.Is(err, host.ErrRunNotActive) {
		return nil, harness.ErrPendingInactive
	}
	if errors.Is(err, host.ErrBusUnavailable) {
		return nil, ErrUnavailable
	}
	if err != nil {
		return nil, err
	}
	service, ok := bus.Resolve[*harness.PendingService](handle)
	if !ok {
		return nil, ErrUnavailable
	}
	return service, nil
}
