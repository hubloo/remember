package search

import (
	"cmp"
	"context"
	"fmt"
	"hash/maphash"
	"math"
	"runtime"
	"slices"
	"sync"
	"sync/atomic"
	"unique"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// chunk is how many vectors one goroutine of a scan reads at least: fewer would cost more to start
// than to read.
const chunk = 4096

// seed makes the fingerprints of the texts, which are compared within the process alone.
var seed = maphash.MakeSeed()

// fingerprint returns the fingerprint of a text, which tells a vector made from a text its
// document no longer holds.
func fingerprint(text string) uint64 {
	return maphash.String(seed, text)
}

// memory keeps the vectors of the documents of each person in memory, for the vector search, which
// reads every vector within a scope by brute force. The vectors of a person are loaded at their
// first search and stay until the server stops; the embedder adds those it makes, and a forgotten
// document leaves at once (Searcher.Drop).
//
// A vector is kept as int8 values, its float32 values over its length scaled so that the largest
// is 127, with that scale: a quarter of the memory of float32, about 1.3 KB per document of
// dimension 1024 with what the scope reads of it, 40 MB for 30,000 (BenchmarkScan). The scan finds
// the candidates by them, and the search scores those again by the float32 vectors of the table,
// so that their order is that of their exact cosines (Searcher).
//
// The copy follows the table without a hook on the units of work, whose writes it never sees: it
// keeps what never changes of a document, its kind, project, organization, level, session and
// date, and a fingerprint of the text of its vector. A search reads again the documents it found
// (Searcher), and leaves out those deleted, no longer within its filter, or whose text is no
// longer the text of their vector.
type memory struct {
	dimension int
	load      func(ctx context.Context, person int64) ([]Embedded, error)

	mu     sync.Mutex
	people map[int64]*shelf
}

// shelf holds the vectors of one person, slot by slot.
type shelf struct {
	// mu is held to read the slots, and to write them; a load holds it while it reads the table,
	// so that the vectors the embedder adds, and the documents dropped, wait for it.
	mu     sync.RWMutex
	loaded atomic.Bool
	// loading is the load under way; nil when none is. The mu of the memory guards it.
	loading *load
	slots   map[int64]int
	docs    []Document
	prints  []uint64
	scales  []float32
	values  []int8
}

// load is a load of the vectors of a person: done is closed once it ends, err set before.
type load struct {
	done chan struct{}
	err  error
}

// entry is a vector to keep, with its document and the text it was made from.
type entry struct {
	doc    Document
	text   string
	values []float32
}

// candidate is a document a scan found: its id, the fingerprint of the text of its vector, and the
// cosine of its vector with the vector of the query, that of their int8 values until the search
// scores it again.
type candidate struct {
	id    int64
	print uint64
	score float64
}

// newMemory returns the memory of vectors of dimension, which load reads from the table.
func newMemory(dimension int, load func(ctx context.Context, person int64) ([]Embedded, error)) *memory {
	return &memory{dimension: dimension, load: load, people: map[int64]*shelf{}}
}

// shelf returns the shelf of person, empty and not loaded when it is new.
func (m *memory) shelf(person int64) *shelf {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.shelfLocked(person)
}

// shelfLocked is shelf, with mu held.
func (m *memory) shelfLocked(person int64) *shelf {
	s, ok := m.people[person]
	if !ok {
		s = &shelf{slots: map[int64]int{}}
		m.people[person] = s
	}
	return s
}

// loaded returns the shelf of person once its vectors are loaded. The first call starts their
// load apart from ctx, which a search that ends first leaves to end for the next: every call waits
// for the load under way, or for the end of its ctx. A load that fails is tried again by the next
// call.
func (m *memory) loaded(ctx context.Context, person int64) (*shelf, error) {
	m.mu.Lock()
	s := m.shelfLocked(person)
	if s.loaded.Load() {
		m.mu.Unlock()
		return s, nil
	}
	l := s.loading
	if l == nil {
		l = &load{done: make(chan struct{})}
		s.loading = l
		go m.fill(context.WithoutCancel(ctx), person, s, l)
	}
	m.mu.Unlock()
	select {
	case <-l.done:
	case <-ctx.Done():
		return nil, fmt.Errorf("wait for the vectors: %w", ctx.Err())
	}
	if l.err != nil {
		return nil, l.err
	}
	return s, nil
}

// fill loads the vectors of person into s, holding s, and ends l.
func (m *memory) fill(ctx context.Context, person int64, s *shelf, l *load) {
	s.mu.Lock()
	all, err := m.load(ctx, person)
	if err == nil {
		for _, e := range all {
			m.keep(s, entry{doc: e.Document, text: e.Document.Text, values: e.Values})
		}
		s.loaded.Store(true)
	}
	s.mu.Unlock()
	m.mu.Lock()
	s.loading = nil
	m.mu.Unlock()
	l.err = err
	close(l.done)
}

// add keeps the vectors entries returns, when the vectors of person are loaded: otherwise their
// load will read them from the table. It calls entries with the shelf held, so that a document
// dropped meanwhile is either left out of what entries reads or dropped after.
func (m *memory) add(person int64, entries func() ([]entry, error)) error {
	s := m.shelf(person)
	s.mu.Lock()
	defer s.mu.Unlock()
	if !s.loaded.Load() {
		return nil
	}
	es, err := entries()
	if err != nil {
		return err
	}
	for _, e := range es {
		m.keep(s, e)
	}
	return nil
}

// drop takes the document id of person out of memory.
func (m *memory) drop(person, id int64) {
	s := m.shelf(person)
	s.mu.Lock()
	defer s.mu.Unlock()
	slot, ok := s.slots[id]
	if !ok {
		return
	}
	last := len(s.docs) - 1
	if slot != last {
		s.docs[slot], s.prints[slot], s.scales[slot] = s.docs[last], s.prints[last], s.scales[last]
		copy(s.values[slot*m.dimension:(slot+1)*m.dimension], s.values[last*m.dimension:])
		s.slots[s.docs[slot].ID] = slot
	}
	delete(s.slots, id)
	s.docs, s.prints, s.scales = s.docs[:last], s.prints[:last], s.scales[:last]
	s.values = s.values[:last*m.dimension]
}

// keep writes e into s, in place of the vector of its document it had; it leaves out a vector of
// another dimension, which no query compares with.
func (m *memory) keep(s *shelf, e entry) {
	if len(e.values) != m.dimension {
		return
	}
	doc := scoped(e.doc)
	slot, ok := s.slots[doc.ID]
	if !ok {
		slot = len(s.docs)
		s.slots[doc.ID] = slot
		s.docs, s.prints, s.scales = append(s.docs, doc), append(s.prints, 0), append(s.scales, 0)
		s.values = append(s.values, make([]int8, m.dimension)...)
	}
	s.docs[slot], s.prints[slot] = doc, fingerprint(e.text)
	s.scales[slot] = quantize(e.values, s.values[slot*m.dimension:(slot+1)*m.dimension])
}

// scoped returns what the memory keeps of d: what never changes of it, live and active, so that
// a scope reads it whatever its life, which the search reads from the table. Its words are
// interned: the documents of a project, or of a session, share theirs.
func scoped(d Document) Document {
	d.Text, d.FirstLine, d.Live, d.State = "", "", true, ""
	if d.Kind == store.KindFact {
		d.State = records.StateActive
	}
	d.Kind, d.Level = unique.Make(d.Kind).Value(), unique.Make(d.Level).Value()
	d.Project, d.Organization = unique.Make(d.Project).Value(), unique.Make(d.Organization).Value()
	d.Session.Agent, d.Session.ID = unique.Make(d.Session.Agent).Value(), unique.Make(d.Session.ID).Value()
	return d
}

// scan returns, for each of queries, the depth documents of person within f whose vectors are the
// most similar to it, the most similar first. It reads each vector once for every query.
func (m *memory) scan(ctx context.Context, person int64, f Filter, queries [][]float32, depth int) ([][]candidate, error) {
	s, err := m.loaded(ctx, person)
	if err != nil {
		return nil, err
	}
	qs := make([][]int8, len(queries))
	qscales := make([]float32, len(queries))
	for i, q := range queries {
		if len(q) != m.dimension {
			continue
		}
		qs[i] = make([]int8, m.dimension)
		// A query of no length, or of no finite one, is near nothing.
		if qscales[i] = quantize(q, qs[i]); qscales[i] == 0 {
			qs[i] = nil
		}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	n := len(s.docs)
	workers := max(1, min(runtime.GOMAXPROCS(0), n/chunk))
	parts := make([][]topK, workers)
	var wg sync.WaitGroup
	for w := range workers {
		lo, hi := w*n/workers, (w+1)*n/workers
		wg.Go(func() { parts[w] = m.scanRange(s, f, qs, lo, hi, depth) })
	}
	wg.Wait()
	lists := make([][]candidate, len(queries))
	for i := range queries {
		var all topK
		for _, part := range parts {
			all = append(all, part[i]...)
		}
		slices.SortFunc(all, func(a, b scored) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.id, a.id))
		})
		all = all[:min(depth, len(all))]
		for _, c := range all {
			lists[i] = append(lists[i], candidate{id: s.docs[c.slot].ID, print: s.prints[c.slot], score: float64(c.score * qscales[i])})
		}
	}
	return lists, nil
}

