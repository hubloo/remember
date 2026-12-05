// Package embeddingtest is the contract suite of embedding.Embedder, which every implementation
// runs, and Fake, an Embedder for the tests of the other domains.
package embeddingtest

import (
	"context"
	"math"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/embedding"
)

// ReadyWithin bounds the wait of the suite for an embedder to be ready: far more than a test model
// takes to load, so that only one that never gets ready reaches it.
const ReadyWithin = time.Minute

// texts are what the suite embeds: varied scripts and lengths, an empty text among them.
var texts = []string{
	"The server downloads the model in the background.",
	"Le serveur télécharge le modèle en arrière-plan !",
	"サーバーはバックグラウンドでモデルをダウンロードします。",
	"func (e *embedder) Ready() bool { return e.ready.Load() }",
	"",
	"Deploy done 🚀",
	strings.Repeat("A long journal entry about a long session of work. ", 300),
	"tabs\tand\nnewlines\r\n",
}

// Run runs the contract suite against the embedders newEmbedder returns, each new to its test;
// the suite waits for each to be ready.
func Run(t *testing.T, newEmbedder func(t *testing.T) embedding.Embedder) {
	t.Helper()
	ready := func(t *testing.T) embedding.Embedder {
		t.Helper()
		e := newEmbedder(t)
		ctx, cancel := context.WithTimeout(t.Context(), ReadyWithin)
		defer cancel()
		require.NoError(t, e.Wait(ctx))
		require.True(t, e.Ready())
		return e
	}

	t.Run("names its model and its dimension", func(t *testing.T) {
		e := newEmbedder(t)
		assert.NotEmpty(t, e.Model())
		assert.Positive(t, e.Dimension())
	})

	t.Run("says it is ready in its state", func(t *testing.T) {
		state := ready(t).State()
		assert.True(t, state.Ready)
		require.NoError(t, state.Err)
		assert.Zero(t, state.Retry)
	})

	t.Run("embeds texts into unit vectors of its dimension", func(t *testing.T) {
		e := ready(t)
		for name, embed := range embeds(e) {
			vectors, err := embed(t.Context(), texts)
			require.NoError(t, err, name)
			require.Len(t, vectors, len(texts), name)
			for i, v := range vectors {
				require.Len(t, v, e.Dimension(), "%s of text %d", name, i)
				norm := 0.0
				for _, x := range v {
					require.False(t, math.IsNaN(float64(x)) || math.IsInf(float64(x), 0), "%s of text %d", name, i)
					norm += float64(x) * float64(x)
				}
				assert.InDelta(t, 1, math.Sqrt(norm), 1e-3, "%s of text %d", name, i)
			}
		}
	})

	t.Run("returns no vector for no text", func(t *testing.T) {
		e := ready(t)
		for name, embed := range embeds(e) {
			vectors, err := embed(t.Context(), nil)
			require.NoError(t, err, name)
			assert.Empty(t, vectors, name)
		}
	})

	t.Run("embeds a text the same alone, in a batch and again", func(t *testing.T) {
		e := ready(t)
		batch, err := e.EmbedDocuments(t.Context(), texts)
		require.NoError(t, err)
		for i, text := range texts {
			alone, err := e.EmbedDocuments(t.Context(), []string{text})
			require.NoError(t, err)
			assert.InDelta(t, 1, Cosine(alone[0], batch[i]), 1e-4, "text %d", i)
		}
		again, err := e.EmbedDocuments(t.Context(), texts)
		require.NoError(t, err)
		for i := range texts {
			assert.InDelta(t, 1, Cosine(again[i], batch[i]), 1e-5, "text %d", i)
		}
	})

	t.Run("keeps the order of the texts", func(t *testing.T) {
		e := ready(t)
		forward, err := e.EmbedQueries(t.Context(), texts)
		require.NoError(t, err)
		reversed := make([]string, len(texts))
		for i, text := range texts {
			reversed[len(texts)-1-i] = text
		}
		backward, err := e.EmbedQueries(t.Context(), reversed)
		require.NoError(t, err)
		for i := range texts {
			assert.InDelta(t, 1, Cosine(forward[i], backward[len(texts)-1-i]), 1e-4, "text %d", i)
		}
	})

	t.Run("gives different texts different vectors", func(t *testing.T) {
		e := ready(t)
		vectors, err := e.EmbedDocuments(t.Context(), []string{"a cat sleeps on the sofa", "quarterly tax filing deadline"})
		require.NoError(t, err)
		assert.Less(t, Cosine(vectors[0], vectors[1]), float32(0.999))
	})

	t.Run("embeds many texts", func(t *testing.T) {
		e := ready(t)
		many := make([]string, 0, 50)
		for i := range 50 {
			many = append(many, texts[i%len(texts)]+strings.Repeat(" more", i))
		}
		vectors, err := e.EmbedDocuments(t.Context(), many)
		require.NoError(t, err)
		require.Len(t, vectors, len(many))
		for _, i := range []int{0, 17, 49} {
			alone, err := e.EmbedDocuments(t.Context(), many[i:i+1])
			require.NoError(t, err)
			assert.InDelta(t, 1, Cosine(alone[0], vectors[i]), 1e-4, "text %d", i)
		}
	})

	t.Run("embeds for callers at the same time", func(t *testing.T) {
		e := ready(t)
		want, err := e.EmbedDocuments(t.Context(), texts)
		require.NoError(t, err)
		got := make([][][]float32, 4)
		errs := make([]error, 4)
		var wg sync.WaitGroup
		for i := range got {
			wg.Go(func() { got[i], errs[i] = e.EmbedDocuments(t.Context(), texts) })
		}
		wg.Wait()
		for i := range got {
			require.NoError(t, errs[i])
			for j := range texts {
				assert.InDelta(t, 1, Cosine(want[j], got[i][j]), 1e-4)
			}
		}
	})

	t.Run("stops when its context ends", func(t *testing.T) {
		e := ready(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()
		for name, embed := range embeds(e) {
			_, err := embed(ctx, texts)
			require.ErrorIs(t, err, context.Canceled, name)
		}
	})
}

// embeds names the two ways an embedder embeds.
func embeds(e embedding.Embedder) map[string]func(context.Context, []string) ([][]float32, error) {
	return map[string]func(context.Context, []string) ([][]float32, error){
		"queries":   e.EmbedQueries,
		"documents": e.EmbedDocuments,
	}
}

// Cosine returns the cosine of two vectors of one length.
func Cosine(a, b []float32) float32 {
	var dot, na, nb float64
	for i := range a {
		dot += float64(a[i]) * float64(b[i])
		na += float64(a[i]) * float64(a[i])
		nb += float64(b[i]) * float64(b[i])
	}
	if na == 0 || nb == 0 {
		return 0
	}
	return float32(dot / math.Sqrt(na*nb))
}
