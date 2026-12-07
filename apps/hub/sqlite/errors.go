package sqlite

import (
	"database/sql"
	"errors"

	"github.com/QuincySx/Alva/apps/hub"
)

func normalizeStoreError(err error) error {
	if errors.Is(err, sql.ErrNoRows) && !errors.Is(err, hub.ErrNotFound) {
		return errors.Join(hub.ErrNotFound, err)
	}
	return err
}
