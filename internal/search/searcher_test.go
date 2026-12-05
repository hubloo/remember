package search_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/migrations"
	database "github.com/hubloo/remember/internal/database/sqlite"
	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	embeddingmocks "github.com/hubloo/remember/internal/embedding/mocks"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/search/mocks"
	"github.com/hubloo/remember/internal/search/sqlite"
	"github.com/hubloo/remember/internal/store"
	storesqlite "github.com/hubloo/remember/internal/store/sqlite"
)

var (
	errFailure   = errors.New("failure")
	googlesource = project.Project{Key: "go.googlesource.com/go", Name: "go"}
)

// fixed is an Embedder whose vectors the test gives, text by text: any other text gets one far
// from them all.
type fixed struct {
	vectors   map[string][]float32
	dimension int
	ready     atomic.Bool
	err       error
}

// far is the vector of a text the test gives none.
var far = []float32{0, 0, -1}

func newFixed(vectors map[string][]float32) *fixed {
	e := &fixed{vectors: vectors, dimension: len(far)}
	e.ready.Store(true)
	return e
}

func (e *fixed) Model() string              { return "fixed" }
func (e *fixed) Dimension() int             { return e.dimension }
func (e *fixed) Ready() bool                { return e.ready.Load() }
func (e *fixed) Wait(context.Context) error { return nil }
func (e *fixed) State() embedding.State     { return embedding.State{Ready: e.Ready()} }
func (e *fixed) EmbedQueries(_ context.Context, texts []string) ([][]float32, error) {
	return e.embed(texts)
}

func (e *fixed) EmbedDocuments(_ context.Context, texts []string) ([][]float32, error) {
	return e.embed(texts)
}

func (e *fixed) embed(texts []string) ([][]float32, error) {
	if !e.Ready() {
		return nil, embedding.ErrNotReady
	}
	if e.err != nil {
		return nil, e.err
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		v, ok := e.vectors[text]
		if !ok {
			v = far
		}
		vectors[i] = v
	}
	return vectors, nil
}

// asleep is a jobs.Waker that wakes nothing: the tests run the embedder themselves.
type asleep struct{}

func (asleep) Wake(string) {}

// recording is an Index that records the ids the searcher reads again.
type recording struct {
	search.Index
	mu   sync.Mutex
	read []int64
}

func (r *recording) Documents(ctx context.Context, person int64, ids []int64) ([]search.Document, error) {
	r.mu.Lock()
	r.read = append(r.read, ids...)
	r.mu.Unlock()
	return r.Index.Documents(ctx, person, ids)
}

// asked returns the ids read again since the last call.
func (r *recording) asked() []int64 {
	r.mu.Lock()
	defer r.mu.Unlock()
	read := r.read
	r.read = nil
	return read
}

// world is the index of a person on SQLite, searched by a Searcher.
type world struct {
	searcher  search.Searcher
	store     store.Store
	documents store.Repository[search.Documents]
	index     *recording
	vectors   search.Vectors
	embedder  *fixed
	person    int64
}

func newWorld(t *testing.T, vectors map[string][]float32) *world {
	t.Helper()
	db := sqlitetest.Open(t)
	w := &world{
		store:     storesqlite.New(db, zerolog.Nop()),
		documents: sqlite.BindDocuments(asleep{}),
		index:     &recording{Index: sqlite.NewIndex(db, zerolog.Nop())},
		vectors:   sqlite.NewVectors(db),
		embedder:  newFixed(vectors),
		person:    sqlitetest.AddPerson(t, db, "owner"),
	}
	w.searcher = search.NewSearcher(w.index, w.vectors, w.embedder)
	return w
}

// write writes the documents of new records, and returns their ids in the order of docs.
func (w *world) write(t *testing.T, docs ...search.Document) []int64 {
	t.Helper()
	ids := make([]int64, len(docs))
	require.NoError(t, w.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		for i, d := range docs {
			id, err := tx.IDs().Next(ctx, w.person, d.Kind)
			require.NoError(t, err)
			d.ID, ids[i] = id, id
			require.NoError(t, w.documents(tx).Put(ctx, w.person, d))
		}
		return nil
	}))
	return ids
}

// change runs fn with the documents in a unit of work.
func (w *world) change(t *testing.T, fn func(ctx context.Context, docs search.Documents) error) {
	t.Helper()
	require.NoError(t, w.store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		return fn(ctx, w.documents(tx))
	}))
}

