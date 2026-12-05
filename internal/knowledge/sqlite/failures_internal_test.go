package sqlite

import (
	"context"
	"database/sql"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// calls calls every method of the repositories on conn for person, and returns their errors by
// name.
func calls(ctx context.Context, conn storesqlite.Conn, person int64) map[string]error {
	f, d, w := newFacts(conn), newDrafts(conn), newRewrites(conn)
	errs := map[string]error{}
	_, errs["facts.Add"] = f.Add(ctx, person, knowledge.Fact{Statement: "A fact."})
	_, errs["facts.Get"] = f.Get(ctx, person, []int64{1})
	_, errs["facts.Active"] = f.Active(ctx, person, records.Place{Level: records.LevelUser})
	errs["facts.SetState"] = f.SetState(ctx, person, 1, records.StateActive, 0)
	errs["facts.AddSources"] = f.AddSources(ctx, person, 1, []int64{2})
	_, errs["facts.SourcedBy"] = f.SourcedBy(ctx, person, 2)
	errs["facts.DropSource"] = f.DropSource(ctx, person, 2)
	errs["facts.ClearReplacedBy"] = f.ClearReplacedBy(ctx, person, 2)
	_, _, errs["facts.Find"] = f.Find(ctx, person, "", time.Time{}, "A fact.")
	errs["facts.Update"] = f.Update(ctx, person, knowledge.Fact{ID: 1})
	errs["facts.Delete"] = f.Delete(ctx, person, 1)
	_, errs["drafts.Add"] = d.Add(ctx, person, knowledge.Draft{Statement: "A draft."})
	_, errs["drafts.Get"] = d.Get(ctx, person, 1)
	_, errs["drafts.SourcedBy"] = d.SourcedBy(ctx, person, 2)
	errs["drafts.DropSource"] = d.DropSource(ctx, person, 2)
	errs["drafts.Update"] = d.Update(ctx, person, knowledge.Draft{ID: 1})
	errs["drafts.Delete"] = d.Delete(ctx, person, 1)
	_, errs["drafts.Due"] = d.Due(ctx, 1)
	_, errs["rewrites.Add"] = w.Add(ctx, person, knowledge.Rewrite{})
	_, errs["rewrites.Get"] = w.Get(ctx, person, 1)
	_, errs["rewrites.Holds"] = w.Holds(ctx, person, 1)
	_, errs["rewrites.Miss"] = w.Miss(ctx, person, 1)
	errs["rewrites.Delete"] = w.Delete(ctx, person, 1)
	_, errs["rewrites.Due"] = w.Due(ctx, 1)
	return errs
}

func TestOutsideUnitsOfWorkTheRepositoriesRefuseTheCtxOfOne(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "owner")

	for name, err := range calls(store.ContextInTx(t.Context()), storesqlite.NewConn(db), person) {
		require.ErrorIs(t, err, store.ErrNested, name)
	}
}

func TestTheRepositoriesFailWithTheirDatabase(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "owner")
	for _, table := range []string{"facts", "drafts", "rewrites"} {
		_, err := db.ExecContext(t.Context(), "DROP TABLE "+table)
		require.NoError(t, err)
	}

	for name, err := range calls(t.Context(), storesqlite.NewConn(db), person) {
		require.Error(t, err, name)
	}
}

func TestTheRepositoriesRefuseRowsTheyCannotRead(t *testing.T) {
	db := sqlitetest.Open(t)
	person := sqlitetest.AddPerson(t, db, "owner")
	exec := func(query string, args ...any) {
		t.Helper()
		_, err := db.ExecContext(t.Context(), query, args...)
		require.NoError(t, err)
	}
	exec(`INSERT INTO facts (id, person_id, statement, level, place_key, project_key, project_organization,
		project_name, nature, origin, why, sources, state, created_at)
		VALUES (1, ?, '', 'user', '', '', '', '', 'rule', 'observed', '', '{}', 'active', 0)`, person)
	exec(`INSERT INTO drafts (id, person_id, statement, level, place_key, project_key, project_organization,
		project_name, nature, origin, why, sources, created_at)
		VALUES (1, ?, '', 'user', '', '', '', '', 'rule', 'observed', '', '{}', 0)`, person)
	exec(`INSERT INTO rewrites (id, person_id, forgotten_id, forgotten_kind, forgotten_agent, forgotten_session,
		forgotten_fields, records, drafts) VALUES (1, ?, 9, 'fact', '', '', '[]', '[]', '[]'),
		(2, ?, 9, 'fact', '', '', '{}', '{}', '[]'), (3, ?, 9, 'fact', '', '', '{}', '[]', '{}')`,
		person, person, person)
	conn := storesqlite.NewConn(db)
	ctx := t.Context()

	_, err := newFacts(conn).Get(ctx, person, []int64{1})
	require.Error(t, err)
	require.Error(t, newFacts(conn).AddSources(ctx, person, 1, []int64{2}))
	_, err = newDrafts(conn).Get(ctx, person, 1)
	require.Error(t, err)
	_, err = newRewrites(conn).Get(ctx, person, 1)
	require.ErrorContains(t, err, "the text it keeps")
	for _, id := range []int64{2, 3} {
		_, err = newRewrites(conn).Get(ctx, person, id)
		require.ErrorContains(t, err, "a list of ids", id)
	}
}

func TestAFactOfANatureNotKnownComesLast(t *testing.T) {
	assert.Equal(t, 0, natureRank(records.NatureRule))
	assert.Equal(t, len(records.Natures()), natureRank("gossip"))
}

func TestAnIDOfNoRecordIsNull(t *testing.T) {
	assert.Equal(t, sql.NullInt64{}, nullID(0))
	assert.Equal(t, sql.NullInt64{Int64: 7, Valid: true}, nullID(7))
}
