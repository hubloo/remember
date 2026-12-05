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
	keys := make([]string, len(people))
	for i, person := range people {
		keys[i] = strconv.FormatInt(person, 10)
	}
	return keys, nil
}

// Run embeds a batch of the documents of the person key; a person with none left, or removed, is
// done. An embedder that is not ready is an outage, which wraps jobs.ErrLater.
func (w *embedWork) Run(ctx context.Context, key string) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("embed the documents: %w", err)
	}
	// A key is the id of a person as Due writes it, and no other way of writing it, so that the
	// runner never keeps the attempts of one person under two keys.
	person, err := strconv.ParseInt(key, 10, 64)
	if err != nil || person <= 0 || strconv.FormatInt(person, 10) != key {
		return fmt.Errorf("%w: %q", records.ErrInvalidJob, key)
	}
	err = w.searcher.Embed(ctx, person)
	if errors.Is(err, embedding.ErrNotReady) {
		return fmt.Errorf("%w: %w", jobs.ErrLater, err)
	}
	return err
}