// embed embeds every document waiting for a vector.
func (w *world) embed(t *testing.T) {
	t.Helper()
	for {
		waiting, err := w.vectors.Unembedded(t.Context(), w.person, "fixed", 1)
		require.NoError(t, err)
		if len(waiting) == 0 {
			return
		}
		require.NoError(t, w.searcher.Embed(t.Context(), w.person))
	}
}

// search returns the ids of the hits of q, best first.
func (w *world) search(t *testing.T, q search.Query) []int64 {
	t.Helper()
	if q.Limit == 0 {
		q.Limit = 10
	}
	results, err := w.searcher.Search(t.Context(), w.person, q)
	require.NoError(t, err)
	require.False(t, results.Unknown)
	require.Empty(t, results.KnownProjects)
	return hitIDs(results.Hits)
}

func hitIDs(hits []search.Hit) []int64 {
	var ids []int64
	for _, h := range hits {
		ids = append(ids, h.ID)
	}
	return ids
}

// written returns the document of an entry of the session s1, written in p.
func written(p project.Project, text string) search.Document {
	return search.Document{
		Kind: store.KindJournalEntry, Project: p.Key, Organization: p.Organization, Session: session,
		CreatedAt: day, Text: text, FirstLine: text, Live: true,
	}
}

// known returns the document of a fact of level, written in p, in state.
func known(level records.Level, p project.Project, state records.State, text string) search.Document {
	return search.Document{
		Kind: store.KindFact, Project: p.Key, Organization: p.Organization, Level: level, State: state,
		CreatedAt: day, Text: text, FirstLine: text, Live: state.Live(),
	}
}

// The texts of the documents of the hybrid search, and their vectors: the WAL and write-ahead
// logging mean much the same with no word in common; TLS means something else.
const (
	wal      = "The WAL grows until a checkpoint."
	logging  = "Write-ahead logging keeps the readers apart."
	tls      = "Mutual TLS proves each machine."
	journaux = "Les journaux en avance du serveur."
	message  = "Les journaux en avance ralentissent ?"
)

var hybrid = map[string][]float32{
	wal:              {1, 0, 0},
	logging:          {0.9, 0.1, 0},
	tls:              {0, 1, 0},
	journaux:         {0, -0.2, 1},
	"wal checkpoint": {1, 0, 0},
	"mutual tls":     {0, 1, 0},
	message:          {0.9, 0.1, 0},
}

func TestASearchFindsADocumentByItsWordsAndByItsMeaningFusedByRank(t *testing.T) {
	w := newWorld(t, hybrid)
	ids := w.write(t, written(goProject, wal), written(goProject, logging), written(goProject, tls))
	w.embed(t)

	results, err := w.searcher.Search(t.Context(), w.person, search.Query{Texts: []string{"wal checkpoint"}, Project: goProject, Limit: 2})

	require.NoError(t, err)
	require.Equal(t, []int64{ids[0], ids[1]}, hitIDs(results.Hits))
	assert.InDelta(t, 2.0/61, results.Hits[0].Score, 1e-9, "first of the words and of the vector")
	assert.InDelta(t, 1.0/62, results.Hits[1].Score, 1e-9, "second of the vector alone")
	assert.Equal(t, logging, results.Hits[1].Text)
	assert.Equal(t, logging, results.Hits[1].FirstLine)
}

func TestTheRecallSearchesTheMessageByItsVectorAlone(t *testing.T) {
	w := newWorld(t, hybrid)
	ids := w.write(t, written(goProject, wal), written(goProject, logging), written(goProject, tls), written(goProject, journaux))
	w.embed(t)

	results, err := w.searcher.Search(t.Context(), w.person, search.Query{
		Texts: []string{"mutual tls", "  "}, Message: message, Project: goProject, Limit: 10,
	})

	require.NoError(t, err)
	require.Equal(t, []int64{ids[2], ids[1], ids[0], ids[3]}, hitIDs(results.Hits))
	scores := []float64{1.0/61 + 1.0/61 + 1.0/63, 1.0/62 + 1.0/61, 1.0/63 + 1.0/62, 1.0/64 + 1.0/64}
	for i, hit := range results.Hits {
		assert.InDelta(t, scores[i], hit.Score, 1e-9, hit.Text)
	}
}

