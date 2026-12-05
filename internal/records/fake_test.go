package records_test

import (
	"context"
	"errors"
	"maps"
	"slices"
	"sync"
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

var (
	errFailure  = errors.New("failure")
	errReadOnly = errors.New("read only")
)

// failing is the text of a record the fake keepers refuse to restore.
const failing = "This record cannot be written."

// memory is a fake store.Store that keeps the records of every person in memory: a unit of work
// works on a copy of them, which takes their place once the unit of work is kept, as a
// transaction does.
type memory struct {
	mu    sync.Mutex
	state state
	// units are the units of work run, in their order: "read" or "write".
	units []string
	// asked are the ids each Get of a fake keeper was asked, in their order.
	asked [][]int64
	// begin fails every unit of work before it runs; kind fails every IDs.Kind.
	begin, kind error
}

// state is what memory holds.
type state struct {
	last  int64
	kinds map[int64]owned
	held  map[int64]held
}

// owned is the person and the kind the sequence gave an id to.
type owned struct {
	person int64
	kind   store.Kind
}

// held is a record of a person.
type held struct {
	person   int64
	restored records.Restored
}

func newMemory() *memory {
	return &memory{state: state{kinds: map[int64]owned{}, held: map[int64]held{}}}
}

func (m *memory) WithTx(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return m.run(ctx, "write", fn)
}

func (m *memory) Read(ctx context.Context, fn func(ctx context.Context, tx store.Tx) error) error {
	return m.run(ctx, "read", fn)
}

func (m *memory) run(ctx context.Context, unit string, fn func(ctx context.Context, tx store.Tx) error) error {
	if err := store.Outside(ctx); err != nil {
		return err
	}
	m.mu.Lock()
	m.units = append(m.units, unit)
	if m.begin != nil {
		m.mu.Unlock()
		return m.begin
	}
	work := state{last: m.state.last, kinds: maps.Clone(m.state.kinds), held: maps.Clone(m.state.held)}
	m.mu.Unlock()
	tx := &tx{memory: m, state: &work, readOnly: unit == "read"}
	if err := fn(store.ContextInTx(ctx), tx); err != nil {
		return err
	}
	if !tx.readOnly {
		m.mu.Lock()
		m.state = work
		m.mu.Unlock()
	}
	return nil
}

// records returns how many records memory holds, of every person.
func (m *memory) records() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return len(m.state.held)
}

// forget deletes the record id, whose id stays given.
func (m *memory) forget(id int64) {
	m.mu.Lock()
	defer m.mu.Unlock()
	delete(m.state.held, id)
}

// give gives an id of kind to person without a record: an id of a kind no keeper keeps.
func (m *memory) give(person int64, kind store.Kind) int64 {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.state.last++
	m.state.kinds[m.state.last] = owned{person: person, kind: kind}
	return m.state.last
}

// tx is a unit of work of memory.
type tx struct {
	memory   *memory
	state    *state
	readOnly bool
}

func (t *tx) IDs() store.IDs { return ids{t} }

// ids is the sequence of identifiers of a unit of work of memory.
type ids struct{ tx *tx }

func (i ids) Next(_ context.Context, person int64, kind store.Kind) (int64, error) {
	if i.tx.readOnly {
		return 0, errReadOnly
	}
	i.tx.state.last++
	i.tx.state.kinds[i.tx.state.last] = owned{person: person, kind: kind}
	return i.tx.state.last, nil
}

func (i ids) Kind(_ context.Context, person, id int64) (store.Kind, error) {
	if i.tx.memory.kind != nil {
		return "", i.tx.memory.kind
	}
	o, ok := i.tx.state.kinds[id]
	if !ok || o.person != person {
		return "", store.ErrIDNotFound
	}
	return o.kind, nil
}

// keeper is a fake records.Keeper of one kind, bound to a unit of work of memory: it keeps a
// record as it was restored, and finds it again by its project, its date and its text.
type keeper struct {
	kind store.Kind
	tx   *tx
}

// kindKeeper returns the KindKeeper of the fake keeper of kind.
func kindKeeper(kind store.Kind) records.KindKeeper {
	return records.KindKeeper{Kind: kind, Keeper: func(t store.Tx) records.Keeper {
		return &keeper{kind: kind, tx: t.(*tx)}
	}}
}

// allKeepers returns the Keepers of every kind, fake ones.
func allKeepers(t *testing.T) records.Keepers {
	t.Helper()
	keepers, err := records.NewKeepers([]records.KindKeeper{
		kindKeeper(store.KindJournalEntry), kindKeeper(store.KindSessionSummary),
		kindKeeper(store.KindThread), kindKeeper(store.KindFact),
	})
	require.NoError(t, err)
	return keepers
}

func (k *keeper) Get(_ context.Context, person int64, ids []int64) ([]records.Record, error) {
	k.tx.memory.mu.Lock()
	k.tx.memory.asked = append(k.tx.memory.asked, slices.Clone(ids))
	k.tx.memory.mu.Unlock()
	var got []records.Record
	// The other order, as a keeper may answer in any.
	for _, id := range slices.Backward(ids) {
		h, ok := k.tx.state.held[id]
		if !ok || h.person != person || h.restored.Kind != k.kind {
			continue
		}
		r := h.restored
		level := records.LevelProject
		if r.Kind == store.KindFact {
			level = r.Level
		}
		got = append(got, records.Record{
			ID: id, Kind: r.Kind, Level: level, Project: r.Project, CreatedAt: r.CreatedAt,
			Text: r.Text, State: r.State, ReplacedBy: r.ReplacedBy,
		})
	}
	return got, nil
}

func (k *keeper) Restore(ctx context.Context, person int64, r records.Restored) (int64, error) {
	switch {
	case k.tx.readOnly:
		return 0, errReadOnly
	case r.Kind != k.kind:
		return 0, errors.New("a record of another kind")
	case r.Text == failing:
		return 0, errFailure
	}
	for id, h := range k.tx.state.held {
		if h.person == person && h.restored.Kind == r.Kind && h.restored.Project.Key == r.Project.Key &&
			h.restored.CreatedAt.Equal(r.CreatedAt) && h.restored.Text == r.Text {
			return id, nil
		}
	}
	id, err := k.tx.IDs().Next(ctx, person, r.Kind)
	if err != nil {
		return 0, err
	}
	k.tx.state.held[id] = held{person: person, restored: r}
	return id, nil
}

func (*keeper) Delete(context.Context, int64, int64) (records.Text, error) {
	return records.Text{}, errors.New("not a part of the records")
}

func (*keeper) Texts(context.Context, int64, []int64) ([]records.Text, error) {
	return nil, errors.New("not a part of the records")
}

func (*keeper) Rewrite(context.Context, int64, records.Text) error {
	return errors.New("not a part of the records")
}

func (*keeper) OfSessions(context.Context, int64, []records.SessionKey) ([]int64, error) {
	return nil, errors.New("not a part of the records")
}
