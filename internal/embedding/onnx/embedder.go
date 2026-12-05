package onnx

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"math"
	"slices"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/download"
	"github.com/hubloo/remember/internal/embedding"
)

// batchSize is how many texts one run of the model embeds: texts of close lengths, sorted, so
// that a batch pads little.
const batchSize = 16

// The wait before another attempt to get the model ready after one failed, doubling up to its
// bound: a server started offline gets its model once the network is back.
const (
	firstRetry = time.Minute
	lastRetry  = time.Hour
)

// mismatchRetry is the wait after a source gave a file other than the one pinned: that is not
// fixed in minutes, and each attempt downloads up to the whole of it again.
const mismatchRetry = 6 * time.Hour

// encoder turns a text into token ids, its special tokens among them, maxTokens at most.
//
// The tests give the embedder a fake of their own.
//
//mockery:generate: false
type encoder interface {
	encode(text string, maxTokens int) []int64
}

// files are the paths of what an embedder runs on, in the downloads folder.
type files struct {
	runtime, graph, tokenizer string
}

// opener opens what an embedder runs on: its tokenizer, and the session of its graph on the
// runtime, run on threads threads.
type opener func(paths files, threads int, m model) (encoder, session, error)

// open is the opener of the server: the tokenizer of tokenizer.json, the graph on ONNX Runtime of
// the version pinned.
func open(paths files, threads int, m model) (encoder, session, error) {
	tok, err := loadTokenizer(paths.tokenizer)
	if err != nil {
		return nil, nil, err
	}
	s, err := openSession(paths.runtime, RuntimeVersion, paths.graph, threads, m.output)
	if err != nil {
		return nil, nil, err
	}
	return tok, s, nil
}

// embedder is an Embedder of a model run on ONNX Runtime, ready once its files are downloaded
// and loaded, which it does in the background from the start of the server; it keeps them loaded
// until the server stops.
type embedder struct {
	model     model
	runtime   download.Artifact
	threads   int
	downloads download.Downloads
	log       zerolog.Logger
	open      opener
	after     func(time.Duration) <-chan time.Time

	// ready is closed once the model is loaded; failed once it never will be, for unsupported;
	// stopped once the server stops the embedder.
	ready, failed, stopped chan struct{}
	// unsupported is why the model never will be: a platform without a runtime pinned.
	unsupported error
	// stop ends the preparation, which closes done when it returns.
	stop context.CancelFunc
	done chan struct{}

	// state guards the last failure of the preparation and the time of its next attempt.
	state     sync.Mutex
	lastErr   error
	nextRetry time.Time

	// mu guards the session, and runs one batch at a time: each batch takes every thread of the
	// session, and its memory.
	mu      sync.Mutex
	encoder encoder
	session session
	closed  atomic.Bool
}

var _ embedding.Embedder = (*embedder)(nil)

func (e *embedder) Model() string  { return e.model.name }
func (e *embedder) Dimension() int { return e.model.dimension }

func (e *embedder) Ready() bool {
	select {
	case <-e.ready:
		return !e.closed.Load()
	default:
		return false
	}
}

func (e *embedder) Wait(ctx context.Context) error {
	select {
	case <-e.stopped:
		return e.errStopped()
	case <-e.ready:
		if e.closed.Load() {
			return e.errStopped()
		}
		return nil
	case <-e.failed:
		return e.unsupported
	case <-ctx.Done():
		return ctx.Err() //nolint:wrapcheck // the error of the context, as it is
	}
}

func (e *embedder) errStopped() error {
	return fmt.Errorf("%w: %s is stopped", embedding.ErrNotReady, e.model.name)
}

func (e *embedder) State() embedding.State {
	switch {
	case e.closed.Load():
		return embedding.State{Err: e.errStopped()}
	case e.Ready():
		return embedding.State{Ready: true}
	case e.unsupported != nil:
		return embedding.State{Err: e.unsupported}
	}
	e.state.Lock()
	defer e.state.Unlock()
	return embedding.State{Err: e.lastErr, Retry: e.nextRetry}
}

// EmbedQueries embeds texts as documents: bge-m3 gives a search no instruction of its own.
func (e *embedder) EmbedQueries(ctx context.Context, texts []string) ([][]float32, error) {
	return e.embed(ctx, texts)
}

func (e *embedder) EmbedDocuments(ctx context.Context, texts []string) ([][]float32, error) {
	return e.embed(ctx, texts)
}

// start prepares the model in the background: it never delays the start of the server.
func (e *embedder) start(context.Context) error {
	if e.unsupported != nil {
		e.log.Error().Err(e.unsupported).Str("model", e.model.name).Msg("the embedding model cannot run here: the search uses words alone")
		close(e.failed)
		return nil //nolint:nilerr // the server runs without its embedder: Wait gives the error
	}
	ctx, stop := context.WithCancel(context.Background())
	e.stop = stop
	e.done = make(chan struct{})
	go e.prepare(ctx)
	return nil
}