func TestADocumentWithoutAVectorIsFoundByItsWordsAlone(t *testing.T) {
	w := newWorld(t, hybrid)
	w.embedder.ready.Store(false)
	ids := w.write(t, written(goProject, wal), written(goProject, logging))
	q := search.Query{Texts: []string{"wal checkpoint"}, Project: goProject}

	require.ErrorIs(t, w.searcher.Embed(t.Context(), w.person), embedding.ErrNotReady)
	assert.Equal(t, []int64{ids[0]}, w.search(t, q), "the embedder not ready")
	w.embedder.ready.Store(true)
	assert.Equal(t, []int64{ids[0]}, w.search(t, q), "no vector yet")
	w.embed(t)
	assert.Equal(t, []int64{ids[0], ids[1]}, w.search(t, q))
}

func TestASearchReadsTheScopeItIsAskedFor(t *testing.T) {
	w := newWorld(t, nil)
	ids := w.write(t,
		written(goProject, "The scheduler preempts."),
		written(tools, "The scheduler of gopls."),
		known(records.LevelUser, tools, records.StateActive, "The scheduler of the user."),
		known(records.LevelOrganization, tools, records.StateActive, "The scheduler of the organization."),
		known(records.LevelProject, tools, records.StateActive, "The scheduler of tools."),
		written(project.Project{}, "The scheduler outside."),
	)
	w.embed(t)
	inGo, inTools, user, organization, ofTools, outside := ids[0], ids[1], ids[2], ids[3], ids[4], ids[5]
	query := func(scope search.Scope, p project.Project, named string) search.Query {
		return search.Query{Texts: []string{"scheduler"}, Scope: scope, Project: p, Named: named}
	}

	assert.ElementsMatch(t, []int64{inGo, user, organization}, w.search(t, query(search.ScopeCurrent, goProject, "")))
	assert.ElementsMatch(t, []int64{inGo, user, organization}, w.search(t, query("", goProject, "")))
	assert.ElementsMatch(t, []int64{outside, user}, w.search(t, query(search.ScopeCurrent, project.Project{}, "")))
	assert.ElementsMatch(t, ids, w.search(t, query(search.ScopeAll, goProject, "")))
	for _, named := range []string{"tools", "TOOLS", "github.com/golang/tools", " GitHub.com/golang/Tools "} {
		assert.ElementsMatch(t, []int64{inTools, user, organization, ofTools}, w.search(t, query(search.ScopeNamed, goProject, named)), named)
	}
}

func TestASearchInAProjectItCannotTellAnswersTheProjectsOfThePerson(t *testing.T) {
	w := newWorld(t, nil)
	w.write(t, written(goProject, "The scheduler."), written(tools, "The scheduler."), written(googlesource, "The mirror."))

	for _, named := range []string{"rust", "go", "", "github.com/golang"} {
		results, err := w.searcher.Search(t.Context(), w.person, search.Query{
			Texts: []string{"scheduler"}, Scope: search.ScopeNamed, Named: named, Limit: 10,
		})

		require.NoError(t, err, named)
		assert.True(t, results.Unknown, named)
		assert.Empty(t, results.Hits, named)
		assert.Equal(t, []project.Project{goProject, tools, googlesource}, results.KnownProjects, named)
	}
}

func TestASearchInAProjectOfAPersonWithoutAnyTellsItUnknown(t *testing.T) {
	w := newWorld(t, nil)
	w.write(t, written(project.Project{}, "The scheduler."))

	results, err := w.searcher.Search(t.Context(), w.person, search.Query{
		Texts: []string{"scheduler"}, Scope: search.ScopeNamed, Named: "go", Limit: 10,
	})

	require.NoError(t, err)
	assert.True(t, results.Unknown)
	assert.Empty(t, results.Hits)
	assert.Empty(t, results.KnownProjects)
}

func TestASearchRefusesWhatItCannotSearch(t *testing.T) {
	w := newWorld(t, nil)

	_, emptyErr := w.searcher.Search(t.Context(), w.person, search.Query{Texts: []string{" ", ""}, Message: " ", Limit: 1})
	_, scopeErr := w.searcher.Search(t.Context(), w.person, search.Query{Texts: []string{"word"}, Scope: "everywhere", Limit: 1})
	_, similarErr := w.searcher.Similar(t.Context(), w.person, records.Place{Level: records.LevelUser}, " ", 5)

	require.ErrorIs(t, emptyErr, search.ErrEmptyQuery)
	require.ErrorIs(t, scopeErr, search.ErrInvalidScope)
	require.ErrorIs(t, similarErr, search.ErrEmptyQuery)
}

