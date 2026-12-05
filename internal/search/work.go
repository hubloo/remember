package search

import (
	"context"
	"errors"
	"fmt"
	"strconv"

	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/records"
)

// EmbedWorkName names the work in the background of the index, which Documents wakes.
const EmbedWorkName = "search.embed"

// embedWork is search.embed: each item a person with documents without a vector of the model of
// the embedder, keyed by the id of the person alone, each run embedding one batch of them.
type embedWork struct {
	searcher Searcher
	vectors  Vectors
	embedder embedding.Embedder
}

// NewEmbedWork returns the work in the background that embeds the documents through searcher,
// which finds them in vectors and asks embedder for the name of its model.
func NewEmbedWork(searcher Searcher, vectors Vectors, embedder embedding.Embedder) jobs.Work {
	return &embedWork{searcher: searcher, vectors: vectors, embedder: embedder}
}

func (w *embedWork) Name() string {
	return EmbedWorkName
}

// Due returns the keys of the people whose documents have waited the longest for a vector, limit
// at most, those set aside left out (Vectors.Waiting).
func (w *embedWork) Due(ctx context.Context, limit int) ([]string, error) {
	people, err := w.vectors.Waiting(ctx, w.embedder.Model(), limit)
	if err != nil {
		return nil, err
	}
	return keysOf(people), nil
}

// Run embeds a batch of the documents of the person key; a person with none left, or removed, is
// done. An embedder that is not ready is an outage, which wraps jobs.ErrLater.
func (w *embedWork) Run(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("embed the documents: %w", err)
	}
	person, err := personOf(key)
	if err != nil {
		return err
	}
	err = w.searcher.Embed(ctx, person)
	if errors.Is(err, embedding.ErrNotReady) {
		return fmt.Errorf("%w: %w", jobs.ErrLater, err)
	}
	return err
}

// PurgeWorkName names the work in the background that purges the full-text index after a forget,
// which Documents.Forgotten wakes.
const PurgeWorkName = "search.purge"

// purgeWork is search.purge: each item a person who asked for a purge of the full-text index,
// keyed by the id of the person alone, each run purging it (Index.Purge).
type purgeWork struct {
	index Index
}

// NewPurgeWork returns the work in the background that purges the full-text index of index.
func NewPurgeWork(index Index) jobs.Work {
	return &purgeWork{index: index}
}

func (w *purgeWork) Name() string {
	return PurgeWorkName
}

// Due returns the keys of the people who wait for a purge the longest, limit at most, those set
// aside left out (Index.Purging).
func (w *purgeWork) Due(ctx context.Context, limit int) ([]string, error) {
	people, err := w.index.Purging(ctx, limit)
	if err != nil {
		return nil, err
	}
	return keysOf(people), nil
}

// Run purges the index for the person key; a person who waits for none, or removed, is done.
func (w *purgeWork) Run(ctx context.Context, key string) error {
	person, err := personOf(key)
	if err != nil {
		return err
	}
	return w.index.Purge(ctx, person)
}

// keysOf returns the keys of people.
func keysOf(people []int64) []string {
	keys := make([]string, len(people))
	for i, person := range people {
		keys[i] = strconv.FormatInt(person, 10)
	}
	return keys
}

// personOf returns the person a key names. A key is the id of a person as keysOf writes it, and no
// other way of writing it, so that the runner never keeps the attempts of one person under two
// keys.
func personOf(key string) (int64, error) {
	person, err := strconv.ParseInt(key, 10, 64)
	if err != nil || person <= 0 || strconv.FormatInt(person, 10) != key {
		return 0, fmt.Errorf("%w: %q", records.ErrInvalidJob, key)
	}
	return person, nil
}
