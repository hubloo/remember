package embeddingtest_test

import (
	"context"
	"errors"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
)

func TestFake(t *testing.T) {
	embeddingtest.Run(t, func(*testing.T) embedding.Embedder { return embeddingtest.NewFake("fake", 64) })
}

func TestPendingFake(t *testing.T) {
	f := embeddingtest.NewPending("fake", 8)
	assert.False(t, f.Ready())
	assert.Equal(t, embedding.State{}, f.State())
	_, err := f.EmbedDocuments(t.Context(), []string{"a text"})
	require.ErrorIs(t, err, embedding.ErrNotReady)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, f.Wait(ctx), context.Canceled)

	f.MakeReady()
	f.MakeReady()
	require.NoError(t, f.Wait(t.Context()))
	_, err = f.EmbedQueries(t.Context(), []string{"a text"})
	require.NoError(t, err)
}

func TestFailedFake(t *testing.T) {
	f := embeddingtest.NewPending("fake", 8)
	broken := errors.New("the model cannot load")
	f.Fail(broken)
	f.Fail(errors.New("another"))

	require.ErrorIs(t, f.Wait(t.Context()), broken)
	assert.False(t, f.Ready())
	assert.Equal(t, embedding.State{Err: broken}, f.State())
}

func TestFakeBringsTextsSharingWordsCloser(t *testing.T) {
	f := embeddingtest.NewFake("fake", 64)
	v, err := f.EmbedDocuments(t.Context(), []string{"the cache folder was missing", "the CACHE folder is missing again", "a cat sleeps on the sofa"})
	require.NoError(t, err)
	assert.Greater(t, embeddingtest.Cosine(v[0], v[1]), embeddingtest.Cosine(v[0], v[2]))
	assert.Equal(t, "fake", f.Model())
	assert.Equal(t, 64, f.Dimension())
}

func TestCosine(t *testing.T) {
	assert.InDelta(t, 1, embeddingtest.Cosine([]float32{1, 0}, []float32{2, 0}), 1e-6)
	assert.InDelta(t, 0, embeddingtest.Cosine([]float32{1, 0}, []float32{0, 3}), 1e-6)
	assert.Zero(t, embeddingtest.Cosine([]float32{0, 0}, []float32{1, 0}))
}
