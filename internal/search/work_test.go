package search_test

import (
	"context"
	"database/sql"
	"fmt"
	"strconv"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/jobs/jobstest"
	jobssqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/mocks"
	"github.com/hubloo/remember/internal/search/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

// people is the index of several people on SQLite, and the work that embeds their documents.
type people struct {
	db        *sql.DB
	store     store.Store
	documents store.Repository[search.Documents]
	embedder  *fixed
	work      jobs.Work
	queued    int
}

func newPeople(t *testing.T) *people {
	t.Helper()
	db := sqlitetest.Open(t)
	vectors := sqlite.NewVectors(db)
	p := &people{
		db:        db,
		store:     storesqlite.New(db, zerolog.Nop()),
		documents: sqlite.BindDocuments(asleep{}),
		embedder:  newFixed(nil),
	}
	p.work = search.NewEmbedWork(search.NewSearcher(sqlite.NewIndex(db, zerolog.Nop()), vectors, p.embedder), vectors, p.embedder)
	return p
}

// queue adds a person with n documents waiting for a vector, newer than those of the people
// before, and returns the key the work gives the person.
func (p *people) queue(t *testing.T, n int) string {
	t.Helper()
	p.queued++
	person := sqlitetest.AddPerson(t, p.db, fmt.Sprintf("person-%d", p.queued))
	require.NoError(t, p.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		for i := range n {
			id, err := tx.IDs().Next(ctx, person, store.KindJournalEntry)
			require.NoError(t, err)
			d := written(goProject, fmt.Sprintf("Entry %d.", i))
			d.ID, d.CreatedAt = id, day.Add(time.Duration(p.queued)*time.Hour+time.Duration(i)*time.Minute)
			require.NoError(t, p.documents(tx).Put(ctx, person, d))
		}
		return nil
	}))
	return strconv.FormatInt(person, 10)
}

// due returns the keys the work gives.
func (p *people) due(t *testing.T) []string {
	t.Helper()
	keys, err := p.work.Due(t.Context(), 10)
	require.NoError(t, err)
	return keys
}

func TestTheEmbedWorkPassesTheContractOfAWork(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		p := newPeople(t)
		return jobstest.Subject{
			Work:   p.work,
			Queue:  func(t *testing.T) string { return p.queue(t, 1) },
			Ledger: jobssqlite.NewLedger(p.db),
		}
	})
}

func TestTheEmbedWorkIsNamedForTheDocumentsToWakeIt(t *testing.T) {
	assert.Equal(t, search.EmbedWorkName, newPeople(t).work.Name())
}

func TestTheEmbedWorkRunsABatchOfAPersonUntilNoneWaits(t *testing.T) {
	p := newPeople(t)
	many, other := p.queue(t, search.EmbedBatch+1), p.queue(t, 1)

	require.NoError(t, p.work.Run(t.Context(), many))
	assert.Equal(t, []string{many, other}, p.due(t), "a document of the person still waits")
	require.NoError(t, p.work.Run(t.Context(), many))
	assert.Equal(t, []string{other}, p.due(t))
}

func TestTheEmbedWorkRunsAPersonRemovedAsDone(t *testing.T) {
	p := newPeople(t)
	key := p.queue(t, 1)
	_, err := p.db.ExecContext(t.Context(), "DELETE FROM people WHERE id = ?", key)
	require.NoError(t, err)

	require.NoError(t, p.work.Run(t.Context(), key))
	assert.Empty(t, p.due(t))
}

func TestTheEmbedWorkFailsWithAnEmbedderNotReadyAsAnOutage(t *testing.T) {
	p := newPeople(t)
	key := p.queue(t, 1)
	p.embedder.ready.Store(false)

	err := p.work.Run(t.Context(), key)

	require.ErrorIs(t, err, jobs.ErrLater)
	require.ErrorIs(t, err, embedding.ErrNotReady)
	assert.Equal(t, []string{key}, p.due(t))
}

func TestTheEmbedWorkFailsWithAnEmbedderThatFailsAsAFailure(t *testing.T) {
	p := newPeople(t)
	key := p.queue(t, 1)
	p.embedder.err = errFailure

	err := p.work.Run(t.Context(), key)

	require.ErrorIs(t, err, errFailure)
	assert.NotErrorIs(t, err, jobs.ErrLater)
}

