package onnx

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"math"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/download/mocks"
	"github.com/hubloo/remember/internal/embedding"
	"github.com/hubloo/remember/internal/embedding/embeddingtest"
	"github.com/hubloo/remember/pkg/kit/config"
)

// testModel is a model of the tests, its files never fetched for real.
var testModel = model{
	name: "tiny", dimension: 8, maxTokens: 32, padID: 1, output: "sentence_embedding",
	graph:     download.Artifact{Path: "tiny/model.onnx"},
	weights:   download.Artifact{Path: "tiny/model.onnx_data"},
	tokenizer: download.Artifact{Path: "tiny/tokenizer.json"},
}

// runeEncoder gives each rune of a text its code point as id, framed by 0 and 2.
type runeEncoder struct{}

func (runeEncoder) encode(text string, maxTokens int) []int64 {
	ids := []int64{0}
	for _, r := range text {
		ids = append(ids, int64(r))
	}
	if len(ids) > maxTokens-1 {
		ids = ids[:maxTokens-1]
	}
	return append(ids, 2)
}

// meanSession is a session that does what the tiny model does: the mean of a pseudo-random row per
// token the mask keeps. It records each batch it runs.
type meanSession struct {
	dimension int
	mu        sync.Mutex
	batches   []batch
	closed    bool
	// fail is what run returns instead, when set.
	fail func(rows int) ([][]float32, error)
}

type batch struct {
	ids, mask    []int64
	rows, length int
}

func (s *meanSession) run(ids, mask []int64, rows, length int) ([][]float32, error) {
	s.mu.Lock()
	s.batches = append(s.batches, batch{ids: append([]int64(nil), ids...), mask: append([]int64(nil), mask...), rows: rows, length: length})
	fail := s.fail
	s.mu.Unlock()
	if fail != nil {
		return fail(rows)
	}
	vectors := make([][]float32, rows)
	for r := range vectors {
		v := make([]float32, s.dimension)
		count := 0
		for j := range length {
			if mask[r*length+j] == 0 {
				continue
			}
			count++
			for k := range v {
				v[k] += float32(math.Sin(float64(ids[r*length+j]%64*int64(s.dimension) + int64(k))))
			}
		}
		for k := range v {
			v[k] /= float32(count)
		}
		vectors[r] = v
	}
	return vectors, nil
}

func (s *meanSession) close() {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.closed = true
}

func (s *meanSession) isClosed() bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.closed
}

// harness builds the embedders of the tests: their downloads mocked, their model on a
// meanSession, their retries at once unless the test holds them.
type harness struct {
	downloads *mocks.Downloads
	session   *meanSession
	lc        *fxtest.Lifecycle
	logs      *syncBuffer
	factory   *factory
	opened    []files
	waits     []time.Duration
	mu        sync.Mutex
	// hold keeps a retry waiting until the test ends; retrying tells of each retry.
	hold     bool
	retrying chan struct{}
	// openErr fails each open while set.
	openErr error
}

type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p) //nolint:wrapcheck // a buffer of the test
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	h := &harness{
		downloads: mocks.NewDownloads(t), session: &meanSession{dimension: testModel.dimension}, logs: &syncBuffer{},
		retrying: make(chan struct{}, 16),
	}
	h.lc = fxtest.NewLifecycle(t)
	h.factory = &factory{
		lc: h.lc, downloads: h.downloads, log: zerolog.New(h.logs), platform: "darwin/arm64",
		open: func(paths files, threads int, m model) (encoder, session, error) {
			h.mu.Lock()
			defer h.mu.Unlock()
			if h.openErr != nil {
				return nil, nil, h.openErr
			}
			h.opened = append(h.opened, paths)
			assert.Equal(t, 2, threads)
			assert.Equal(t, testModel.name, m.name)
			return runeEncoder{}, h.session, nil
		},
		after: func(d time.Duration) <-chan time.Time {
			h.mu.Lock()
			defer h.mu.Unlock()
			h.waits = append(h.waits, d)
			c := make(chan time.Time, 1)
			if !h.hold {
				c <- time.Time{}
			}
			select {
			case h.retrying <- struct{}{}:
			default:
			}
			return c
		},
	}
	return h
}

// fetches makes the downloads give every file of the model and of the runtime its path.
func (h *harness) fetches() {
	place := func(_ context.Context, a download.Artifact) (string, error) { return "/downloads/" + a.Path, nil }
	h.downloads.EXPECT().Fetch(mock.Anything, mock.Anything).RunAndReturn(place).Maybe()
	h.downloads.EXPECT().Find(mock.Anything, mock.Anything).RunAndReturn(place).Maybe()
}

func (h *harness) embedder() *embedder {
	return h.factory.embedder("local", testModel, 2)
}