func TestASearchOfNoLimitFindsNothing(t *testing.T) {
	w := newWorld(t, hybrid)
	w.write(t, written(goProject, wal))

	results, err := w.searcher.Search(t.Context(), w.person, search.Query{Texts: []string{"wal"}, Project: goProject})

	require.NoError(t, err)
	assert.Empty(t, results.Hits)
}

func TestASearchOfTheRecallLeavesOutTheNewerAndTheRecentRecordsOfItsSession(t *testing.T) {
	w := newWorld(t, nil)
	older := written(goProject, "The scheduler, an hour before.")
	older.CreatedAt = day.Add(-time.Hour)
	recent := written(goProject, "The scheduler, now.")
	other := recent
	other.Text, other.Session = "The scheduler, in another session.", records.SessionKey{Agent: "claude-code", ID: "s2"}
	newer := written(goProject, "The scheduler, after the message.")
	newer.CreatedAt = day.Add(time.Hour)
	ids := w.write(t, older, recent, other, newer)
	w.embed(t)

	got := w.search(t, search.Query{
		Texts: []string{"scheduler"}, Project: goProject,
		Before: day.Add(time.Minute), Session: session, Since: day.Add(-30 * time.Minute),
	})

	assert.ElementsMatch(t, []int64{ids[0], ids[2]}, got)
}

func TestASearchGivesTheLiveDocumentsAlone(t *testing.T) {
	w := newWorld(t, hybrid)
	f := known(records.LevelProject, goProject, records.StateActive, wal)
	ids := w.write(t, f, written(goProject, logging))
	w.embed(t)
	q := search.Query{Texts: []string{"wal checkpoint"}, Project: goProject}

	w.change(t, func(ctx context.Context, docs search.Documents) error {
		return docs.SetLive(ctx, w.person, ids[0], false, records.StateReplaced)
	})
	assert.Equal(t, []int64{ids[1]}, w.search(t, q))
	w.change(t, func(ctx context.Context, docs search.Documents) error {
		return docs.SetLive(ctx, w.person, ids[0], true, records.StateActive)
	})
	assert.Equal(t, []int64{ids[0], ids[1]}, w.search(t, q), "found again by its vector, which the memory kept")
}

func TestSimilarFindsTheFactsOfAPlaceActiveOrContested(t *testing.T) {
	w := newWorld(t, hybrid)
	ids := w.write(t,
		known(records.LevelProject, goProject, records.StateActive, wal),
		known(records.LevelProject, goProject, records.StateContested, logging),
		known(records.LevelProject, goProject, records.StateReplaced, "The WAL is checkpointed."),
		known(records.LevelProject, tools, records.StateActive, "The WAL of tools."),
		known(records.LevelOrganization, goProject, records.StateActive, "The WAL of the organization."),
		written(goProject, "The WAL of an entry."),
	)
	w.embed(t)
	place := records.Place{Level: records.LevelProject, Key: goProject.Key}

	hits, err := w.searcher.Similar(t.Context(), w.person, place, "wal checkpoint", 5)
	require.NoError(t, err)
	assert.Equal(t, []int64{ids[0], ids[1]}, hitIDs(hits))
	hits, err = w.searcher.Similar(t.Context(), w.person, place, "wal checkpoint", 1)
	require.NoError(t, err)
	assert.Equal(t, []int64{ids[0]}, hitIDs(hits))
}

func TestAVectorOfATextRewrittenIsLeftOutUntilItIsMadeAgain(t *testing.T) {
	const rewritten = "Rewritten without what was forgotten."
	w := newWorld(t, map[string][]float32{
		wal: {1, 0, 0}, tls: {0, 1, 0}, rewritten: {0, 0.5, 1}, "zzz": {1, 0.2, 0},
	})
	ids := w.write(t, written(goProject, wal), written(goProject, tls))
	w.embed(t)
	q := search.Query{Texts: []string{"zzz"}, Project: goProject}
	require.Equal(t, []int64{ids[0], ids[1]}, w.search(t, q))

	again := written(goProject, rewritten)
	again.ID = ids[0]
	w.change(t, func(ctx context.Context, docs search.Documents) error { return docs.Put(ctx, w.person, again) })

	assert.Equal(t, []int64{ids[1]}, w.search(t, q), "the vector of the text forgotten is left out")
	w.embed(t)
	assert.Equal(t, []int64{ids[1], ids[0]}, w.search(t, q))
}