// close ends the preparation and releases the model, once no batch runs. A preparation that
// outlives ctx releases what it loads itself.
func (e *embedder) close(ctx context.Context) error {
	if !e.closed.Swap(true) {
		close(e.stopped)
	}
	var err error
	if e.stop != nil {
		e.stop()
		select {
		case <-e.done:
		case <-ctx.Done():
			err = fmt.Errorf("stop preparing %s: %w", e.model.name, ctx.Err())
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session != nil {
		e.session.close()
		e.session = nil
	}
	return err
}

// prepare gets the model ready, trying again after each failure, until it is or ctx ends.
func (e *embedder) prepare(ctx context.Context) {
	defer close(e.done)
	wait := firstRetry
	for {
		err := e.load(ctx)
		if err == nil || ctx.Err() != nil {
			return
		}
		next := wait
		if errors.Is(err, download.ErrChecksum) || errors.Is(err, download.ErrTooLarge) {
			next = mismatchRetry
		}
		e.state.Lock()
		e.lastErr, e.nextRetry = err, time.Now().Add(next)
		e.state.Unlock()
		e.log.Error().Err(err).Str("model", e.model.name).Dur("retry_in", next).Msg("the embedding model is not ready: the search uses words alone")
		select {
		case <-ctx.Done():
			return
		case <-e.after(next):
		}
		wait = min(2*wait, lastRetry)
	}
}

// load downloads what the model needs, then opens it.
func (e *embedder) load(ctx context.Context) error {
	e.log.Info().Str("model", e.model.name).Int("threads", e.threads).Msg("preparing the embedding model")
	var paths files
	var err error
	if paths.runtime, err = e.downloads.Fetch(ctx, e.runtime); err != nil {
		return err //nolint:wrapcheck // the error of Fetch names the artifact
	}
	for _, a := range e.model.files() {
		path, err := e.downloads.Fetch(ctx, a)
		if err != nil {
			return err //nolint:wrapcheck // the error of Fetch names the artifact
		}
		switch a.Path {
		case e.model.graph.Path:
			paths.graph = path
		case e.model.tokenizer.Path:
			paths.tokenizer = path
		}
	}
	// The runtime is checked again right before it is loaded, since loading it runs its code and
	// it is never unloaded: the files of the model took minutes after it.
	if paths.runtime, err = e.downloads.Find(ctx, e.runtime); err != nil {
		return err //nolint:wrapcheck // the error of Find names the artifact
	}
	enc, s, err := e.open(paths, e.threads, e.model)
	if err != nil {
		return err
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.closed.Load() {
		s.close()
		return errors.New("stopped")
	}
	e.encoder, e.session = enc, s
	e.state.Lock()
	e.lastErr, e.nextRetry = nil, time.Time{}
	e.state.Unlock()
	e.log.Info().Str("model", e.model.name).Msg("the embedding model is ready")
	close(e.ready)
	return nil
}

// embed tokenizes texts, sorts them by length, runs them batch by batch, and gives each its
// vector, L2-normalized, in the order of texts.
func (e *embedder) embed(ctx context.Context, texts []string) ([][]float32, error) {
	if err := ctx.Err(); err != nil {
		return nil, err //nolint:wrapcheck // the error of the context, as it is
	}
	if !e.Ready() {
		return nil, fmt.Errorf("%w: %s is not loaded", embedding.ErrNotReady, e.model.name)
	}
	vectors := make([][]float32, len(texts))
	if len(texts) == 0 {
		return vectors, nil
	}
	ids := make([][]int64, len(texts))
	for i, text := range texts {
		ids[i] = e.encoder.encode(text, e.model.maxTokens)
	}
	order := make([]int, len(texts))
	for i := range order {
		order[i] = i
	}
	slices.SortStableFunc(order, func(a, b int) int { return cmp.Compare(len(ids[a]), len(ids[b])) })
	for start := 0; start < len(order); start += batchSize {
		if err := ctx.Err(); err != nil {
			return nil, err //nolint:wrapcheck // the error of the context, as it is
		}
		batch := order[start:min(start+batchSize, len(order))]
		out, err := e.run(ids, batch)
		if err != nil {
			return nil, err
		}
		for r, i := range batch {
			vectors[i] = normalize(out[r])
		}
	}
	return vectors, nil
}

// run runs one batch of the texts of ids, padded to the longest, sorted last.
func (e *embedder) run(ids [][]int64, batch []int) ([][]float32, error) {
	length := len(ids[batch[len(batch)-1]])
	flat := make([]int64, len(batch)*length)
	mask := make([]int64, len(batch)*length)
	for r, i := range batch {
		row := flat[r*length : (r+1)*length]
		copy(row, ids[i])
		for j := len(ids[i]); j < length; j++ {
			row[j] = e.model.padID
		}
		for j := range ids[i] {
			mask[r*length+j] = 1
		}
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if e.session == nil {
		return nil, fmt.Errorf("%w: %s is closed", embedding.ErrNotReady, e.model.name)
	}
	out, err := e.session.run(flat, mask, len(batch), length)
	if err != nil {
		return nil, fmt.Errorf("embed with %s: %w", e.model.name, err)
	}
	if len(out) != len(batch) {
		return nil, fmt.Errorf("embed with %s: %d vectors for %d texts", e.model.name, len(out), len(batch))
	}
	for _, v := range out {
		if len(v) != e.model.dimension {
			return nil, fmt.Errorf("embed with %s: a vector of %d values, not %d", e.model.name, len(v), e.model.dimension)
		}
	}
	return out, nil
}

// normalize returns v divided by its L2 norm, so that the dot product of two vectors is their
// cosine; a vector of zeros stays one.
func normalize(v []float32) []float32 {
	var sum float64
	for _, x := range v {
		sum += float64(x) * float64(x)
	}
	out := make([]float32, len(v))
	if sum == 0 {
		return out
	}
	scale := 1 / math.Sqrt(sum)
	for i, x := range v {
		out[i] = float32(float64(x) * scale)
	}
	return out
}
