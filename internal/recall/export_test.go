package recall

import (
	"encoding/json"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/search"
)

// The prompts and the schemas of the models, which the tests compare with docs/memory.md and with
// what the models get.
const (
	Rewriter = rewriter
	Selector = selector
)

// RewriterSchema and SelectorSchema are the schemas of the answers of the models.
var RewriterSchema, SelectorSchema json.RawMessage = rewriterSchema, selectorSchema

// SweepEvery is how often a start looks for the recalls Keep old.
const SweepEvery = sweepEvery

// NewWithClock returns the Recalls of NewRecalls, which read the time from now.
func NewWithClock(lc fx.Lifecycle, models model.Registry, searcher search.Searcher, log zerolog.Logger,
	now func() time.Time,
) (Recalls, error) {
	return newRecalls(lc, models, searcher, log, now)
}

// Settle waits until no recall of r is at work, so that a test reads where each ended.
func Settle(r Recalls) {
	r.(*recalls).running.Wait()
}

// Kept returns how many recalls r keeps, whoever they are of.
func Kept(r Recalls) int {
	rs := r.(*recalls)
	rs.mu.Lock()
	defer rs.mu.Unlock()
	n := 0
	for _, mine := range rs.people {
		n += len(mine)
	}
	return n
}
