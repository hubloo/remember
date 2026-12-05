package sqlite_test

import (
	"context"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/store/sqlite"
	"github.com/hubloo/remember/internal/store/storetest"
)

func TestContract(t *testing.T) {
	storetest.Run(t, func(t *testing.T) (store.Store, int64, int64) {
		db := sqlitetest.Open(t)
		return sqlite.New(db, zerolog.Nop()), sqlitetest.AddPerson(t, db, "owner"), sqlitetest.AddPerson(t, db, "other")
	})
}

func TestAUnitOfWorkFailsOnAClosedDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	require.NoError(t, db.Close())

	err := sqlite.New(db, zerolog.Nop()).WithTx(t.Context(), func(context.Context, store.Tx) error { return nil })

	require.ErrorContains(t, err, "begin a unit of work")
}