func TestADocumentDeletedLeavesTheMemory(t *testing.T) {
	w := newWorld(t, hybrid)
	ids := w.write(t, written(goProject, wal), written(goProject, logging), written(goProject, tls))
	w.embed(t)
	q := search.Query{Texts: []string{"nothing matches"}, Project: goProject}
	require.Len(t, w.search(t, q), 3)
	w.index.asked()

	w.change(t, func(ctx context.Context, docs search.Documents) error {
		if err := docs.Delete(ctx, w.person, ids[0]); err != nil {
			return err
		}
		return docs.Delete(ctx, w.person, ids[1])
	})
	require.NoError(t, w.searcher.Drop(t.Context(), w.person, ids[0]))

	assert.Equal(t, []int64{ids[2]}, w.search(t, q))
	assert.ElementsMatch(t, []int64{ids[1], ids[2]}, w.index.asked(), "the document forgotten left at once")
	assert.Equal(t, []int64{ids[2]}, w.search(t, q))
	assert.Equal(t, []int64{ids[2]}, w.index.asked(), "the document deleted left at the search that found it gone")
}

func TestEmbedEmbedsABatchOfTheOldestDocumentsAndAddsThemToTheMemory(t *testing.T) {
	w := newWorld(t, nil)
	docs := make([]search.Document, search.EmbedBatch+3)
	for i := range docs {
		docs[i] = written(goProject, fmt.Sprintf("Entry %d.", i))
		docs[i].CreatedAt = day.Add(time.Duration(len(docs)-i) * time.Minute)
	}
	ids := w.write(t, docs...)
	q := search.Query{Texts: []string{"none"}, Project: goProject, Limit: 100}
	require.Empty(t, w.search(t, q), "the memory is loaded, with no vector")

	require.NoError(t, w.searcher.Embed(t.Context(), w.person))

	waiting, err := w.vectors.Unembedded(t.Context(), w.person, "fixed", 100)
	require.NoError(t, err)
	assert.Equal(t, []search.Unembedded{{ID: ids[2], Text: "Entry 2."}, {ID: ids[1], Text: "Entry 1."}, {ID: ids[0], Text: "Entry 0."}}, waiting)
	assert.Len(t, w.search(t, q), search.EmbedBatch, "the vectors made are in memory")
	require.NoError(t, w.searcher.Embed(t.Context(), w.person))
	require.NoError(t, w.searcher.Embed(t.Context(), w.person), "nothing left to embed")
	assert.Len(t, w.search(t, q), len(docs))
}

func TestEmbedKeepsNothingOfAnEmbedderThatFails(t *testing.T) {
	w := newWorld(t, nil)
	w.write(t, written(goProject, "An entry."))
	w.embedder.err = errFailure

	err := w.searcher.Embed(t.Context(), w.person)

	require.ErrorIs(t, err, errFailure)
	waiting, err := w.vectors.Unembedded(t.Context(), w.person, "fixed", 10)
	require.NoError(t, err)
	assert.Len(t, waiting, 1)
}

func TestTheVectorsOfASearchRankAsTheirExactCosines(t *testing.T) {
	// Random vectors of a small dimension hold cosines close enough together for their int8
	// values to order some of them otherwise.
	const n, dimension = 1000, 64
	r := rand.New(rand.NewPCG(3, 5))
	unit := func() []float32 {
		v := make([]float32, dimension)
		var norm float64
		for i := range v {
			v[i] = float32(r.NormFloat64())
			norm += float64(v[i]) * float64(v[i])
		}
		for i := range v {
			v[i] = float32(float64(v[i]) / math.Sqrt(norm))
		}
		return v
	}
	vectors := map[string][]float32{}
	docs := make([]search.Document, n)
	for i := range docs {
		docs[i] = written(goProject, fmt.Sprintf("Entry %d.", i))
		vectors[docs[i].Text] = unit()
	}
	w := newWorld(t, vectors)
	w.embedder.dimension = dimension
	w.searcher = search.NewSearcher(w.index, w.vectors, w.embedder)
	ids := w.write(t, docs...)
	kept := make([]search.Vector, n)
	for i, d := range docs {
		kept[i] = search.Vector{ID: ids[i], Text: d.Text, Values: vectors[d.Text]}
	}
	require.NoError(t, w.vectors.Put(t.Context(), w.person, "fixed", kept))

	for i := range 20 {
		message := fmt.Sprintf("Message %d.", i)
		q := unit()
		vectors[message] = q
		// The float32 brute force: the cosine of every vector, summed in float64.
		exact := make([]int, n)
		cosines := make([]float64, n)
		for j := range docs {
			exact[j] = j
			var dot float64
			for k, x := range vectors[docs[j].Text] {
				dot += float64(x) * float64(q[k])
			}
			cosines[j] = dot
		}
		slices.SortFunc(exact, func(a, b int) int { return cmp.Compare(cosines[b], cosines[a]) })
		want := make([]int64, 50)
		for j := range want {
			want[j] = ids[exact[j]]
		}

		assert.Equal(t, want, w.search(t, search.Query{Message: message, Project: goProject, Limit: 50}), message)
	}
}

