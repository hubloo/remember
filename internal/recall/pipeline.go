package recall

import (
	"context"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/search"
)

// effort is the effort of both models of the recall, which someone waits for.
const effort = model.EffortLow

const (
	// rewriteTimeout bounds the call of the fast model: a recall that comes after the first
	// actions of its turn waits for the next one.
	rewriteTimeout = 30 * time.Second
	// selectTimeout bounds the call of the strong model, which reads the candidates.
	selectTimeout = time.Minute
)

// pipeline rewrites a message into searches, searches the memory and selects what matters.
type pipeline struct {
	fast     model.Model
	strong   model.Model
	searcher search.Searcher
}

// run returns where the recall of m, started at at, ends: StateEmpty when the rewriter writes no
// query, the search finds no candidate, or the selector picks none; StateReady with the items
// otherwise. The candidates forgotten while the recall is at work never reach the selector. An
// error when a model fails, answers outside its schema, or the search fails.
func (p pipeline) run(ctx context.Context, person int64, m Message, at time.Time,
	forgotten func(id int64) bool,
) (Result, error) {
	s := situationOf(m)
	queries, err := p.rewrite(ctx, person, s)
	if err != nil {
		return Result{}, err
	}
	if len(queries) == 0 {
		return Result{State: StateEmpty}, nil
	}
	found, err := p.searcher.Search(ctx, person, search.Query{
		Texts:   queries,
		Message: m.Text,
		Scope:   search.ScopeCurrent,
		Project: m.Project,
		Before:  at,
		Session: m.Session,
		Since:   at.Add(-Recent),
		Limit:   Candidates,
	})
	if err != nil {
		return Result{}, fmt.Errorf("search the memory: %w", err)
	}
	var hits []search.Hit
	for _, hit := range found.Hits {
		if len(hits) < Candidates && !forgotten(hit.ID) {
			hits = append(hits, hit)
		}
	}
	if len(hits) == 0 {
		return Result{State: StateEmpty}, nil
	}
	items, err := p.choose(ctx, person, s, hits)
	if err != nil {
		return Result{}, err
	}
	if len(items) == 0 {
		return Result{State: StateEmpty}, nil
	}
	return Result{State: StateReady, Items: items}, nil
}

// rewrite asks the fast model for the search queries of s, a situation of person.
func (p pipeline) rewrite(ctx context.Context, person int64, s situation) ([]string, error) {
	resp, err := p.fast.Complete(ctx, model.Request{
		System:  rewriter,
		Prompt:  prompt(s),
		Schema:  rewriterSchema,
		Effort:  effort,
		Timeout: rewriteTimeout,
		Person:  person,
	})
	if err != nil {
		return nil, fmt.Errorf("rewrite the message: %w", err)
	}
	return queriesOf(resp.Text)
}

// choose asks the strong model which of hits matter for s, a situation of person, each with its
// takeaway.
func (p pipeline) choose(ctx context.Context, person int64, s situation, hits []search.Hit) ([]Item, error) {
	candidates := make([]candidate, len(hits))
	for i, hit := range hits {
		candidates[i] = candidateOf(hit)
	}
	resp, err := p.strong.Complete(ctx, model.Request{
		System:  selector,
		Prompt:  prompt(selection{situation: s, Candidates: candidates}),
		Schema:  selectorSchema,
		Effort:  effort,
		Timeout: selectTimeout,
		Person:  person,
	})
	if err != nil {
		return nil, fmt.Errorf("select the candidates: %w", err)
	}
	return itemsOf(resp.Text, hits)
}
