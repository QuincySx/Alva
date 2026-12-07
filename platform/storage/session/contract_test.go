package session

import (
	"github.com/QuincySx/Alva/sdk/kernel/abi"
	"github.com/QuincySx/Alva/sdk/kernel/abi/sessiontest"
	"testing"
)

func TestSQLiteSessionContract(t *testing.T) {
	t.Parallel()
	sessiontest.Run(t, func(t *testing.T) abi.PersistentSession { _, log := repoSession(t); return log })
}