func TestTheEmbedWorkRefusesAKeyOfNoPerson(t *testing.T) {
	p := newPeople(t)

	for _, key := range []string{"", "0", "-1", "1/2", "one", "+7", "07", " 7", "7 "} {
		require.ErrorIs(t, p.work.Run(t.Context(), key), records.ErrInvalidJob, key)
	}
}

func TestTheEmbedWorkFailsWithThePeopleItCannotFind(t *testing.T) {
	vectors := mocks.NewVectors(t)
	vectors.EXPECT().Waiting(mock.Anything, "fixed", 10).Return(nil, errFailure)
	work := search.NewEmbedWork(mocks.NewSearcher(t), vectors, newFixed(nil))

	_, err := work.Due(t.Context(), 10)

	require.ErrorIs(t, err, errFailure)
}

// forgetting is the index of several people on SQLite, and the work that purges it.
type forgetting struct {
	db        *sql.DB
	store     store.Store
	documents store.Repository[search.Documents]
	work      jobs.Work
	queued    int
}

func newForgetting(t *testing.T) *forgetting {
	t.Helper()
	db := sqlitetest.Open(t)
	return &forgetting{
		db:        db,
		store:     storesqlite.New(db, zerolog.Nop()),
		documents: sqlite.BindDocuments(asleep{}),
		work:      search.NewPurgeWork(sqlite.NewIndex(db, zerolog.Nop())),
	}
}

// queue adds a person who forgot a document, after the people before, and returns the key the
// work gives the person.
func (f *forgetting) queue(t *testing.T) string {
	t.Helper()
	f.queued++
	person := sqlitetest.AddPerson(t, f.db, fmt.Sprintf("person-%d", f.queued))
	require.NoError(t, f.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		id, err := tx.IDs().Next(ctx, person, store.KindJournalEntry)
		require.NoError(t, err)
		d := written(goProject, "The secret project codename.")
		d.ID = id
		docs := f.documents(tx)
		require.NoError(t, docs.Put(ctx, person, d))
		require.NoError(t, docs.Delete(ctx, person, id))
		return docs.Forgotten(ctx, person)
	}))
	return strconv.FormatInt(person, 10)
}

func TestThePurgeWorkPassesTheContractOfAWork(t *testing.T) {
	jobstest.RunWork(t, func(t *testing.T) jobstest.Subject {
		f := newForgetting(t)
		return jobstest.Subject{Work: f.work, Queue: f.queue, Ledger: jobssqlite.NewLedger(f.db)}
	})
}

func TestThePurgeWorkIsNamedForTheDocumentsToWakeIt(t *testing.T) {
	assert.Equal(t, search.PurgeWorkName, newForgetting(t).work.Name())
}

func TestThePurgeWorkRunsAPersonRemovedAsDone(t *testing.T) {
	f := newForgetting(t)
	key := f.queue(t)
	_, err := f.db.ExecContext(t.Context(), "DELETE FROM people WHERE id = ?", key)
	require.NoError(t, err)

	require.NoError(t, f.work.Run(t.Context(), key))
	keys, err := f.work.Due(t.Context(), 10)
	require.NoError(t, err)
	assert.Empty(t, keys)
}

func TestThePurgeWorkRefusesAKeyOfNoPerson(t *testing.T) {
	f := newForgetting(t)

	for _, key := range []string{"", "0", "-1", "1/2", "one", "+7", "07", " 7", "7 "} {
		require.ErrorIs(t, f.work.Run(t.Context(), key), records.ErrInvalidJob, key)
	}
}

func TestThePurgeWorkFailsWithThePeopleItCannotFindAndThePurgesThatFail(t *testing.T) {
	index := mocks.NewIndex(t)
	index.EXPECT().Purging(mock.Anything, 10).Return(nil, errFailure)
	index.EXPECT().Purge(mock.Anything, int64(7)).Return(errFailure)
	work := search.NewPurgeWork(index)

	_, dueErr := work.Due(t.Context(), 10)
	runErr := work.Run(t.Context(), "7")

	require.ErrorIs(t, dueErr, errFailure)
	require.ErrorIs(t, runErr, errFailure)
}