func ready(t *testing.T, e *embedder) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), embeddingtest.ReadyWithin)
	defer cancel()
	require.NoError(t, e.Wait(ctx))
}

func TestEmbedder(t *testing.T) {
	embeddingtest.Run(t, func(t *testing.T) embedding.Embedder {
		h := newHarness(t)
		h.fetches()
		e := h.embedder()
		h.lc.RequireStart()
		t.Cleanup(func() { h.lc.RequireStop() })
		return e
	})
}

func TestEmbedderGetsReadyInTheBackground(t *testing.T) {
	h := newHarness(t)
	h.fetches()
	e := h.embedder()
	assert.False(t, e.Ready())
	_, err := e.EmbedDocuments(t.Context(), []string{"a text"})
	require.ErrorIs(t, err, embedding.ErrNotReady)

	h.lc.RequireStart()
	ready(t, e)
	assert.True(t, e.Ready())
	assert.Equal(t, []files{{
		runtime:   "/downloads/onnxruntime/" + RuntimeVersion + "/darwin-arm64/libonnxruntime.dylib",
		graph:     "/downloads/tiny/model.onnx",
		tokenizer: "/downloads/tiny/tokenizer.json",
	}}, h.opened)
	assert.Contains(t, h.logs.String(), "the embedding model is ready")

	h.lc.RequireStop()
	assert.True(t, h.session.isClosed())
	assert.False(t, e.Ready())
	_, err = e.EmbedQueries(t.Context(), []string{"a text"})
	require.ErrorIs(t, err, embedding.ErrNotReady)
	require.ErrorIs(t, e.Wait(t.Context()), embedding.ErrNotReady, "a stopped embedder never gets ready again")
	assert.Contains(t, e.State().Err.Error(), "tiny is stopped")
}

func TestEmbedderBatchesTextsByLength(t *testing.T) {
	h := newHarness(t)
	h.fetches()
	e := h.embedder()
	h.lc.RequireStart()
	defer h.lc.RequireStop()
	ready(t, e)
	texts := make([]string, 40)
	for i := range texts {
		texts[i] = strings.Repeat("ab", (i*7)%13)
	}

	vectors, err := e.EmbedDocuments(t.Context(), texts)
	require.NoError(t, err)
	require.Len(t, h.session.batches, 3)
	longest := 0
	for _, b := range h.session.batches {
		assert.LessOrEqual(t, b.rows, batchSize)
		for r := range b.rows {
			kept := 0
			for j := range b.length {
				if b.mask[r*b.length+j] == 1 {
					kept++
				} else {
					assert.Equal(t, testModel.padID, b.ids[r*b.length+j])
				}
			}
			assert.GreaterOrEqual(t, kept, longest, "the texts come shortest first")
			longest = max(longest, kept)
		}
	}
	for i, text := range texts {
		alone, err := e.EmbedDocuments(t.Context(), []string{text})
		require.NoError(t, err)
		assert.InDelta(t, 1, embeddingtest.Cosine(alone[0], vectors[i]), 1e-6, "text %d", i)
	}
}

func TestEmbedderTriesAgainAfterAFailure(t *testing.T) {
	h := newHarness(t)
	offline := errors.New("the network is down")
	h.downloads.EXPECT().Fetch(mock.Anything, mock.Anything).Return("", offline).Times(8)
	h.fetches()
	e := h.embedder()
	h.lc.RequireStart()
	defer h.lc.RequireStop()

	ready(t, e)
	h.mu.Lock()
	defer h.mu.Unlock()
	assert.Equal(t, []time.Duration{
		time.Minute, 2 * time.Minute, 4 * time.Minute, 8 * time.Minute, 16 * time.Minute, 32 * time.Minute, time.Hour, time.Hour,
	}, h.waits)
	assert.Contains(t, h.logs.String(), "the network is down")
	assert.Contains(t, h.logs.String(), "the search uses words alone")
	assert.Equal(t, embedding.State{Ready: true}, e.State())
}

func TestEmbedderWaitsLongerForASourceThatGaveAnotherFile(t *testing.T) {
	for name, err := range map[string]error{
		"a checksum":    fmt.Errorf("fetch tiny/model.onnx: %w", download.ErrChecksum),
		"a larger file": fmt.Errorf("fetch tiny/model.onnx: %w", download.ErrTooLarge),
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.hold = true
			h.downloads.EXPECT().Fetch(mock.Anything, mock.Anything).Return("", err).Once()
			e := h.embedder()
			h.lc.RequireStart()
			defer h.lc.RequireStop()

			<-h.retrying
			h.mu.Lock()
			assert.Equal(t, []time.Duration{mismatchRetry}, h.waits)
			h.mu.Unlock()
			state := e.State()
			assert.False(t, state.Ready)
			require.ErrorIs(t, state.Err, err)
			assert.WithinDuration(t, time.Now().Add(mismatchRetry), state.Retry, time.Minute)
		})
	}
}

