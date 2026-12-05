package search

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/embedding"
)

// Embed embeds the EmbedBatch documents of the person that have waited the longest for a vector of
// the model of the embedder, keeps their vectors, and adds them to those in memory. An embedder
// that is not ready fails it with embedding.ErrNotReady, which is no fault of the documents.
func (s *searcher) Embed(ctx context.Context, person int64) error {
	if !s.embedder.Ready() {
		return fmt.Errorf("embed the documents: %w", embedding.ErrNotReady)
	}
	model := s.embedder.Model()
	waiting, err := s.vectors.Unembedded(ctx, person, model, EmbedBatch)
	if err != nil || len(waiting) == 0 {
		return err
	}
	texts := make([]string, len(waiting))
	for i, d := range waiting {
		texts[i] = d.Text
	}
	values, err := s.embedder.EmbedDocuments(ctx, texts)
	if err != nil {
		return fmt.Errorf("embed the documents: %w", err)
	}
	if len(values) != len(waiting) {
		return fmt.Errorf("embed the documents: the embedder made %d vectors of %d texts", len(values), len(waiting))
	}
	vectors := make([]Vector, len(waiting))
	ids := make([]int64, len(waiting))
	for i, d := range waiting {
		vectors[i], ids[i] = Vector{ID: d.ID, Text: d.Text, Values: values[i]}, d.ID
	}
	if err := s.vectors.Put(ctx, person, model, vectors); err != nil {
		return err
	}
	return s.memory.add(person, func() ([]entry, error) {
		docs, err := s.index.Documents(ctx, person, ids)
		if err != nil {
			return nil, err
		}
		byID := make(map[int64]Document, len(docs))
		for _, d := range docs {
			byID[d.ID] = d
		}
		var entries []entry
		for _, v := range vectors {
			// A document deleted since, or whose text changed, kept no vector.
			if d, ok := byID[v.ID]; ok && d.Text == v.Text {
				entries = append(entries, entry{doc: d, text: v.Text, values: v.Values})
			}
		}
		return entries, nil
	})
}
