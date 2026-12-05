package search

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"maps"
	"math"
	"slices"
	"strings"

	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
)

const (
	// minDepth is how many documents each list of a search holds at least before the fusion: the
	// fusion ranks better from lists deeper than what it keeps.
	minDepth = 50
	// EmbedBatch is how many documents one run of the embedder embeds.
	EmbedBatch = 32
)

type searcher struct {
	index    Index
	vectors  Vectors
	embedder embedding.Embedder
	memory   *memory
}

// NewSearcher returns the Searcher of the documents of index and their vectors, made by embedder.
func NewSearcher(index Index, vectors Vectors, embedder embedding.Embedder) Searcher {
	s := &searcher{index: index, vectors: vectors, embedder: embedder}
	s.memory = newMemory(embedder.Dimension(), func(ctx context.Context, person int64) ([]Embedded, error) {
		return vectors.Load(ctx, person, embedder.Model())
	})
	return s
}

func (s *searcher) Search(ctx context.Context, person int64, q Query) (Results, error) {
	texts := words(q.Texts)
	message := strings.TrimSpace(q.Message)
	if len(texts) == 0 && message == "" {
		return Results{}, ErrEmptyQuery
	}
	f, known, err := s.scope(ctx, person, q)
	if err != nil {
		return Results{}, err
	}
	if known != nil {
		return Results{Unknown: true, KnownProjects: known}, nil
	}
	f.Before, f.Session, f.Since = q.Before, q.Session, q.Since
	queries := texts
	if message != "" {
		queries = append(slices.Clip(texts), message)
	}
	hits, err := s.search(ctx, person, f, texts, queries, q.Limit)
	if err != nil {
		return Results{}, err
	}
	return Results{Hits: hits}, nil
}

func (s *searcher) Similar(ctx context.Context, person int64, place records.Place, text string, limit int) ([]Hit, error) {
	texts := words([]string{text})
	if len(texts) == 0 {
		return nil, ErrEmptyQuery
	}
	return s.search(ctx, person, Filter{Place: &place}, texts, texts, limit)
}

func (s *searcher) Drop(_ context.Context, person, id int64) error {
	s.memory.drop(person, id)
	return nil
}

// words returns the texts that hold more than spaces, trimmed.
func words(texts []string) []string {
	var kept []string
	for _, text := range texts {
		if text = strings.TrimSpace(text); text != "" {
			kept = append(kept, text)
		}
	}
	return kept
}

// scope returns the Filter of the scope of q; or, when q names no project of the person or
// several, the projects of the person, never nil.
func (s *searcher) scope(ctx context.Context, person int64, q Query) (Filter, []project.Project, error) {
	switch q.Scope {
	case ScopeCurrent, "":
		return Within(q.Project), nil, nil
	case ScopeAll:
		return Filter{All: true}, nil, nil
	case ScopeNamed:
		projects, err := s.index.Projects(ctx, person)
		if err != nil {
			return Filter{}, nil, err
		}
		if p, ok := named(projects, q.Named); ok {
			return Within(p), nil, nil
		}
		return Filter{}, append(make([]project.Project, 0, len(projects)), projects...), nil
	default:
		return Filter{}, nil, fmt.Errorf("%w: %q", ErrInvalidScope, q.Scope)
	}
}

// named returns the project of projects name names: the one of that key, else the one alone of
// that name, regardless of case.
func named(projects []project.Project, name string) (project.Project, bool) {
	name = strings.TrimSpace(name)
	var found []project.Project
	for _, p := range projects {
		if p.Key == name {
			return p, true
		}
		if strings.EqualFold(p.Key, name) || strings.EqualFold(p.Name, name) {
			found = append(found, p)
		}
	}
	if len(found) != 1 || name == "" {
		return project.Project{}, false
	}
	return found[0], true
}