// failing returns a Searcher over mocks of the index, of the vectors and of the embedder.
func failing(t *testing.T) (search.Searcher, *mocks.Index, *mocks.Vectors, *embeddingmocks.Embedder) {
	t.Helper()
	index, vectors, embedder := mocks.NewIndex(t), mocks.NewVectors(t), embeddingmocks.NewEmbedder(t)
	embedder.EXPECT().Dimension().Return(3).Maybe()
	embedder.EXPECT().Model().Return("fixed").Maybe()
	return search.NewSearcher(index, vectors, embedder), index, vectors, embedder
}

func TestASearchFailsWithWhatItReads(t *testing.T) {
	ctx := mock.Anything
	q := search.Query{Texts: []string{"wal"}, Limit: 5}

	t.Run("the full text", func(t *testing.T) {
		s, index, _, _ := failing(t)
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return(nil, errFailure)

		_, err := s.Search(t.Context(), 1, q)
		require.ErrorIs(t, err, errFailure)
	})

	t.Run("the projects", func(t *testing.T) {
		s, index, _, _ := failing(t)
		index.EXPECT().Projects(ctx, int64(1)).Return(nil, errFailure)

		_, err := s.Search(t.Context(), 1, search.Query{Texts: []string{"wal"}, Scope: search.ScopeNamed, Named: "go", Limit: 5})
		require.ErrorIs(t, err, errFailure)
	})

	t.Run("the embedder", func(t *testing.T) {
		s, index, _, embedder := failing(t)
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return(nil, nil)
		embedder.EXPECT().Ready().Return(true)
		embedder.EXPECT().EmbedQueries(ctx, []string{"wal"}).Return(nil, errFailure)

		_, err := s.Search(t.Context(), 1, q)
		require.ErrorIs(t, err, errFailure)
		require.ErrorContains(t, err, "embed the queries")
	})

	t.Run("the vectors", func(t *testing.T) {
		s, index, vectors, embedder := failing(t)
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return(nil, nil)
		embedder.EXPECT().Ready().Return(true)
		embedder.EXPECT().EmbedQueries(ctx, []string{"wal"}).Return([][]float32{{1, 0, 0}}, nil)
		vectors.EXPECT().Load(ctx, int64(1), "fixed").Return(nil, errFailure)

		_, err := s.Search(t.Context(), 1, q)
		require.ErrorIs(t, err, errFailure)
		require.ErrorContains(t, err, "load the vectors")
	})

	t.Run("the vectors of the documents found", func(t *testing.T) {
		s, index, vectors, embedder := failing(t)
		doc := written(goProject, "The WAL.")
		doc.ID = 7
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return(nil, nil)
		embedder.EXPECT().Ready().Return(true)
		embedder.EXPECT().EmbedQueries(ctx, []string{"wal"}).Return([][]float32{{1, 0, 0}}, nil)
		vectors.EXPECT().Load(ctx, int64(1), "fixed").Return([]search.Embedded{{Document: doc, Values: []float32{1, 0, 0}}}, nil)
		vectors.EXPECT().Get(ctx, int64(1), "fixed", []int64{7}).Return(nil, errFailure)

		_, err := s.Search(t.Context(), 1, search.Query{Texts: []string{"wal"}, Project: goProject, Limit: 5})
		require.ErrorIs(t, err, errFailure)
		require.ErrorContains(t, err, "read the vectors")
	})

	t.Run("the documents", func(t *testing.T) {
		s, index, _, embedder := failing(t)
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return([]int64{7}, nil)
		embedder.EXPECT().Ready().Return(false)
		index.EXPECT().Documents(ctx, int64(1), []int64{7}).Return(nil, errFailure)

		_, err := s.Search(t.Context(), 1, q)
		require.ErrorIs(t, err, errFailure)
	})

	t.Run("an embedder that stops being ready finds by the words", func(t *testing.T) {
		s, index, _, embedder := failing(t)
		doc := written(goProject, "The WAL.")
		doc.ID = 7
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return([]int64{7}, nil)
		embedder.EXPECT().Ready().Return(true)
		embedder.EXPECT().EmbedQueries(ctx, []string{"wal"}).Return(nil, fmt.Errorf("unloaded: %w", embedding.ErrNotReady))
		index.EXPECT().Documents(ctx, int64(1), []int64{7}).Return([]search.Document{doc}, nil)

		results, err := s.Search(t.Context(), 1, search.Query{Texts: []string{"wal"}, Project: goProject, Limit: 5})
		require.NoError(t, err)
		assert.Equal(t, []int64{7}, hitIDs(results.Hits))
	})
}