// scored is a slot of a shelf, the id of its document, and its score: the dot product of its int8
// values with those of a query, times its scale.
type scored struct {
	slot  int
	id    int64
	score float32
}

// below tells whether a ranks below b: a lower score, or the same and an older id, so that the
// documents a scan keeps never depend on the order it reads them in.
func below(a, b scored) bool {
	return a.score < b.score || a.score == b.score && a.id < b.id
}

// topK holds the best scored slots of a scan, as a heap whose worst is first.
type topK []scored

// scanRange returns, for each of qs, the depth slots of s from lo to hi within f with the best
// scores; none for a query of another dimension.
func (m *memory) scanRange(s *shelf, f Filter, qs [][]int8, lo, hi, depth int) []topK {
	tops := make([]topK, len(qs))
	for slot := lo; slot < hi; slot++ {
		if !f.Matches(s.docs[slot]) {
			continue
		}
		values := s.values[slot*m.dimension : (slot+1)*m.dimension]
		for i, q := range qs {
			if q != nil {
				tops[i] = tops[i].push(scored{slot: slot, id: s.docs[slot].ID, score: float32(dot(values, q)) * s.scales[slot]}, depth)
			}
		}
	}
	return tops
}

// push adds c to t, which keeps the depth best: c takes the place of the worst once t is full.
func (t topK) push(c scored, depth int) topK {
	if len(t) < depth {
		t = append(t, c)
		for i := len(t) - 1; i > 0; {
			parent := (i - 1) / 2
			if !below(t[i], t[parent]) {
				break
			}
			t[parent], t[i] = t[i], t[parent]
			i = parent
		}
		return t
	}
	if depth == 0 || !below(t[0], c) {
		return t
	}
	t[0] = c
	for i := 0; ; {
		least, left, right := i, 2*i+1, 2*i+2
		if left < len(t) && below(t[left], t[least]) {
			least = left
		}
		if right < len(t) && below(t[right], t[least]) {
			least = right
		}
		if least == i {
			return t
		}
		t[i], t[least] = t[least], t[i]
		i = least
	}
}