func TestEmbedderRefusesARuntimeChangedBeforeItLoads(t *testing.T) {
	h := newHarness(t)
	h.hold = true
	h.downloads.EXPECT().Fetch(mock.Anything, mock.Anything).RunAndReturn(func(_ context.Context, a download.Artifact) (string, error) {
		return "/downloads/" + a.Path, nil
	})
	changed := fmt.Errorf("find the runtime: %w", download.ErrChecksum)
	h.downloads.EXPECT().Find(mock.Anything, mock.Anything).Return("", changed).Once()
	e := h.embedder()
	h.lc.RequireStart()
	defer h.lc.RequireStop()

	<-h.retrying
	h.mu.Lock()
	assert.Empty(t, h.opened, "a runtime that changed is never loaded")
	h.mu.Unlock()
	require.ErrorIs(t, e.State().Err, download.ErrChecksum)
}

func TestEmbedderTriesAgainWhenTheModelDoesNotOpen(t *testing.T) {
	h := newHarness(t)
	h.fetches()
	h.openErr = errors.New("a model of another kind")
	h.hold = true
	e := h.embedder()
	h.lc.RequireStart()

	<-h.retrying
	assert.False(t, e.Ready())
	assert.Contains(t, h.logs.String(), "a model of another kind")
	state := e.State()
	require.ErrorContains(t, state.Err, "a model of another kind")
	assert.WithinDuration(t, time.Now().Add(firstRetry), state.Retry, time.Minute)
	h.lc.RequireStop()
}

func TestEmbedderStopsWhilePreparing(t *testing.T) {
	h := newHarness(t)
	fetching := make(chan struct{})
	h.downloads.EXPECT().Fetch(mock.Anything, mock.Anything).RunAndReturn(func(ctx context.Context, _ download.Artifact) (string, error) {
		close(fetching)
		<-ctx.Done()
		return "", ctx.Err()
	}).Once()
	e := h.embedder()
	h.lc.RequireStart()
	<-fetching

	h.lc.RequireStop()
	assert.False(t, e.Ready())
	require.ErrorIs(t, e.Wait(t.Context()), embedding.ErrNotReady)
}

func TestEmbedderSaysWhenItCannotStopInTime(t *testing.T) {
	h := newHarness(t)
	fetching, release := make(chan struct{}), make(chan struct{})
	h.downloads.EXPECT().Fetch(mock.Anything, mock.Anything).RunAndReturn(func(context.Context, download.Artifact) (string, error) {
		close(fetching)
		<-release
		return "/downloads/runtime", nil
	}).Once()
	h.fetches()
	e := h.embedder()
	h.lc.RequireStart()
	<-fetching

	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	require.ErrorIs(t, e.close(ctx), context.Canceled)
	close(release)
	<-e.done
	assert.True(t, h.session.isClosed(), "a load that ends after the stop releases its model")
	assert.False(t, e.Ready())
}

func TestEmbedderOnAPlatformWithoutRuntime(t *testing.T) {
	h := newHarness(t)
	h.factory.platform = "plan9/mips"
	e := h.embedder()
	h.lc.RequireStart()
	defer h.lc.RequireStop()

	err := e.Wait(t.Context())
	require.ErrorIs(t, err, ErrUnsupportedPlatform)
	assert.Contains(t, err.Error(), "pinned for darwin/arm64, not plan9/mips")
	require.ErrorIs(t, e.State().Err, ErrUnsupportedPlatform)
	assert.Zero(t, e.State().Retry)
	assert.False(t, e.Ready())
	_, err = e.EmbedDocuments(t.Context(), []string{"a text"})
	require.ErrorIs(t, err, embedding.ErrNotReady)
	assert.Contains(t, h.logs.String(), "the embedding model cannot run here")
}

func TestEmbedderFailsWhenTheModelFails(t *testing.T) {
	for name, fail := range map[string]func(rows int) ([][]float32, error){
		"an error":          func(int) ([][]float32, error) { return nil, errors.New("out of memory") },
		"too few vectors":   func(rows int) ([][]float32, error) { return make([][]float32, rows-1), nil },
		"a wrong dimension": func(rows int) ([][]float32, error) { return [][]float32{make([]float32, 3)}, nil },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			h.fetches()
			e := h.embedder()
			h.lc.RequireStart()
			defer h.lc.RequireStop()
			ready(t, e)
			h.session.fail = fail

			_, err := e.EmbedDocuments(t.Context(), []string{"a text"})
			require.Error(t, err)
			assert.Contains(t, err.Error(), "embed with tiny")
		})
	}
}

