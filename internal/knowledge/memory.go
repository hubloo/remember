package knowledge

import (
	"fmt"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// Params are what the knowledge reads and writes through, which Fx gives it.
type Params struct {
	fx.In

	Store store.Store
	// Facts, Drafts and Rewrites are the repositories of the knowledge, bound to a unit of work.
	Facts    store.Repository[Facts]
	Drafts   store.Repository[Drafts]
	Rewrites store.Repository[Rewrites]
	// Documents writes the document of each fact, in the unit of work that writes the fact.
	Documents store.Repository[search.Documents]
	// Searcher finds the candidates of the merging.
	Searcher search.Searcher
	// Keepers deletes and rewrites the records of every kind.
	Keepers records.Keepers
	// Models gives the strong model, which places, merges and rewrites.
	Models model.Registry
	// Droppers drop a forgotten record from what their domains keep in memory.
	Droppers []Dropper `group:"knowledge.droppers"`
	// Waker wakes the rewrites once Forget has queued one, and the merges once a rewrite lets
	// drafts go.
	Waker jobs.Waker
	// Log tells the rewrites that forgot more, by their ids alone.
	Log zerolog.Logger
}

// memory is the knowledge of every person: their facts, their merging and forgetting. It is the
// Knowledge, the Merger and the Rewriter at once, so that the merges of Remember and those of the
// background take the same turns.
type memory struct {
	store     store.Store
	facts     store.Repository[Facts]
	drafts    store.Repository[Drafts]
	rewrites  store.Repository[Rewrites]
	documents store.Repository[search.Documents]
	searcher  search.Searcher
	keepers   records.Keepers
	model     model.Model
	droppers  []Dropper
	waker     jobs.Waker
	log       zerolog.Logger
	// mergeTurns runs the merges of a person one at a time, rewriteTurns their rewrites.
	mergeTurns, rewriteTurns *turns
	now                      func() time.Time
}

func newMemory(p Params) (*memory, error) {
	strong, err := p.Models.Model(model.Strong)
	if err != nil {
		return nil, fmt.Errorf("make the knowledge: %w", err)
	}
	return &memory{
		store:        p.Store,
		facts:        p.Facts,
		drafts:       p.Drafts,
		rewrites:     p.Rewrites,
		documents:    p.Documents,
		searcher:     p.Searcher,
		keepers:      p.Keepers,
		model:        strong,
		droppers:     p.Droppers,
		waker:        p.Waker,
		log:          p.Log.With().Str("module", "knowledge").Logger(),
		mergeTurns:   newTurns(),
		rewriteTurns: newTurns(),
		now:          time.Now,
	}, nil
}
