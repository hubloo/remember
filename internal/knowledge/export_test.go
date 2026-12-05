package knowledge

import (
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// NewKeeper returns the records.KindKeeper of the facts.
func NewKeeper(facts store.Repository[Facts], documents store.Repository[search.Documents]) records.KindKeeper {
	return newKeeper(facts, documents)
}