func TestEmbedFailsWithWhatItReadsAndWrites(t *testing.T) {
	ctx := mock.Anything
	waiting := []search.Unembedded{{ID: 7, Text: "The WAL."}}

	t.Run("the documents waiting", func(t *testing.T) {
		s, _, vectors, embedder := failing(t)
		embedder.EXPECT().Ready().Return(true)
		vectors.EXPECT().Unembedded(ctx, int64(1), "fixed", search.EmbedBatch).Return(nil, errFailure)

		require.ErrorIs(t, s.Embed(t.Context(), 1), errFailure)
	})

	t.Run("an embedder that makes too few vectors", func(t *testing.T) {
		s, _, vectors, embedder := failing(t)
		embedder.EXPECT().Ready().Return(true)
		vectors.EXPECT().Unembedded(ctx, int64(1), "fixed", search.EmbedBatch).Return(waiting, nil)
		embedder.EXPECT().EmbedDocuments(ctx, []string{"The WAL."}).Return(nil, nil)

		require.ErrorContains(t, s.Embed(t.Context(), 1), "made 0 vectors of 1 texts")
	})

	t.Run("the vectors kept", func(t *testing.T) {
		s, _, vectors, embedder := failing(t)
		embedder.EXPECT().Ready().Return(true)
		vectors.EXPECT().Unembedded(ctx, int64(1), "fixed", search.EmbedBatch).Return(waiting, nil)
		embedder.EXPECT().EmbedDocuments(ctx, []string{"The WAL."}).Return([][]float32{{1, 0, 0}}, nil)
		vectors.EXPECT().Put(ctx, int64(1), "fixed", []search.Vector{{ID: 7, Text: "The WAL.", Values: []float32{1, 0, 0}}}).Return(errFailure)

		require.ErrorIs(t, s.Embed(t.Context(), 1), errFailure)
	})

	t.Run("the documents of the vectors in memory", func(t *testing.T) {
		s, index, vectors, embedder := failing(t)
		embedder.EXPECT().Ready().Return(true)
		index.EXPECT().Match(ctx, int64(1), mock.Anything, "wal", 50).Return(nil, nil)
		embedder.EXPECT().EmbedQueries(ctx, []string{"wal"}).Return([][]float32{{1, 0, 0}}, nil)
		vectors.EXPECT().Load(ctx, int64(1), "fixed").Return(nil, nil)
		_, err := s.Search(t.Context(), 1, search.Query{Texts: []string{"wal"}, Limit: 5})
		require.NoError(t, err)
		vectors.EXPECT().Unembedded(ctx, int64(1), "fixed", search.EmbedBatch).Return(waiting, nil)
		embedder.EXPECT().EmbedDocuments(ctx, []string{"The WAL."}).Return([][]float32{{1, 0, 0}}, nil)
		vectors.EXPECT().Put(ctx, int64(1), "fixed", mock.Anything).Return(nil)
		index.EXPECT().Documents(ctx, int64(1), []int64{7}).Return(nil, errFailure)

		require.ErrorIs(t, s.Embed(t.Context(), 1), errFailure)
	})
}

func TestSearchesEmbedsAndDropsRunTogether(t *testing.T) {
	w := newWorld(t, hybrid)
	ids := w.write(t, written(goProject, wal), written(goProject, logging), written(goProject, tls))
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range 8 {
		wg.Go(func() {
			_, errs[i] = w.searcher.Search(t.Context(), w.person, search.Query{Texts: []string{"wal checkpoint"}, Limit: 2})
		})
	}
	wg.Go(func() { errs[8] = w.searcher.Embed(t.Context(), w.person) })
	wg.Go(func() { errs[9] = w.searcher.Drop(t.Context(), w.person, ids[2]) })
	wg.Wait()

	require.NoError(t, errors.Join(errs...))
}