// quantize writes into q the int8 values of v over its length, scaled so that the largest is
// 127, and returns the scale that brings them back: the dot product of two vectors so kept, times
// their scales, is the cosine of the vectors they came from, whatever their length.
func quantize(v []float32, q []int8) float32 {
	var norm, largest float64
	for _, x := range v {
		norm += float64(x) * float64(x)
		largest = max(largest, math.Abs(float64(x)))
	}
	if norm == 0 || math.IsInf(norm, 0) || math.IsNaN(norm) {
		clear(q)
		return 0
	}
	scale := largest / 127
	for i, x := range v {
		q[i] = int8(math.Round(float64(x) / scale))
	}
	return float32(scale / math.Sqrt(norm))
}

// dot returns the dot product of a and b, of the same length. Eight sums break the chain of
// additions, which the processor then runs side by side.
func dot(a, b []int8) int32 {
	b = b[:len(a)]
	var s0, s1, s2, s3, s4, s5, s6, s7 int32
	i := 0
	for ; i+8 <= len(a); i += 8 {
		x, y := a[i:i+8:i+8], b[i:i+8:i+8]
		s0 += int32(x[0]) * int32(y[0])
		s1 += int32(x[1]) * int32(y[1])
		s2 += int32(x[2]) * int32(y[2])
		s3 += int32(x[3]) * int32(y[3])
		s4 += int32(x[4]) * int32(y[4])
		s5 += int32(x[5]) * int32(y[5])
		s6 += int32(x[6]) * int32(y[6])
		s7 += int32(x[7]) * int32(y[7])
	}
	for ; i < len(a); i++ {
		s0 += int32(a[i]) * int32(b[i])
	}
	return s0 + s1 + s2 + s3 + s4 + s5 + s6 + s7
}
