package search

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"math/rand/v2"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	day       = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
)

// embedded returns the document id of an entry of goProject with its vector.
func embedded(id int64, text string, values ...float32) Embedded {
	return Embedded{
		Document: Document{ID: id, Kind: store.KindJournalEntry, Project: goProject.Key, CreatedAt: day, Text: text, Live: true},
		Values:   values,
	}
}

// loader loads the vectors of person from what it holds, counting its loads.
type loader struct {
	mu     sync.Mutex
	held   map[int64][]Embedded
	loads  int
	err    error
	during func()
}

func (l *loader) load(_ context.Context, person int64) ([]Embedded, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.loads++
	if l.during != nil {
		l.during()
	}
	return l.held[person], l.err
}

// ids returns the ids of the candidates of each list.
func ids(lists [][]candidate) [][]int64 {
	all := make([][]int64, len(lists))
	for i, list := range lists {
		for _, c := range list {
			all[i] = append(all[i], c.id)
		}
	}
	return all
}

func TestTheMemoryFindsTheMostSimilarVectorsFirstForEachQuery(t *testing.T) {
	l := &loader{held: map[int64][]Embedded{1: {
		embedded(10, "x", 1, 0, 0),
		embedded(11, "xy", 1, 1, 0),
		embedded(12, "y", 0, 1, 0),
		embedded(13, "-x", -1, 0, 0),
	}}}
	m := newMemory(3, l.load)

	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0, 0}, {0, 2, 0}, {1, 0}, {0, 0, 0}}, 3)

	require.NoError(t, err)
	// 10 and 13 are as far from the second query: the newer goes first. A query of another
	// dimension, or of no length, finds nothing.
	assert.Equal(t, [][]int64{{10, 11, 12}, {12, 11, 13}, nil, nil}, ids(near))
	assert.InDelta(t, 1, near[0][0].score, 0.01)
	assert.InDelta(t, math.Sqrt2/2, near[0][1].score, 0.01)
	assert.Equal(t, fingerprint("x"), near[0][0].print)
	assert.Equal(t, 1, l.loads)
}

func TestTheMemoryLoadsAPersonOnceAndKeepsPeopleApart(t *testing.T) {
	l := &loader{held: map[int64][]Embedded{1: {embedded(10, "x", 1, 0)}, 2: {embedded(20, "x", 1, 0)}}}
	m := newMemory(2, l.load)

	for range 3 {
		near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0}}, 10)
		require.NoError(t, err)
		assert.Equal(t, [][]int64{{10}}, ids(near))
	}
	near, err := m.scan(t.Context(), 2, Filter{All: true}, [][]float32{{1, 0}}, 10)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{20}}, ids(near))
	assert.Equal(t, 2, l.loads)
}

func TestTheMemoryLoadsAgainAfterALoadThatFailed(t *testing.T) {
	failure := errors.New("the database is locked")
	l := &loader{held: map[int64][]Embedded{1: {embedded(10, "x", 1)}}, err: failure}
	m := newMemory(1, l.load)

	_, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1}}, 10)
	require.ErrorIs(t, err, failure)
	l.err = nil
	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1}}, 10)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{10}}, ids(near))
}

func TestTheMemoryLoadsApartFromASearchThatEndsFirst(t *testing.T) {
	release := make(chan struct{})
	l := &loader{held: map[int64][]Embedded{1: {embedded(10, "x", 1)}}, during: func() { <-release }}
	m := newMemory(1, l.load)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	_, err := m.scan(ctx, 1, Filter{All: true}, [][]float32{{1}}, 10)
	require.ErrorIs(t, err, context.Canceled)
	close(release)
	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1}}, 10)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{10}}, ids(near))
	assert.Equal(t, 1, l.loads, "the next search waits for the load under way")
}

func TestTheMemoryKeepsTheNewestOfDocumentsAsNearWhereverTheyAre(t *testing.T) {
	const n = 3 * chunk
	all := make([]Embedded, n)
	for i := range all {
		all[i] = embedded(int64(i+1), "v", 1, 0)
	}
	// The newest are read last, by the last goroutine.
	m := newMemory(2, (&loader{held: map[int64][]Embedded{1: all}}).load)

	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0}}, 3)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{n, n - 1, n - 2}}, ids(near))
}

