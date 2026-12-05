package sqlite_test

import (
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/database/migrations"
	databasesqlite "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/doctor"
	"github.com/hubloo/remember/internal/doctor/sqlite"
	"github.com/hubloo/remember/internal/jobs"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
)

// serverHome returns a home folder whose server keeps attempts in its database.
func serverHome(t *testing.T, attempts ...jobs.Attempts) config.Home {
	t.Helper()
	home := config.Home{Dir: t.TempDir()}
	db, err := databasesqlite.Open(t.Context(), home.Database())
	require.NoError(t, err)
	defer func() { _ = db.Close() }()
	_, err = databasesqlite.Migrate(t.Context(), db, migrations.SQLite)
	require.NoError(t, err)
	for _, a := range attempts {
		require.NoError(t, jobssqlite.NewLedger(db).Put(t.Context(), a))
	}
	return home
}

func TestLedgerReadsTheItemsSetAside(t *testing.T) {
	t.Parallel()
	setAside := time.Date(2026, 12, 4, 21, 36, 0, 0, time.UTC)
	home := serverHome(t,
		jobs.Attempts{Work: "journal.write", Key: "1", Count: 5, Error: "MODEL_UNAVAILABLE", NextAt: setAside, SetAsideAt: setAside},
		jobs.Attempts{Work: "journal.write", Key: "2", Count: 2, Error: "MODEL_UNAVAILABLE", NextAt: setAside},
	)

	all, err := sqlite.NewLedger(home).SetAside(t.Context())

	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, "1", all[0].Key)
	assert.Equal(t, setAside, all[0].SetAsideAt)
}

func TestLedgerFailsWithoutADatabase(t *testing.T) {
	t.Parallel()
	home := config.Home{Dir: t.TempDir()}

	_, err := sqlite.NewLedger(home).SetAside(t.Context())

	require.ErrorIs(t, err, fs.ErrNotExist)
	assert.NoDirExists(t, filepath.Dir(home.Database()), "nothing made")
}

func TestModuleGivesTheLedgerToTheDoctor(t *testing.T) {
	t.Parallel()
	var ledger doctor.Ledger

	app := fx.New(fx.NopLogger, fx.Supply(config.Home{Dir: t.TempDir()}), sqlite.Module, fx.Populate(&ledger))

	require.NoError(t, app.Err())
	assert.NotNil(t, ledger)
}