func TestEmbedderStopsBetweenBatches(t *testing.T) {
	h := newHarness(t)
	h.fetches()
	e := h.embedder()
	h.lc.RequireStart()
	defer h.lc.RequireStop()
	ready(t, e)
	ctx, cancel := context.WithCancel(t.Context())
	h.session.fail = func(rows int) ([][]float32, error) {
		cancel()
		vectors := make([][]float32, rows)
		for r := range vectors {
			vectors[r] = make([]float32, testModel.dimension)
		}
		return vectors, nil
	}
	_, err := e.EmbedDocuments(ctx, make([]string, 2*batchSize))
	require.ErrorIs(t, err, context.Canceled)
	assert.Len(t, h.session.batches, 1)
}

func TestNormalize(t *testing.T) {
	assert.Equal(t, []float32{0.6, 0.8}, normalize([]float32{3, 4}))
	assert.Equal(t, []float32{0, 0}, normalize([]float32{0, 0}))
}

// provider returns the provider local of type onnx, its settings written as yaml.
func provider(t *testing.T, settings string) embedding.Provider {
	t.Helper()
	f, err := config.Parse[map[string]config.Typed]([]byte("local: {type: onnx, " + settings + "}"))
	require.NoError(t, err)
	return embedding.Provider{Name: "local", Type: f["local"].Type, Settings: f["local"].Settings}
}

func TestFactory(t *testing.T) {
	h := newHarness(t)
	f := h.factory
	assert.Equal(t, "onnx", f.Type())

	e, err := f.New(embedding.Provider{Name: "local", Type: Type}, "bge-m3")
	require.NoError(t, err)
	assert.Equal(t, "bge-m3", e.Model())
	assert.Equal(t, 1024, e.Dimension())
	assert.Equal(t, DefaultThreads(), e.(*embedder).threads) //nolint:forcetypeassert // the embedder of this package

	e, err = f.New(provider(t, "threads: 3"), "bge-m3")
	require.NoError(t, err)
	assert.Equal(t, 3, e.(*embedder).threads) //nolint:forcetypeassert // the embedder of this package

	_, err = f.New(embedding.Provider{Name: "local"}, "bge-small")
	require.ErrorIs(t, err, embedding.ErrUnknownModel)
	assert.Contains(t, err.Error(), "onnx runs bge-m3")

	_, err = f.New(provider(t, "threads: -1"), "bge-m3")
	require.ErrorContains(t, err, "the provider local asks for -1 threads")

	_, err = f.New(provider(t, "speed: 3"), "bge-m3")
	require.ErrorIs(t, err, config.ErrInvalidFile)
	assert.Contains(t, err.Error(), "speed")

	assert.GreaterOrEqual(t, DefaultThreads(), 1)
	assert.LessOrEqual(t, DefaultThreads(), 4)
}

func TestModule(t *testing.T) {
	downloads := mocks.NewDownloads(t)
	downloads.EXPECT().Fetch(mock.Anything, mock.Anything).Return("", errors.New("offline")).Maybe()
	var registry embedding.Registry
	app := fxtest.New(t,
		fx.Supply(fx.Annotate(downloads, fx.As(new(download.Downloads))), zerolog.Nop()),
		embedding.Module,
		Module,
		fx.Populate(&registry),
	)
	assert.Equal(t, []string{"onnx"}, registry.Types())
	app.RequireStart().RequireStop()
}

// TestEmbedderOnTheTinyModel runs the contract suite on ONNX Runtime: the tiny model, the tokenizer
// of the tests, the runtime of the downloads folder of the tests.
func TestEmbedderOnTheTinyModel(t *testing.T) {
	library := runtimeLibrary(t)
	tokenizer := writeTinyTokenizer(t)
	graph, err := filepath.Abs(tinyGraph)
	require.NoError(t, err)
	paths := map[string]string{
		runtimes[runtime.GOOS+"/"+runtime.GOARCH].Path: library,
		testModel.graph.Path:                           graph,
		testModel.weights.Path:                         graph,
		testModel.tokenizer.Path:                       tokenizer,
	}
	embeddingtest.Run(t, func(t *testing.T) embedding.Embedder {
		downloads := mocks.NewDownloads(t)
		place := func(_ context.Context, a download.Artifact) (string, error) { return paths[a.Path], nil }
		downloads.EXPECT().Fetch(mock.Anything, mock.Anything).RunAndReturn(place)
		downloads.EXPECT().Find(mock.Anything, mock.Anything).RunAndReturn(place)
		lc := fxtest.NewLifecycle(t)
		f := &factory{
			lc: lc, downloads: downloads, log: zerolog.Nop(),
			platform: runtime.GOOS + "/" + runtime.GOARCH, open: open, after: time.After,
		}
		e := f.embedder("local", testModel, 2)
		lc.RequireStart()
		t.Cleanup(func() { lc.RequireStop() })
		return e
	})
}