func TestTheMemoryReadsTheScopeOfItsFilterWhateverTheLifeOfADocument(t *testing.T) {
	tools := embedded(11, "tools", 1, 0)
	tools.Document.Project = "github.com/golang/tools"
	replaced := embedded(12, "fact", 1, 0)
	replaced.Document.Kind, replaced.Document.Level = store.KindFact, records.LevelProject
	replaced.Document.State, replaced.Document.Live = records.StateReplaced, false
	closed := embedded(13, "closed", 1, 0)
	closed.Document.Kind, closed.Document.Live = store.KindThread, false
	l := &loader{held: map[int64][]Embedded{1: {embedded(10, "go", 1, 0), tools, replaced, closed}}}
	m := newMemory(2, l.load)
	place := records.Place{Level: records.LevelProject, Key: goProject.Key}

	within, err := m.scan(t.Context(), 1, Within(goProject), [][]float32{{1, 0}}, 10)
	require.NoError(t, err)
	placed, err := m.scan(t.Context(), 1, Filter{Place: &place}, [][]float32{{1, 0}}, 10)
	require.NoError(t, err)

	// The search reads the life of each document from the table, which the memory never sees.
	assert.ElementsMatch(t, []int64{10, 12, 13}, ids(within)[0])
	assert.Equal(t, [][]int64{{12}}, ids(placed))
}

func TestTheMemoryKeepsTheVectorsAddedOnceLoaded(t *testing.T) {
	l := &loader{held: map[int64][]Embedded{1: {embedded(10, "x", 1, 0)}}}
	m := newMemory(2, l.load)
	added := func() ([]entry, error) {
		return []entry{
			{doc: embedded(10, "y", 0, 1).Document, text: "y", values: []float32{0, 1}},
			{doc: embedded(11, "x", 1, 0).Document, text: "x", values: []float32{1, 0}},
			{doc: embedded(12, "z", 1).Document, text: "z", values: []float32{1}},
		}, nil
	}

	require.NoError(t, m.add(1, added), "nothing to add to before the first load")
	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0}}, 10)
	require.NoError(t, err)
	assert.Equal(t, [][]int64{{10}}, ids(near))
	require.NoError(t, m.add(1, added))
	near, err = m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0}}, 10)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{11, 10}}, ids(near), "a vector of another dimension is left out")
	assert.Equal(t, fingerprint("y"), near[0][1].print)
	failure := errors.New("failure")
	require.ErrorIs(t, m.add(1, func() ([]entry, error) { return nil, failure }), failure)
}

func TestTheMemoryDropsADocument(t *testing.T) {
	l := &loader{held: map[int64][]Embedded{1: {
		embedded(10, "a", 1, 0, 0), embedded(11, "b", 0, 1, 0), embedded(12, "c", 0, 0, 1),
	}}}
	m := newMemory(3, l.load)
	m.drop(1, 10)
	_, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0, 0}}, 10)
	require.NoError(t, err)

	m.drop(1, 10)
	m.drop(1, 99)
	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{0, 0, 1}, {0, 1, 0}}, 1)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{12}, {11}}, ids(near))
	m.drop(1, 12)
	m.drop(1, 11)
	near, err = m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{0, 0, 1}}, 10)
	require.NoError(t, err)
	assert.Equal(t, [][]int64{nil}, ids(near))
}

func TestTheMemoryDropsADocumentForgottenWhileItLoads(t *testing.T) {
	m := (*memory)(nil)
	dropped := make(chan struct{})
	l := &loader{held: map[int64][]Embedded{1: {embedded(10, "a", 1), embedded(11, "b", 1)}}}
	l.during = func() {
		go func() {
			m.drop(1, 10)
			close(dropped)
		}()
	}
	m = newMemory(1, l.load)

	_, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1}}, 10)
	require.NoError(t, err)
	<-dropped
	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1}}, 10)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{11}}, ids(near))
}

func TestTheMemoryScansInChunks(t *testing.T) {
	const n = 3 * chunk
	all := make([]Embedded, n)
	for i := range all {
		all[i] = embedded(int64(i+1), "v", 0, 1)
	}
	// The nearest, one in each chunk, the nearest last.
	all[2*chunk+5].Values, all[chunk+5].Values, all[5].Values = []float32{1, 0}, []float32{1, 0.5}, []float32{1, 1}
	m := newMemory(2, (&loader{held: map[int64][]Embedded{1: all}}).load)

	near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{{1, 0}}, 3)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{2*chunk + 6, chunk + 6, 6}}, ids(near))
}

