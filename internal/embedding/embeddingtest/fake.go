package embeddingtest

import (
	"context"
	"fmt"
	"hash/fnv"
	"math"
	"strings"
	"sync"
	"unicode"

	"github.com/hubloo/remember/internal/embedding"
)

// Fake is an Embedder for the tests of the other domains. It embeds a text into the counts of its
// words, lowercased and hashed into its dimension, so that texts sharing words get close vectors:
// a search finds what it should without a model. It is ready at once, unless made by NewPending.
type Fake struct {
	model     string
	dimension int

	mu    sync.Mutex
	ready chan struct{}
	// failed is the error that keeps it from being ready, set by Fail.
	failed error
	// gone is closed by Fail.
	gone chan struct{}
}

var _ embedding.Embedder = (*Fake)(nil)

// NewFake returns a Fake of model, ready, whose vectors have dimension values.
func NewFake(model string, dimension int) *Fake {
	f := NewPending(model, dimension)
	f.MakeReady()
	return f
}

// NewPending returns a Fake of model that is not ready until MakeReady.
func NewPending(model string, dimension int) *Fake {
	return &Fake{model: model, dimension: dimension, ready: make(chan struct{}), gone: make(chan struct{})}
}

// MakeReady makes f ready, as when its model is loaded.
func (f *Fake) MakeReady() {
	f.mu.Lock()
	defer f.mu.Unlock()
	select {
	case <-f.ready:
	default:
		close(f.ready)
	}
}

// Fail makes f fail to ever be ready, with err.
func (f *Fake) Fail(err error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.failed == nil {
		f.failed = err
		close(f.gone)
	}
}

// Model returns the name f was made with.
func (f *Fake) Model() string { return f.model }

// Dimension returns the length of the vectors of f.
func (f *Fake) Dimension() int { return f.dimension }

// Ready tells whether MakeReady was called.
func (f *Fake) Ready() bool {
	select {
	case <-f.ready:
		return true
	default:
		return false
	}
}

// State tells whether f is ready, and the error Fail gave it.
func (f *Fake) State() embedding.State {
	f.mu.Lock()
	defer f.mu.Unlock()
	return embedding.State{Ready: f.Ready(), Err: f.failed}
}

// Wait returns once f is ready, failed, or ctx ends.
func (f *Fake) Wait(ctx context.Context) error {
	select {
	case <-f.ready:
		return nil
	case <-f.gone:
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.failed
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck // the error of the context, as it is
	}
}

// EmbedQueries embeds texts as EmbedDocuments does.
func (f *Fake) EmbedQueries(ctx context.Context, texts []string) ([][]float32, error) {
	return f.embed(ctx, texts)
}

// EmbedDocuments embeds each text into the hashed counts of its words, L2-normalized.
func (f *Fake) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	return f.embed(ctx, texts)
}

func (f *Fake) embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the error of the context, as it is
	}
	if !f.Ready() {
		return nil, fmt.Errorf("%w: the fake %s", embedding.ErrNotReady, f.model)
	}
	vectors := make([][]float32, len(texts))
	for i, text := range texts {
		vectors[i] = f.vector(text)
	}
	return vectors, nil
}

func (f *Fake) vector(text string) []float32 {
	v := make([]float32, f.dimension)
	words := strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
	for _, word := range words {
		h := fnv.New64a()
		_, _ = h.Write([]byte(word))
		sum := h.Sum64()
		v[sum%uint64(len(v))]++ //nolint:gosec // a dimension is positive
	}
	var norm float64
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm == 0 {
		v[0] = 1
		return v
	}
	scale := float32(1 / math.Sqrt(norm))
	for i := range v {
		v[i] *= scale
	}
	return v
}
