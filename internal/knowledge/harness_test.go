package knowledge_test

import (
	"bytes"
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/knowledge"
	knowledgesqlite "github.com/hubloo/remember/internal/knowledge/sqlite"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var (
	errFailure = errors.New("failure")
	goProject  = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	toolsRepo  = project.Project{Key: "github.com/golang/tools", Organization: "github.com/golang", Name: "tools"}
	now        = time.Date(2026, 12, 5, 10, 0, 0, 0, time.UTC)
	earlier    = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	session    = records.SessionKey{Agent: "claude-code", ID: "a1"}
	another    = records.SessionKey{Agent: "claude-code", ID: "b2"}
)

// harness is the knowledge of the tests: the SQLite repositories of the knowledge on a database of
// their own, and fakes of the search, of the other kinds of records and of the model.
type harness struct {
	t         *testing.T
	db        *sql.DB
	store     store.Store
	facts     store.Repository[knowledge.Facts]
	drafts    store.Repository[knowledge.Drafts]
	rewrites  store.Repository[knowledge.Rewrites]
	documents store.Repository[search.Documents]
	keeper    records.KindKeeper
	model     *fakeModel
	searcher  *fakeSearcher
	dropper   *fakeDropper
	waker     *fakeWaker
	mem       *knowledge.Memory
	// logs is what the knowledge logged.
	logs  bytes.Buffer
	owner int64
	other int64
}

// repositories are the repositories knowledge/sqlite gives Fx.
type repositories struct {
	fx.In

	Facts    store.Repository[knowledge.Facts]
	Drafts   store.Repository[knowledge.Drafts]
	Rewrites store.Repository[knowledge.Rewrites]
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	db := sqlitetest.Open(t)
	for _, schema := range []string{documentsSchema, recordsSchema} {
		_, err := db.ExecContext(t.Context(), schema)
		require.NoError(t, err)
	}
	var repos repositories
	fxtest.New(t, knowledgesqlite.Module, fx.Populate(&repos)).RequireStart().RequireStop()
	h := &harness{
		t:         t,
		db:        db,
		store:     storesqlite.New(db, zerolog.Nop()),
		facts:     repos.Facts,
		drafts:    repos.Drafts,
		rewrites:  repos.Rewrites,
		documents: storesqlite.Bind(newDocuments),
		model:     &fakeModel{},
		dropper:   &fakeDropper{},
		waker:     &fakeWaker{},
		owner:     sqlitetest.AddPerson(t, db, "owner"),
		other:     sqlitetest.AddPerson(t, db, "other"),
	}
	h.searcher = &fakeSearcher{h: h}
	h.keeper = knowledge.NewKeeper(h.facts, h.documents)
	var err error
	h.mem, err = knowledge.NewMemory(h.params(), func() time.Time { return now })
	require.NoError(t, err)
	return h
}

// params are what the knowledge of h reads and writes through.
func (h *harness) params() knowledge.Params {
	return knowledge.Params{
		Store:     h.store,
		Facts:     h.facts,
		Drafts:    h.drafts,
		Rewrites:  h.rewrites,
		Documents: h.documents,
		Searcher:  h.searcher,
		Keepers:   keepers{h: h},
		Models:    registry{model: h.model},
		Droppers:  []knowledge.Dropper{h.dropper},
		Waker:     h.waker,
		Log:       zerolog.New(zerolog.SyncWriter(&h.logs)),
	}
}

// write runs fn in a unit of work that must be kept.
func (h *harness) write(fn func(ctx context.Context, tx store.Tx)) {
	h.t.Helper()
	require.NoError(h.t, h.store.WithTx(h.t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

// read runs fn in a unit of work that only reads.
func (h *harness) read(fn func(ctx context.Context, tx store.Tx)) {
	h.t.Helper()
	require.NoError(h.t, h.store.Read(h.t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

// addFact writes f for person, with its document as the knowledge writes it, and returns its id.
func (h *harness) addFact(person int64, f knowledge.Fact) int64 {
	h.t.Helper()
	var id int64
	h.write(func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = h.keeper.Keeper(tx).Restore(ctx, person, records.Restored{
			Kind: store.KindFact, Project: f.Project, Level: f.Place.Level, CreatedAt: f.CreatedAt,
			Text: f.Statement, Nature: f.Nature, Origin: f.Origin, State: f.State, Why: f.Why,
			ReplacedBy: f.ReplacedBy,
		})
		require.NoError(h.t, err)
		if len(f.Sources) > 0 {
			require.NoError(h.t, h.facts(tx).AddSources(ctx, person, id, f.Sources))
		}
	})
	return id
}

// fact returns the fact id of person, and false when they hold none.
func (h *harness) fact(person, id int64) (knowledge.Fact, bool) {
	h.t.Helper()
	var found []knowledge.Fact
	h.read(func(ctx context.Context, tx store.Tx) {
		var err error
		found, err = h.facts(tx).Get(ctx, person, []int64{id})
		require.NoError(h.t, err)
	})
	if len(found) == 0 {
		return knowledge.Fact{}, false
	}
	return found[0], true
}

// mustFact returns the fact id of person, which they must hold.
func (h *harness) mustFact(person, id int64) knowledge.Fact {
	h.t.Helper()
	f, ok := h.fact(person, id)
	require.True(h.t, ok, "the fact %d", id)
	return f
}

// active returns the ids of the active facts of person in place.
func (h *harness) active(person int64, place records.Place) []int64 {
	h.t.Helper()
	var ids []int64
	h.read(func(ctx context.Context, tx store.Tx) {
		found, err := h.facts(tx).Active(ctx, person, place)
		require.NoError(h.t, err)
		for _, f := range found {
			ids = append(ids, f.ID)
		}
	})
	return ids
}

// addDraft keeps d for person and returns its row.
func (h *harness) addDraft(person int64, d knowledge.Draft) int64 {
	h.t.Helper()
	var id int64
	h.write(func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = h.drafts(tx).Add(ctx, person, d)
		require.NoError(h.t, err)
	})
	return id
}

// draft returns the draft id of person, and the error of Get.
func (h *harness) draft(person, id int64) (knowledge.Draft, error) {
	h.t.Helper()
	var d knowledge.Draft
	var got error
	h.read(func(ctx context.Context, tx store.Tx) {
		d, got = h.drafts(tx).Get(ctx, person, id)
	})
	return d, got
}

// rewrite returns the rewrite id of person, and the error of Get.
func (h *harness) rewrite(person, id int64) (knowledge.Rewrite, error) {
	h.t.Helper()
	var w knowledge.Rewrite
	var got error
	h.read(func(ctx context.Context, tx store.Tx) {
		w, got = h.rewrites(tx).Get(ctx, person, id)
	})
	return w, got
}

// rewritesDue returns the rewrites waiting.
func (h *harness) rewritesDue() []records.Job {
	h.t.Helper()
	var jobs []records.Job
	h.read(func(ctx context.Context, tx store.Tx) {
		var err error
		jobs, err = h.rewrites(tx).Due(ctx, 100)
		require.NoError(h.t, err)
	})
	return jobs
}

// draftsDue returns the drafts waiting.
func (h *harness) draftsDue() []records.Job {
	h.t.Helper()
	var jobs []records.Job
	h.read(func(ctx context.Context, tx store.Tx) {
		var err error
		jobs, err = h.drafts(tx).Due(ctx, 100)
		require.NoError(h.t, err)
	})
	return jobs
}

// projectFact returns a fact of the project level of goProject, observed, active.
func projectFact(statement string) knowledge.Fact {
	return knowledge.Fact{
		Statement: statement,
		Place:     records.PlaceIn(records.LevelProject, goProject),
		Project:   goProject,
		Nature:    records.NatureHowItWorks,
		Origin:    records.OriginObserved,
		Why:       "A session saw it.",
		State:     records.StateActive,
		CreatedAt: earlier,
	}
}

// draftOf returns the draft of a fact of the project level of goProject, of origin.
func draftOf(statement string, origin records.Origin, sources ...int64) knowledge.Draft {
	return knowledge.Draft{
		Statement: statement,
		Place:     records.PlaceIn(records.LevelProject, goProject),
		Project:   goProject,
		Nature:    records.NaturePitfall,
		Origin:    origin,
		Why:       "A session met it.",
		Sources:   sources,
		CreatedAt: earlier.Add(time.Hour),
	}
}

// documentsSchema is the tables of the fake of the index: the documents, and the asks for a purge.
const documentsSchema = `CREATE TABLE test_documents (
	person_id INTEGER NOT NULL, id INTEGER NOT NULL, kind TEXT NOT NULL, project TEXT NOT NULL,
	organization TEXT NOT NULL, level TEXT NOT NULL, state TEXT NOT NULL, text TEXT NOT NULL,
	first_line TEXT NOT NULL, live INTEGER NOT NULL, created_at INTEGER NOT NULL, puts INTEGER NOT NULL,
	PRIMARY KEY (person_id, id)) STRICT;
CREATE TABLE test_purges (person_id INTEGER NOT NULL PRIMARY KEY, asks INTEGER NOT NULL) STRICT`

// documents is a fake of the index, in a table of the database of the test so that it keeps in
// step with the unit of work it is bound to, as the index does. It counts the puts of a document.
type documents struct {
	conn storesqlite.Conn
}

func newDocuments(conn storesqlite.Conn) search.Documents { return &documents{conn: conn} }

func (d *documents) Put(ctx context.Context, person int64, doc search.Document) error {
	_, err := d.conn.ExecContext(ctx, `INSERT INTO test_documents (person_id, id, kind, project, organization, level,
		state, text, first_line, live, created_at, puts) VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 1)
		ON CONFLICT (person_id, id) DO UPDATE SET kind = excluded.kind, project = excluded.project,
		organization = excluded.organization, level = excluded.level, state = excluded.state, text = excluded.text,
		first_line = excluded.first_line, live = excluded.live, created_at = excluded.created_at, puts = puts + 1`,
		person, doc.ID, string(doc.Kind), doc.Project, doc.Organization, string(doc.Level), string(doc.State), doc.Text,
		doc.FirstLine, doc.Live, doc.CreatedAt.UnixNano())
	return err
}

func (d *documents) SetLive(ctx context.Context, person, id int64, live bool, state records.State) error {
	result, err := d.conn.ExecContext(ctx, "UPDATE test_documents SET live = ?, state = ? WHERE person_id = ? AND id = ?",
		live, string(state), person, id)
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return search.ErrDocumentNotFound
	}
	return nil
}

func (d *documents) Delete(ctx context.Context, person, id int64) error {
	_, err := d.conn.ExecContext(ctx, "DELETE FROM test_documents WHERE person_id = ? AND id = ?", person, id)
	return err
}

// Forgotten counts the asks for a purge of the person, in the unit of work, as the index keeps them.
func (d *documents) Forgotten(ctx context.Context, person int64) error {
	_, err := d.conn.ExecContext(ctx, "INSERT INTO test_purges (person_id, asks) VALUES (?, 1) "+
		"ON CONFLICT (person_id) DO UPDATE SET asks = asks + 1", person)
	return err
}

// purgesAsked returns how many kept units of work asked for a purge of the index of person.
func (h *harness) purgesAsked(person int64) int {
	h.t.Helper()
	var asks int
	err := h.db.QueryRowContext(h.t.Context(), "SELECT coalesce(sum(asks), 0) FROM test_purges WHERE person_id = ?",
		person).Scan(&asks)
	require.NoError(h.t, err)
	return asks
}

// document is a document of the fake index, with how many times it was put.
type document struct {
	search.Document
	Puts int
}

// documentsOf returns the documents of person in the fake index, by id.
func (h *harness) documentsOf(person int64) map[int64]document {
	h.t.Helper()
	rows, err := h.db.QueryContext(h.t.Context(), `SELECT id, kind, project, organization, level, state, text,
		first_line, live, created_at, puts FROM test_documents WHERE person_id = ?`, person)
	require.NoError(h.t, err)
	defer func() { _ = rows.Close() }()
	docs := map[int64]document{}
	for rows.Next() {
		var d document
		var createdAt int64
		require.NoError(h.t, rows.Scan(&d.ID, &d.Kind, &d.Project, &d.Organization, &d.Level, &d.State, &d.Text,
			&d.FirstLine, &d.Live, &createdAt, &d.Puts))
		d.CreatedAt = time.Unix(0, createdAt).UTC()
		docs[d.ID] = d
	}
	require.NoError(h.t, rows.Err())
	return docs
}

// fakeSearcher finds the facts of a place in the fake index, the most recent first, as similar as
// one another. Hits, when set, are what Similar returns instead.
type fakeSearcher struct {
	h    *harness
	mu   sync.Mutex
	err  error
	hits []search.Hit
	// asked are the texts Similar was asked for.
	asked []string
}

func (s *fakeSearcher) Search(context.Context, int64, search.Query) (search.Results, error) {
	return search.Results{}, nil
}

func (s *fakeSearcher) Similar(ctx context.Context, person int64, place records.Place, text string, limit int) ([]search.Hit, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.asked = append(s.asked, text)
	if s.err != nil || s.hits != nil {
		return s.hits, s.err
	}
	filter := search.Filter{Place: &place}
	var hits []search.Hit
	for _, d := range s.h.documentsOf(person) {
		if filter.Matches(d.Document) {
			hits = append(hits, search.Hit{Document: d.Document})
		}
	}
	slices.SortFunc(hits, func(a, b search.Hit) int { return int(b.ID - a.ID) })
	if len(hits) > limit {
		hits = hits[:limit]
	}
	return hits, nil
}

func (s *fakeSearcher) Embed(context.Context, int64) error { return nil }

func (s *fakeSearcher) Drop(context.Context, int64, int64) error { return nil }

// fakeDropper records the records it drops, and fails with err.
type fakeDropper struct {
	mu      sync.Mutex
	err     error
	dropped []int64
}

func (d *fakeDropper) Drop(_ context.Context, _, id int64) error {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dropped = append(d.dropped, id)
	return d.err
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

// fakeModel answers the requests it receives with the answers given to it, in order, and records
// them with the priority of their context. An answer may run before it answers, so that a test acts
// while the model works.
type fakeModel struct {
	mu         sync.Mutex
	answers    []answer
	requests   []model.Request
	priorities []jobs.Priority
}

type answer struct {
	text   string
	err    error
	before func(ctx context.Context)
}

// answer has the model answer value, as JSON, to the next request.
func (m *fakeModel) answer(value any) {
	b, err := json.Marshal(value)
	if err != nil {
		panic(err)
	}
	m.add(answer{text: string(b)})
}

func (m *fakeModel) add(a answer) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.answers = append(m.answers, a)
}

func (m *fakeModel) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	m.mu.Lock()
	m.requests = append(m.requests, req)
	m.priorities = append(m.priorities, jobs.PriorityOf(ctx))
	if len(m.answers) == 0 {
		m.mu.Unlock()
		return model.Response{}, fmt.Errorf("%w: no answer for this request", model.ErrFailed)
	}
	a := m.answers[0]
	m.answers = m.answers[1:]
	m.mu.Unlock()
	if a.before != nil {
		a.before(ctx)
	}
	return model.Response{Text: a.text}, a.err
}

// asked returns the requests the model received.
func (m *fakeModel) asked() []model.Request {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.requests)
}

// prioritiesAsked returns the priority of each request the model received.
func (m *fakeModel) prioritiesAsked() []jobs.Priority {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.priorities)
}

// input returns the prompt of req, a JSON object.
func input(t *testing.T, req model.Request) map[string]any {
	t.Helper()
	var in map[string]any
	require.NoError(t, json.Unmarshal([]byte(req.Prompt), &in))
	return in
}

// registry gives model to the strong role alone.
type registry struct {
	model model.Model
	err   error
}

func (r registry) Model(role model.Role) (model.Model, error) {
	if r.err != nil {
		return nil, r.err
	}
	if role != model.Strong {
		return nil, model.ErrUnknownRole
	}
	return r.model, nil
}

// keepers gives the keeper of the facts of the knowledge, and a fake keeper of the other kinds.
type keepers struct {
	h *harness
}

func (k keepers) Of(tx store.Tx, kind store.Kind) (records.Keeper, error) {
	switch kind {
	case store.KindFact:
		return k.h.keeper.Keeper(tx), nil
	case store.KindJournalEntry, store.KindSessionSummary, store.KindThread:
		return &otherKeeper{tx: tx, kind: kind}, nil
	default:
		return nil, store.ErrUnknownKind
	}
}

// recordsSchema is the table of the fake keeper of the entries, the summaries and the threads.
const recordsSchema = `CREATE TABLE test_records (
	person_id INTEGER NOT NULL, id INTEGER NOT NULL PRIMARY KEY, kind TEXT NOT NULL, agent TEXT NOT NULL,
	session TEXT NOT NULL, fields TEXT NOT NULL, rewrites INTEGER NOT NULL DEFAULT 0) STRICT`

// otherKeeper is a fake keeper of the entries, the summaries or the threads, in a table of the
// database of the test, bound to a unit of work. It counts the rewrites of each record.
type otherKeeper struct {
	tx   store.Tx
	kind store.Kind
}

// db returns the transaction of the unit of work of the keeper, as a repository bound to it runs
// on.
func (k *otherKeeper) db() storesqlite.Conn {
	return storesqlite.Bind(func(c storesqlite.Conn) storesqlite.Conn { return c })(k.tx)
}

func (k *otherKeeper) Get(ctx context.Context, person int64, ids []int64) ([]records.Record, error) {
	texts, err := k.Texts(ctx, person, ids)
	out := make([]records.Record, len(texts))
	for i, t := range texts {
		out[i] = records.Record{ID: t.ID, Kind: t.Kind}
	}
	return out, err
}

func (k *otherKeeper) Restore(context.Context, int64, records.Restored) (int64, error) {
	return 0, errFailure
}

func (k *otherKeeper) Delete(ctx context.Context, person, id int64) (records.Text, error) {
	texts, err := k.Texts(ctx, person, []int64{id})
	if err != nil {
		return records.Text{}, err
	}
	if len(texts) == 0 {
		return records.Text{}, records.ErrNotFound
	}
	if _, err := k.db().ExecContext(ctx, "DELETE FROM test_records WHERE person_id = ? AND id = ?", person, id); err != nil {
		return records.Text{}, err
	}
	return texts[0], nil
}

func (k *otherKeeper) Texts(ctx context.Context, person int64, ids []int64) ([]records.Text, error) {
	rows, err := k.db().QueryContext(ctx, `SELECT id, agent, session, fields FROM test_records
		WHERE person_id = ? AND kind = ? ORDER BY id`, person, string(k.kind))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var out []records.Text
	for rows.Next() {
		t := records.Text{Kind: k.kind}
		var fields string
		if err := rows.Scan(&t.ID, &t.Session.Agent, &t.Session.ID, &fields); err != nil {
			return nil, err
		}
		if err := json.Unmarshal([]byte(fields), &t.Fields); err != nil {
			return nil, err
		}
		if slices.Contains(ids, t.ID) {
			out = append(out, t)
		}
	}
	return out, rows.Err()
}

func (k *otherKeeper) Rewrite(ctx context.Context, person int64, t records.Text) error {
	fields, err := json.Marshal(t.Fields)
	if err != nil {
		return err
	}
	result, err := k.db().ExecContext(ctx, `UPDATE test_records SET fields = ?, rewrites = rewrites + 1
		WHERE person_id = ? AND id = ? AND kind = ?`, string(fields), person, t.ID, string(k.kind))
	if err != nil {
		return err
	}
	if n, _ := result.RowsAffected(); n == 0 {
		return records.ErrNotFound
	}
	return nil
}

func (k *otherKeeper) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	rows, err := k.db().QueryContext(ctx, `SELECT id, agent, session FROM test_records
		WHERE person_id = ? AND kind = ? ORDER BY id`, person, string(k.kind))
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	var ids []int64
	for rows.Next() {
		var id int64
		var s records.SessionKey
		if err := rows.Scan(&id, &s.Agent, &s.ID); err != nil {
			return nil, err
		}
		if slices.Contains(sessions, s) {
			ids = append(ids, id)
		}
	}
	return ids, rows.Err()
}

