package recap_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/recap"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/store"
)

var errWrite = errors.New("the recap writes nothing")

// memory is the memory of people behind the store, the repositories and the machines a Builder
// reads. Its repositories give the records of a place as they hold them, in the order they were
// added and whatever their state: keeping the live ones in their order is the work of the recap.
type memory struct {
	t        testing.TB
	facts    map[int64]map[records.Place][]knowledge.Fact
	threads  map[int64][]session.Thread
	machines map[int64]map[int64]string

	failRead, failThreads, failNames error
	failFacts                        map[records.Place]error

	reads   int
	reading bool
	places  []records.Place
	since   []time.Time
	named   int
}

func newMemory(t testing.TB) *memory {
	return &memory{
		t:        t,
		facts:    map[int64]map[records.Place][]knowledge.Fact{},
		threads:  map[int64][]session.Thread{},
		machines: map[int64]map[int64]string{},
	}
}

// builder returns the Builder of m whose clock reads now.
func (m *memory) builder(now time.Time) recap.Builder {
	return recap.NewWithClock(m, m.factsIn, m.threadsIn, m, func() time.Time { return now })
}

func (m *memory) addFacts(person int64, facts ...knowledge.Fact) {
	if m.facts[person] == nil {
		m.facts[person] = map[records.Place][]knowledge.Fact{}
	}
	for _, fact := range facts {
		m.facts[person][fact.Place] = append(m.facts[person][fact.Place], fact)
	}
}

func (m *memory) addThreads(person int64, threads ...session.Thread) {
	m.threads[person] = append(m.threads[person], threads...)
}

// Read runs fn as a unit of work that only reads.
func (m *memory) Read(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	if m.failRead != nil {
		return m.failRead
	}
	m.reads++
	m.reading = true
	defer func() { m.reading = false }()
	return fn(store.ContextInTx(ctx), unit{})
}

// WithTx fails: the recap only reads.
func (m *memory) WithTx(context.Context, func(ctx context.Context, tx store.Tx) error) error {
	m.t.Error("the recap asked for a unit of work that writes")
	return errWrite
}

// Names returns the names of the machines of the person. internal/person runs a unit of work of
// its own for them, which fails with store.ErrNested inside another: the recap reads them before
// or after its own, never while it is open, whatever ctx it passes.
func (m *memory) Names(ctx context.Context, person int64) (map[int64]string, error) {
	require.False(m.t, m.reading, "the names are read while the unit of work of the recap is open")
	require.NoError(m.t, store.Outside(ctx), "the names are read outside the unit of work")
	m.named++
	if m.failNames != nil {
		return nil, m.failNames
	}
	return maps.Clone(m.machines[person]), nil
}

// unit is the unit of work of the memory, whose identifiers the recap never asks.
type unit struct{ store.Tx }

func (m *memory) factsIn(tx store.Tx) knowledge.Facts {
	assert.Equal(m.t, unit{}, tx, "bound to the unit of work")
	return facts{memory: m}
}

func (m *memory) threadsIn(tx store.Tx) session.Threads {
	assert.Equal(m.t, unit{}, tx, "bound to the unit of work")
	return threads{memory: m}
}

// facts are the facts of the memory; the methods the recap does not call are left to the nil
// interface.
type facts struct {
	knowledge.Facts
	memory *memory
}

func (f facts) Active(ctx context.Context, person int64, place records.Place) ([]knowledge.Fact, error) {
	m := f.memory
	require.ErrorIs(m.t, store.Outside(ctx), store.ErrNested, "the facts are read in the unit of work")
	m.places = append(m.places, place)
	if err := m.failFacts[place]; err != nil {
		return nil, err
	}
	return slices.Clone(m.facts[person][place]), nil
}

// threads are the threads of the memory; the methods the recap does not call are left to the nil
// interface.
type threads struct {
	session.Threads
	memory *memory
}

func (th threads) Open(ctx context.Context, person int64, projectKey string, since time.Time, limit int) ([]session.Thread, error) {
	m := th.memory
	require.ErrorIs(m.t, store.Outside(ctx), store.ErrNested, "the threads are read in the unit of work")
	m.since = append(m.since, since)
	assert.Zero(m.t, limit, "the recap reads the open threads whatever their count")
	if m.failThreads != nil {
		return nil, m.failThreads
	}
	var got []session.Thread
	for _, thread := range m.threads[person] {
		if thread.Project.Key == projectKey {
			got = append(got, thread)
		}
	}
	return got, nil
}
