package knowledge

import (
	"context"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// mergeWork is the work MergeWorkName: each of its items is a draft waiting, keyed by its person
// and its row (records.Job), which a run merges.
type mergeWork struct {
	store  store.Store
	drafts store.Repository[Drafts]
	merger Merger
}

// NewMergeWork returns the work MergeWorkName, which merges the drafts with merger.
func NewMergeWork(s store.Store, drafts store.Repository[Drafts], merger Merger) jobs.Work {
	return &mergeWork{store: s, drafts: drafts, merger: merger}
}

// Name returns MergeWorkName.
func (w *mergeWork) Name() string { return MergeWorkName }

// Due returns the keys of the drafts waiting, the oldest first, limit at most, those set aside left
// out.
func (w *mergeWork) Due(ctx context.Context, limit int) ([]string, error) {
	return due(ctx, w.store, func(ctx context.Context, tx store.Tx) ([]records.Job, error) {
		return w.drafts(tx).Due(ctx, limit)
	})
}

// Run merges the draft key names, its calls of the model with the priority of the ends of
// sessions, which the drafts come from; a draft merged already is done.
func (w *mergeWork) Run(ctx context.Context, key string) error {
	job, err := records.ParseJob(key)
	if err != nil {
		return fmt.Errorf("run a merge: %w", err)
	}
	ctx = jobs.WithPriority(ctx, jobs.PrioritySessionEnd)
	return ran(job.Person, w.merger.Merge(ctx, job.Person, job.ID), ErrDraftNotFound)
}

// rewriteWork is the work RewriteWorkName: each of its items is a rewrite waiting, keyed by its
// person and its row (records.Job), which a run does.
type rewriteWork struct {
	store    store.Store
	rewrites store.Repository[Rewrites]
	rewriter Rewriter
}

// NewRewriteWork returns the work RewriteWorkName, which does the rewrites with rewriter.
func NewRewriteWork(s store.Store, rewrites store.Repository[Rewrites], rewriter Rewriter) jobs.Work {
	return &rewriteWork{store: s, rewrites: rewrites, rewriter: rewriter}
}

// Name returns RewriteWorkName.
func (w *rewriteWork) Name() string { return RewriteWorkName }

// Due returns the keys of the rewrites waiting, the oldest first, limit at most, those set aside
// left out.
func (w *rewriteWork) Due(ctx context.Context, limit int) ([]string, error) {
	return due(ctx, w.store, func(ctx context.Context, tx store.Tx) ([]records.Job, error) {
		return w.rewrites(tx).Due(ctx, limit)
	})
}

// Run does the rewrite key names, its calls of the model with the priority of the rest, after
// every other; a rewrite done already is done.
func (w *rewriteWork) Run(ctx context.Context, key string) error {
	job, err := records.ParseJob(key)
	if err != nil {
		return fmt.Errorf("run a rewrite: %w", err)
	}
	ctx = jobs.WithPriority(ctx, jobs.PriorityRest)
	return ran(job.Person, w.rewriter.Rewrite(ctx, job.Person, job.ID), ErrRewriteNotFound)
}

// ran returns what the runner reads of err, the end of a run of an item of person: nil for an item
// done already, which fails with done; an outage, wrapping jobs.ErrLater, for a model that cannot
// be reached, which is no fault of the item; a hold of the item (jobs.Held), for a model that cannot
// be reached with the credentials the work of the person runs with.
func ran(person int64, err, done error) error {
	switch {
	case err == nil || errors.Is(err, done):
		return nil
	case errors.Is(err, model.ErrCredentialsUnavailable):
		return jobs.Held(person, err)
	case errors.Is(err, model.ErrUnavailable):
		return fmt.Errorf("%w: %w", jobs.ErrLater, err)
	default:
		return err
	}
}

// due returns the keys of the work waiting that jobs reads, in a unit of work of s that only reads.
func due(ctx context.Context, s store.Store, jobs func(ctx context.Context, tx store.Tx) ([]records.Job, error)) ([]string, error) {
	var found []records.Job
	if err := s.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		found, err = jobs(ctx, tx)
		return err
	}); err != nil {
		return nil, fmt.Errorf("find the work waiting: %w", err)
	}
	keys := make([]string, len(found))
	for i, j := range found {
		keys[i] = j.Key()
	}
	return keys, nil
}