// addRecord writes a record of kind of person, of the session s, with its fields, under an id of
// the sequence, and returns its id.
func (h *harness) addRecord(person int64, kind store.Kind, s records.SessionKey, fields map[string]string) int64 {
	h.t.Helper()
	var id int64
	h.write(func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = tx.IDs().Next(ctx, person, kind)
		require.NoError(h.t, err)
		b, err := json.Marshal(fields)
		require.NoError(h.t, err)
		_, err = (&otherKeeper{tx: tx, kind: kind}).db().ExecContext(ctx,
			"INSERT INTO test_records (person_id, id, kind, agent, session, fields) VALUES (?, ?, ?, ?, ?, ?)",
			person, id, string(kind), s.Agent, s.ID, string(b))
		require.NoError(h.t, err)
	})
	return id
}

// record returns the fields of the record id of person in the fake keeper and how many times it
// was rewritten, and false when it is not there.
func (h *harness) record(person, id int64) (map[string]string, int, bool) {
	h.t.Helper()
	var fields string
	var rewrites int
	err := h.db.QueryRowContext(h.t.Context(), "SELECT fields, rewrites FROM test_records WHERE person_id = ? AND id = ?",
		person, id).Scan(&fields, &rewrites)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, 0, false
	}
	require.NoError(h.t, err)
	var out map[string]string
	require.NoError(h.t, json.Unmarshal([]byte(fields), &out))
	return out, rewrites, true
}
