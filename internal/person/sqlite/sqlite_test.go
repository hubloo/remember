package sqlite_test

import (
	"context"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/person/persontest"
	"github.com/hubloo/remember/internal/person/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var at = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

func TestContract(t *testing.T) {
	persontest.Run(t, func(t *testing.T) person.Repositories {
		return sqlite.Repositories(storesqlite.New(sqlitetest.Open(t), zerolog.Nop()))
	})
}

func TestTheRepositoriesOutsideUnitsOfWorkRefuseTheContextOfOne(t *testing.T) {
	db := sqlitetest.Open(t)
	s := storesqlite.New(db, zerolog.Nop())
	people, machines, codes := sqlite.Outside(db)

	require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, _ store.Tx) error {
		for _, err := range failures(ctx, people, machines, codes) {
			require.ErrorIs(t, err, store.ErrNested)
		}
		return nil
	}))
}

func TestTheRepositoriesSayWhatFailedOnAClosedDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	people, machines, codes := sqlite.Outside(db)
	require.NoError(t, db.Close())

	for _, err := range failures(t.Context(), people, machines, codes) {
		require.ErrorContains(t, err, "sql: database is closed")
	}
}

// failures calls every method of the repositories, and returns what each failed with.
func failures(ctx context.Context, people person.PersonRepository, machines person.MachineRepository, codes person.CodeRepository) []error {
	_, addPerson := people.Add(ctx, "ada", at)
	_, getPerson := people.Get(ctx, 1)
	_, byName := people.ByName(ctx, "ada")
	_, listPeople := people.List(ctx)
	_, addMachine := machines.Add(ctx, 1, "laptop", []byte{1}, at)
	_, getMachine := machines.Get(ctx, 1)
	_, byKey := machines.ByKey(ctx, []byte{1})
	_, own := machines.Own(ctx)
	_, ofPerson := machines.OfPerson(ctx, 1)
	_, listMachines := machines.List(ctx)
	removeMachine := machines.Remove(ctx, 1, at)
	markSeen := machines.MarkSeen(ctx, 1, 1, at)
	addCode := codes.Add(ctx, person.Code{ID: "code", PersonID: 1, ExpiresAt: at, UsedAt: at})
	_, getCode := codes.Get(ctx, "code")
	failCode := codes.Fail(ctx, "code")
	useCode := codes.Use(ctx, "code", at)
	_, pending := codes.Pending(ctx, at)
	prune := codes.Prune(ctx, at)
	return []error{
		addPerson, getPerson, byName, listPeople,
		addMachine, getMachine, byKey, own, ofPerson, listMachines, removeMachine, markSeen,
		addCode, getCode, failCode, useCode, pending, prune,
	}
}

func TestACodeWhoseHashIsDamagedIsNotRead(t *testing.T) {
	db := sqlitetest.Open(t)
	ada := sqlitetest.AddPerson(t, db, "ada")
	_, err := db.ExecContext(t.Context(), `INSERT INTO pairing_codes
		(id, person_id, secret_sha256, created_at, expires_at) VALUES ('code', ?, x'0102', 0, 0)`, ada)
	require.NoError(t, err)
	_, _, codes := sqlite.Outside(db)

	_, err = codes.Get(t.Context(), "code")

	require.ErrorContains(t, err, "its hash has 2 bytes, not 32")
}
