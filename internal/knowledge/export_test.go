package knowledge

import (
	"time"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// Memory is the memory of every person: the Knowledge, the Merger and the Rewriter at once.
type Memory = memory

// NewMemory returns the memory of p, on the clock now.
func NewMemory(p Params, now func() time.Time) (*Memory, error) {
	m, err := newMemory(p)
	if err != nil {
		return nil, err
	}
	m.now = now
	return m, nil
}

// MergesWaiting returns how many hold the turn of the merges of person or wait for it.
func (m *Memory) MergesWaiting(person int64) int {
	m.mergeTurns.mu.Lock()
	defer m.mergeTurns.mu.Unlock()
	if t, ok := m.mergeTurns.of[person]; ok {
		return t.users
	}
	return 0
}

// NewKeeper returns the records.KindKeeper of the facts.
func NewKeeper(facts store.Repository[Facts], documents store.Repository[search.Documents]) records.KindKeeper {
	return newKeeper(facts, documents)
}

// The prompts of the strong model, by their instructions.
var (
	PlacingSystem   = placing.system
	MergingSystem   = merging.system
	RewritingSystem = rewriting.system
)