// search returns the documents within f that the words of texts, or the vectors of queries, find,
// fused by rank, the best limit first.
func (s *searcher) search(ctx context.Context, person int64, f Filter, texts, queries []string, limit int) ([]Hit, error) {
	if limit <= 0 {
		return nil, nil
	}
	depth := max(limit, minDepth)
	var lists [][]int64
	for _, text := range texts {
		ids, err := s.index.Match(ctx, person, f, text, depth)
		if err != nil {
			return nil, err
		}
		lists = append(lists, ids)
	}
	// The vectors of the documents no longer within f, or whose text changed, are left out once
	// the documents are read again: the scan reads deeper to make up for them.
	near, err := s.near(ctx, person, f, queries, 2*depth)
	if err != nil {
		return nil, err
	}
	ids := map[int64]bool{}
	for _, list := range lists {
		for _, id := range list {
			ids[id] = true
		}
	}
	for _, list := range near {
		for _, c := range list {
			ids[c.id] = true
		}
	}
	byID := make(map[int64]Document, len(ids))
	if len(ids) > 0 {
		docs, err := s.index.Documents(ctx, person, slices.Collect(maps.Keys(ids)))
		if err != nil {
			return nil, err
		}
		for _, d := range docs {
			byID[d.ID] = d
		}
	}
	for i, list := range lists {
		lists[i] = slices.DeleteFunc(list, func(id int64) bool {
			d, ok := byID[id]
			return !ok || !f.Matches(d)
		})
	}
	for _, list := range near {
		var kept []int64
		for _, c := range list {
			d, ok := byID[c.id]
			switch {
			case !ok:
				// Deleted since: a document deleted is never written again.
				s.memory.drop(person, c.id)
			case f.Matches(d) && fingerprint(d.Text) == c.print && len(kept) < depth:
				kept = append(kept, c.id)
			}
		}
		lists = append(lists, kept)
	}
	return fuse(lists, byID, limit), nil
}

// near returns the vector list of each of queries, depth deep; none when the embedder is not
// ready, which leaves the documents to be found by their words alone.
func (s *searcher) near(ctx context.Context, person int64, f Filter, queries []string, depth int) ([][]candidate, error) {
	if !s.embedder.Ready() {
		return nil, nil
	}
	vectors, err := s.embedder.EmbedQueries(ctx, queries)
	if errors.Is(err, embedding.ErrNotReady) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("embed the queries: %w", err)
	}
	near, err := s.memory.scan(ctx, person, f, vectors, depth)
	if err != nil {
		return nil, fmt.Errorf("load the vectors: %w", err)
	}
	if err := s.rescore(ctx, person, vectors, near); err != nil {
		return nil, err
	}
	return near, nil
}

// rescore scores each candidate of lists, found for the query of the same index, by the cosine of
// the float32 vectors of the table in place of that of their int8 values, and orders each list
// again by it: the order of the candidates is that of their exact cosines, which the scan only
// comes close to. A candidate without a vector in the table, its document deleted or rewritten
// since, goes last, where the documents read again leave it out.
func (s *searcher) rescore(ctx context.Context, person int64, queries [][]float32, lists [][]candidate) error {
	ids := map[int64]bool{}
	for _, list := range lists {
		for _, c := range list {
			ids[c.id] = true
		}
	}
	if len(ids) == 0 {
		return nil
	}
	exact, err := s.vectors.Get(ctx, person, s.embedder.Model(), slices.Collect(maps.Keys(ids)))
	if err != nil {
		return fmt.Errorf("read the vectors: %w", err)
	}
	for i, list := range lists {
		for j, c := range list {
			v, ok := exact[c.id]
			if !ok || len(v) != len(queries[i]) {
				list[j].score = math.Inf(-1)
				continue
			}
			list[j].score = cosine(queries[i], v)
		}
		slices.SortFunc(list, func(a, b candidate) int {
			return cmp.Or(cmp.Compare(b.score, a.score), cmp.Compare(b.id, a.id))
		})
	}
	return nil
}

// cosine returns the cosine of a and b, of the same length, summed in float64; 0 when either is
// zero.
func cosine(a, b []float32) float64 {
	var ab, aa, bb float64
	for i, x := range a {
		y := float64(b[i])
		ab += float64(x) * y
		aa += float64(x) * float64(x)
		bb += y * y
	}
	if aa == 0 || bb == 0 {
		return 0
	}
	return ab / math.Sqrt(aa*bb)
}

// fuse returns the documents of lists by reciprocal rank fusion, the best limit first: each scores
// the sum, over the lists it is in, of 1 / (RRF + its rank), from 1. A tie goes to the newest.
func fuse(lists [][]int64, docs map[int64]Document, limit int) []Hit {
	scores := map[int64]float64{}
	for _, list := range lists {
		for rank, id := range list {
			scores[id] += 1 / float64(RRF+rank+1)
		}
	}
	hits := make([]Hit, 0, len(scores))
	for id, score := range scores {
		hits = append(hits, Hit{Document: docs[id], Score: score})
	}
	slices.SortFunc(hits, func(a, b Hit) int {
		return cmp.Or(cmp.Compare(b.Score, a.Score), b.CreatedAt.Compare(a.CreatedAt), cmp.Compare(b.ID, a.ID))
	})
	return hits[:min(limit, len(hits))]
}
