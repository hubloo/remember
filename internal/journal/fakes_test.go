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
	"github.com/hubloo/remember/internal/jobs"
	jobsqlite "github.com/hubloo/remember/internal/jobs/sqlite"
	"github.com/hubloo/remember/internal/journal"
	journalsqlite "github.com/hubloo/remember/internal/journal/sqlite"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var errFailure = errors.New("failure")

// golang is the project of the turns of the tests, a public repository.
var golang = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}

// harness is the journal on a database of its own, with two people, the repositories of
// journal/sqlite, the ledger of the work in the background, and fakes of the sessions, the waker
// of the work, the documents and the strong model.
type harness struct {
	store        store.Store
	traces       store.Repository[journal.Traces]
	entries      store.Repository[journal.Entries]
	sessions     *fakeSessions
	waker        *fakeWaker
	documents    *fakeDocuments
	model        *fakeModel
	ledger       jobs.Ledger
	owner, other int64
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := sqlitetest.Open(t)
	h := &harness{
		store:     storesqlite.New(db, zerolog.Nop()),
		sessions:  &fakeSessions{received: map[sessionOf]int{}},
		waker:     &fakeWaker{},
		documents: &fakeDocuments{docs: map[int64]document{}},
		model:     &fakeModel{},
		ledger:    jobsqlite.NewLedger(db),
		owner:     sqlitetest.AddPerson(t, db, "owner"),
		other:     sqlitetest.AddPerson(t, db, "other"),
	}
	app := fx.New(fx.NopLogger, journalsqlite.Module, fx.Populate(&h.traces, &h.entries))
	require.NoError(t, app.Err())
	return h
}

func (h *harness) sessionsRepository() store.Repository[journal.Sessions] {
	return func(store.Tx) journal.Sessions { return h.sessions }
}

func (h *harness) documentsRepository() store.Repository[search.Documents] {
	return func(store.Tx) search.Documents { return h.documents }
}

func (h *harness) journal() journal.Journal {
	return journal.NewJournal(h.store, h.traces, h.sessionsRepository(), h.waker)
}

func (h *harness) writer(t *testing.T) journal.Writer {
	t.Helper()
	w, err := journal.NewWriter(h.store, h.traces, h.entries, h.documentsRepository(), registry{strong: h.model})
	require.NoError(t, err)
	return w
}

func (h *harness) keeper() store.Repository[records.Keeper] {
	return journal.NewKeeper(h.entries, h.documentsRepository()).Keeper
}

// add keeps t as a trace machine sent for person, and returns its row.
func (h *harness) add(t *testing.T, person, machine int64, tr journal.Trace) int64 {
	t.Helper()
	var id int64
	require.NoError(t, h.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		id, err = h.traces(tx).Add(ctx, person, machine, tr)
		return err
	}))
	return id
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

// written returns the entries of the turns of the session key of person.
func (h *harness) written(t *testing.T, person int64, key records.SessionKey) []journal.Entry {
	t.Helper()
	var found []journal.Entry
	require.NoError(t, h.store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		found, err = h.entries(tx).OfTurns(ctx, person, key, 0, 1000)
		return err
	}))
	return found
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

// fakeWaker records the works it wakes.
type fakeWaker struct {
	mu    sync.Mutex
	woken []string
}

func (w *fakeWaker) Wake(name string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.woken = append(w.woken, name)
}

func (w *fakeWaker) names() []string {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]string(nil), w.woken...)
}

// document is a document of the index and its person.
type document struct {
	person int64
	search.Document
}

// fakeDocuments keeps the documents of the index in memory, outside any transaction.
type fakeDocuments struct {
	mu   sync.Mutex
	docs map[int64]document
	err  error
}

func (f *fakeDocuments) Put(_ context.Context, person int64, d search.Document) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	f.docs[d.ID] = document{person: person, Document: d}
	return nil
}

func (f *fakeDocuments) SetLive(context.Context, int64, int64, bool, records.State) error {
	return errors.New("the journal sets no document live")
}

func (f *fakeDocuments) Forgotten(context.Context, int64) error {
	return errors.New("the journal asks for no purge")
}

func (f *fakeDocuments) Delete(_ context.Context, person, id int64) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.err != nil {
		return f.err
	}
	if d, ok := f.docs[id]; ok && d.person == person {
		delete(f.docs, id)
	}
	return nil
}

// get returns the document of the record id, and whether there is one.
func (f *fakeDocuments) get(id int64) (document, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	d, ok := f.docs[id]
	return d, ok
}

func (f *fakeDocuments) count() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return len(f.docs)
}

// fakeModel fails its first requests with fails, one each, then answers every request with its
// answer, or fails with its error; during runs while it answers, as another run would. It records
// each request and the priority of its call.
type fakeModel struct {
	mu         sync.Mutex
	answer     string
	err        error
	fails      []error
	during     func()
	requests   []model.Request
	priorities []jobs.Priority
}

func (m *fakeModel) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	m.priorities = append(m.priorities, jobs.PriorityOf(ctx))
	answer, err, during := m.answer, m.err, m.during
	if len(m.fails) > 0 {
		err, m.fails = m.fails[0], m.fails[1:]
	}
	m.mu.Unlock()
	if during != nil {
		during()
	}
	if err != nil {
		return model.Response{}, err
	}
	return model.Response{Text: answer}, nil
}

func (m *fakeModel) asked() []model.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]model.Request(nil), m.requests...)
}

// registry gives the strong model alone.
type registry struct {
	strong model.Model
}

func (r registry) Model(role model.Role) (model.Model, error) {
	if role != model.Strong || r.strong == nil {
		return nil, model.ErrUnknownRole
	}
	return r.strong, nil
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
