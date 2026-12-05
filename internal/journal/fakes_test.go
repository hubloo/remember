package journal_test

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/journal"
	journalsqlite "github.com/hubloo/remember/internal/journal/sqlite"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var errFailure = errors.New("failure")

// golang is the project of the turns of the tests, a public repository.
var golang = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}

// harness is the journal on a database of its own, with two people, the repositories of
// journal/sqlite, and a fake of the sessions.
type harness struct {
	store        store.Store
	traces       store.Repository[journal.Traces]
	entries      store.Repository[journal.Entries]
	sessions     *fakeSessions
	owner, other int64
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := sqlitetest.Open(t)
	h := &harness{
		store:    storesqlite.New(db, zerolog.Nop()),
		sessions: &fakeSessions{received: map[sessionOf]int{}},
		owner:    sqlitetest.AddPerson(t, db, "owner"),
		other:    sqlitetest.AddPerson(t, db, "other"),
	}
	app := fx.New(fx.NopLogger, journalsqlite.Module, fx.Populate(&h.traces, &h.entries))
	require.NoError(t, app.Err())
	return h
}

func (h *harness) sessionsRepository() store.Repository[journal.Sessions] {
	return func(store.Tx) journal.Sessions { return h.sessions }
}

func (h *harness) journal() journal.Journal {
	return journal.NewJournal(h.store, h.traces, h.sessionsRepository())
}

// pending returns the pending trace id of person, and whether it is pending.
func (h *harness) pending(t *testing.T, person, id int64) (journal.Pending, bool) {
	t.Helper()
	var p journal.Pending
	err := h.store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		p, err = h.traces(tx).Get(ctx, person, id)
		return err
	})
	if errors.Is(err, journal.ErrTraceNotFound) {
		return journal.Pending{}, false
	}
	require.NoError(t, err)
	return p, true
}

// sessionOf names a session of a person.
type sessionOf struct {
	person int64
	key    records.SessionKey
}

// fakeSessions records the turns of the sessions as session.Sessions does, outside any
// transaction.
type fakeSessions struct {
	mu       sync.Mutex
	received map[sessionOf]int
	turns    []journal.Turn
	err      error
}

func (f *fakeSessions) Receive(_ context.Context, person int64, turn journal.Turn) (bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return false, f.err
	}
	key := sessionOf{person: person, key: turn.Session}
	if turn.Index <= f.received[key] {
		return false, nil
	}
	f.received[key] = turn.Index
	f.turns = append(f.turns, turn)
	return true, nil
}

// turnTrace returns turn index of the session key, in the project golang.
func turnTrace(key records.SessionKey, index int) journal.Trace {
	start := time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC).Add(time.Duration(index) * time.Hour)
	return journal.Trace{
		Session:         key,
		Turn:            index,
		Project:         golang,
		StartedAt:       start,
		EndedAt:         start.Add(2 * time.Minute),
		UserMessage:     "Pourquoi le test de ServeMux échoue ?",
		PreviousMessage: "The tests of net/http pass.",
		Actions: []journal.Action{
			{Tool: "Bash", Input: "go test ./src/net/http -run TestServeMux", Output: "--- FAIL: TestServeMux", Failed: true},
			{Tool: "Edit", Input: "src/net/http/server.go: match the longest pattern", Output: "edited"},
		},
		Answer:       "ServeMux matched the shortest pattern; it now matches the longest.",
		FilesTouched: []string{"src/net/http/server.go", "src/net/http/server_test.go"},
	}
}

// due returns the pending traces of every person, the oldest first.
func (h *harness) due(t *testing.T) []records.Job {
	t.Helper()
	var jobs []records.Job
	require.NoError(t, h.store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		jobs, err = h.traces(tx).Due(ctx, 1000)
		return err
	}))
	return jobs
}

// deleteTrace deletes the pending trace id of person, as the writer does once it wrote its entry.
func (h *harness) deleteTrace(t *testing.T, person, id int64) {
	t.Helper()
	require.NoError(t, h.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return h.traces(tx).Delete(ctx, person, id)
	}))
}
