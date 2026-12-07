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

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/credential/sqlite"
	database "github.com/hubloo/remember/internal/database/sqlite"
)

func TestModuleKeepsTheCredentialsInTheDatabaseOfTheServer(t *testing.T) {
	var r credential.Repository
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		database.Module,
		sqlite.Module,
		fx.Populate(&r),
	)
	app.RequireStart()
	defer app.RequireStop()

	rows, err := r.List(t.Context(), 1)

	require.NoError(t, err)
	assert.Empty(t, rows)
	at := time.Unix(1_800_000_000, 0)
	_, err = r.Fail(t.Context(), 1, credential.ClaudeCode, []byte("sealed"), credential.FailureRefused, at, at)
	require.NoError(t, err)
}