func TestQuantizingKeepsTheCosine(t *testing.T) {
	r := rand.New(rand.NewPCG(1, 2))
	for range 100 {
		a, b := random(r, 1024), random(r, 1024)
		qa, qb := make([]int8, 1024), make([]int8, 1024)
		sa, sb := quantize(a, qa), quantize(b, qb)

		assert.InDelta(t, cosine(a, b), float64(dot(qa, qb))*float64(sa)*float64(sb), 0.01)
	}
	zero := []int8{1, 1, 1}
	assert.Zero(t, quantize([]float32{0, 0, 0}, zero))
	assert.Zero(t, quantize([]float32{float32(math.Inf(1)), 0, 0}, zero))
	assert.Equal(t, []int8{0, 0, 0}, zero)
	odd := []int8{1, 2, 3, 4, 5, 6, 7, 8, 9}
	assert.Equal(t, int32(285), dot(odd, odd), "the values past the last eight")
}

func TestQuantizedVectorsRankTheNearestAsFloat32Does(t *testing.T) {
	const n, dimension, k = 2000, 256, 10
	r := rand.New(rand.NewPCG(3, 4))
	all := make([]Embedded, n)
	for i := range all {
		all[i] = embedded(int64(i+1), "v", random(r, dimension)...)
	}
	m := newMemory(dimension, (&loader{held: map[int64][]Embedded{1: all}}).load)
	var overlap int
	const queries = 20
	for range queries {
		// A query near a document, as a search near the record it looks for.
		q := slices.Clone(all[r.IntN(n)].Values)
		for i := range q {
			q[i] += float32(r.NormFloat64()) * 0.05
		}
		cosines := make(map[int64]float64, n)
		for _, e := range all {
			cosines[e.Document.ID] = cosine(e.Values, q)
		}
		want := slices.Clone(all)
		slices.SortFunc(want, func(a, b Embedded) int { return cmp.Compare(cosines[b.Document.ID], cosines[a.Document.ID]) })

		near, err := m.scan(t.Context(), 1, Filter{All: true}, [][]float32{q}, k)
		require.NoError(t, err)

		require.Equal(t, want[0].Document.ID, near[0][0].id, "the nearest first")
		for _, c := range near[0] {
			if slices.ContainsFunc(want[:k], func(e Embedded) bool { return e.Document.ID == c.id }) {
				overlap++
			}
		}
	}
	assert.GreaterOrEqual(t, float64(overlap)/(queries*k), 0.9, "the ten nearest of float32")
}

func random(r *rand.Rand, dimension int) []float32 {
	v := make([]float32, dimension)
	for i := range v {
		v[i] = float32(r.NormFloat64())
	}
	return v
}

// BenchmarkScan scans the vectors of 30,000 documents of dimension 1024 of one scope, as the
// recall does: three queries and the message. It reports the memory the vectors take per document.
func BenchmarkScan(b *testing.B) {
	const n, dimension = 30_000, 1024
	var before, after runtime.MemStats
	runtime.GC()
	runtime.ReadMemStats(&before)
	r := rand.New(rand.NewPCG(5, 6))
	l := &loader{held: map[int64][]Embedded{1: make([]Embedded, n)}}
	for i := range l.held[1] {
		e := embedded(int64(i+1), "v", random(r, dimension)...)
		// As read from the table, each document with words of its own.
		e.Document.Project, e.Document.Organization = strings.Clone(goProject.Key), strings.Clone(goProject.Organization)
		e.Document.Session = records.SessionKey{Agent: strings.Clone("claude-code"), ID: fmt.Sprintf("%036d", i/20)}
		l.held[1][i] = e
	}
	m := newMemory(dimension, l.load)
	_, err := m.loaded(b.Context(), 1)
	require.NoError(b, err)
	l.held = nil
	runtime.GC()
	runtime.ReadMemStats(&after)
	perDocument := float64(after.HeapAlloc-before.HeapAlloc) / n
	queries := [][]float32{random(r, dimension), random(r, dimension), random(r, dimension), random(r, dimension)}

	for _, count := range []int{1, 4} {
		b.Run(strconv.Itoa(count)+" queries", func(b *testing.B) {
			for b.Loop() {
				_, err := m.scan(b.Context(), 1, Within(goProject), queries[:count], 100)
				require.NoError(b, err)
			}
			b.ReportMetric(perDocument, "B/document")
		})
	}
}
