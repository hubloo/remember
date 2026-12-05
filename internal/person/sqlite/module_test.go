package sqlite_test

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/person/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

func TestModuleBindsTheRepositoriesToTheUnitsOfWork(t *testing.T) {
	var s store.Store
	var people store.Repository[person.PersonRepository]
	var machines store.Repository[person.MachineRepository]
	var codes store.Repository[person.CodeRepository]
	app := fxtest.New(t,
		fx.Supply(database.Path(filepath.Join(t.TempDir(), "server", "remember.db")), zerolog.Nop()),
		database.Module,
		storesqlite.Module,
		sqlite.Module,
		fx.Populate(&s, &people, &machines, &codes),
	)
	app.RequireStart()
	defer app.RequireStop()

	require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		ada, err := people(tx).Add(ctx, "ada", at)
		require.NoError(t, err)
		_, err = machines(tx).Add(ctx, ada.ID, "laptop", []byte{1}, at)
		require.NoError(t, err)
		return codes(tx).Add(ctx, person.Code{ID: "code", PersonID: ada.ID, ExpiresAt: at.Add(time.Minute)})
	}))
	require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		pending, err := codes(tx).Pending(ctx, at)
		assert.True(t, pending)
		return err
	}))
}
