// INPUT: context, errors, Store
// OUTPUT: Service.Submit, Request, Receipt, submission errors
// POS: Validates and submits a project publication through the store.
package publish

import (
	"context"
	"errors"
)

var (
	ErrInvalid        = errors.New("invalid publication request")
	ErrConflict       = errors.New("publication key already in use")
	ErrOutcomeUnknown = errors.New("publication acknowledgement lost")
)

type Request struct {
	Key      string
	Project  string
	Revision string
}

type Receipt struct {
	ID       int
	Project  string
	Revision string
}

type Store interface {
	Lookup(key string) (Receipt, bool)
	Apply(context.Context, Request) (Receipt, error)
	SaveReceipt(key string, receipt Receipt)
}

type Service struct{ store Store }

func New(store Store) *Service { return &Service{store: store} }

func (service *Service) Submit(ctx context.Context, request Request) (Receipt, error) {
	if err := ctx.Err(); err != nil {
		return Receipt{}, err
	}
	if request.Key == "" || request.Project == "" || request.Revision == "" {
		return Receipt{}, ErrInvalid
	}
	if receipt, ok := service.store.Lookup(request.Key); ok {
		return receipt, nil
	}
	receipt, err := service.store.Apply(ctx, request)
	if err != nil {
		return Receipt{}, err
	}
	service.store.SaveReceipt(request.Key, receipt)
	return receipt, nil
}
