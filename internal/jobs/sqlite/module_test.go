package sqlite_test

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/jobs/sqlite"
)

func TestModuleKeepsTheAttemptsInTheDatabaseOfTheServer(t *testing.T) {
	var ledger jobs.Ledger
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		database.Module,
		sqlite.Module,
		fx.Populate(&ledger),
	)
	app.RequireStart()
	defer app.RequireStop()
	a := jobs.Attempts{Work: "journal", Key: "a", Count: 1, Error: "MODEL_FAILED", NextAt: time.Unix(1_800_000_000, 0).UTC()}

	require.NoError(t, ledger.Put(t.Context(), a))

	listed, err := ledger.List(t.Context(), "journal")
	require.NoError(t, err)
	assert.Equal(t, []jobs.Attempts{a}, listed)
}