// thirtyThousand returns the Searcher and the Vectors of a person with 30,000 documents of
// dimension 1024 on SQLite, all embedded, and that person.
func thirtyThousand(b *testing.B) (search.Searcher, search.Vectors, int64) {
	b.Helper()
	const n, dimension, batch = 30_000, 1024, 1000
	db, err := database.Open(b.Context(), filepath.Join(b.TempDir(), "remember.db"))
	require.NoError(b, err)
	b.Cleanup(func() { _ = db.Close() })
	_, err = database.Migrate(b.Context(), db, migrations.SQLite)
	require.NoError(b, err)
	s := storesqlite.New(db, zerolog.Nop())
	documents, vectors := sqlite.BindDocuments(asleep{}), sqlite.NewVectors(db)
	embedder := embeddingtest.NewFake("fake", dimension)
	var person int64
	require.NoError(b, db.QueryRowContext(b.Context(), "INSERT INTO people (name, created_at) VALUES ('owner', 0) RETURNING id").Scan(&person))
	r := rand.New(rand.NewPCG(7, 8))
	for start := 0; start < n; start += batch {
		var kept []search.Vector
		require.NoError(b, s.WithTx(b.Context(), func(ctx context.Context, tx store.Tx) error {
			for i := start; i < start+batch; i++ {
				words := make([]string, 20)
				for j := range words {
					words[j] = fmt.Sprintf("word%d", r.IntN(5000))
				}
				d := written(goProject, strings.Join(words, " "))
				d.CreatedAt = day.Add(time.Duration(i) * time.Second)
				id, err := tx.IDs().Next(ctx, person, d.Kind)
				require.NoError(b, err)
				d.ID = id
				require.NoError(b, documents(tx).Put(ctx, person, d))
				kept = append(kept, search.Vector{ID: id, Text: d.Text})
			}
			return nil
		}))
		texts := make([]string, len(kept))
		for i, v := range kept {
			texts[i] = v.Text
		}
		values, err := embedder.EmbedDocuments(b.Context(), texts)
		require.NoError(b, err)
		for i := range kept {
			kept[i].Values = values[i]
		}
		require.NoError(b, vectors.Put(b.Context(), person, embedder.Model(), kept))
	}
	return search.NewSearcher(sqlite.NewIndex(db, zerolog.Nop()), vectors, embedder), vectors, person
}

// BenchmarkSearch searches a scope of 30,000 documents of dimension 1024 on SQLite as the recall
// does, three queries and the message, their vectors in memory already.
func BenchmarkSearch(b *testing.B) {
	searcher, _, person := thirtyThousand(b)
	q := search.Query{
		Texts:   []string{"word12 word480", "word7 word3999 word250", "word1000"},
		Message: "word12 word7 la mise en cache des modules",
		Project: goProject, Before: day.Add(time.Hour * 24), Session: session, Since: day.Add(time.Hour * 24),
		Limit: 8,
	}
	results, err := searcher.Search(b.Context(), person, q)
	require.NoError(b, err)
	require.Len(b, results.Hits, 8)

	for b.Loop() {
		_, err := searcher.Search(b.Context(), person, q)
		require.NoError(b, err)
	}
}

// BenchmarkWaiting finds the people and the documents waiting for a vector among 30,000 documents
// that have theirs: what the runner of the work asks at each of its polls.
func BenchmarkWaiting(b *testing.B) {
	_, vectors, person := thirtyThousand(b)

	for b.Loop() {
		people, err := vectors.Waiting(b.Context(), "fake", 10)
		require.NoError(b, err)
		require.Empty(b, people)
		waiting, err := vectors.Unembedded(b.Context(), person, "fake", search.EmbedBatch)
		require.NoError(b, err)
		require.Empty(b, waiting)
	}
}

// BenchmarkLoad reads the vectors of a person with 30,000 documents of dimension 1024 from SQLite,
// as the first search of the person since the start of the server does.
func BenchmarkLoad(b *testing.B) {
	_, vectors, person := thirtyThousand(b)

	for b.Loop() {
		all, err := vectors.Load(b.Context(), person, "fake")
		require.NoError(b, err)
		require.Len(b, all, 30_000)
	}
}
