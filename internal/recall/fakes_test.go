package recall_test

import (
	"bytes"
	"context"
	"encoding/json"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/recall"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// bound is how long a test waits for a signal of the work it waits for: far beyond what a busy
// machine takes.
const bound = time.Minute

// person is the person of the tests; another is someone else.
const (
	person  int64 = 7
	another int64 = 8
)

// at is when the messages of the tests are sent.
var at = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

// here is the project of the sessions of the tests.
var here = project.Project{Key: "github.com/hubloo/remember", Organization: "github.com/hubloo", Name: "remember"}

// hits are what the search finds for the message of the tests, the best first, each with the text
// its kind gives its document.
var hits = []search.Hit{
	{Document: search.Document{
		ID: 91002, Kind: store.KindJournalEntry, CreatedAt: time.Date(2026, 12, 3, 17, 4, 0, 0, time.UTC),
		Text: "Commitlint scopes are discovered from the folders; a merge commit failed the check.\n" +
			"A scope written by hand drifts from the folders.\ncommitlint.config.mjs",
		FirstLine: "Commitlint scopes are discovered from the folders; a merge commit failed the check.",
	}, Score: 0.032},
	{Document: search.Document{
		ID: 1204, Kind: store.KindFact, CreatedAt: time.Date(2026, 11, 20, 8, 0, 0, 0, time.UTC),
		Text:      "Prefers small commits with a clear why.\nReviews read them one concern at a time.",
		FirstLine: "Prefers small commits with a clear why.",
	}, Score: 0.031},
	{Document: search.Document{
		ID: 90211, Kind: store.KindThread, CreatedAt: time.Date(2026, 12, 4, 23, 30, 0, 0, time.UTC),
		Text: "Pairing a second machine: the join step fails behind the VPN.\n" +
			"The proxy ends the handshake before the server answers.",
		FirstLine: "Pairing a second machine: the join step fails behind the VPN.",
	}, Score: 0.016},
}

// turn returns the message of a turn of the session s1 of the project here.
func turn(n int, text string) recall.Message {
	return recall.Message{
		Session:      records.SessionKey{Agent: "claude-code", ID: "s1"},
		Turn:         n,
		Project:      here,
		Text:         text,
		Previous:     "The recap is built; shall I commit it?",
		SessionSoFar: []string{"build the recap", "add its budget"},
	}
}

// clock is the time of a test, which moves when the test says.
type clock struct {
	mu  sync.Mutex
	now time.Time
}

func (c *clock) Now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	return c.now
}

func (c *clock) Advance(d time.Duration) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.now = c.now.Add(d)
}

// fakeModel answers each request with its answer, and keeps the requests it got and the priority
// of each.
type fakeModel struct {
	answer func(ctx context.Context, req model.Request) (model.Response, error)

	mu         sync.Mutex
	requests   []model.Request
	priorities []jobs.Priority
}

func (f *fakeModel) Complete(ctx context.Context, req model.Request) (model.Response, error) {
	f.mu.Lock()
	f.requests = append(f.requests, req)
	f.priorities = append(f.priorities, jobs.PriorityOf(ctx))
	f.mu.Unlock()
	return f.answer(ctx, req)
}

// Priorities returns the priority of each request the model got.
func (f *fakeModel) Priorities() []jobs.Priority {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]jobs.Priority{}, f.priorities...)
}

// Requests returns the requests the model got.
func (f *fakeModel) Requests() []model.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]model.Request{}, f.requests...)
}

// answering returns a model that answers text to every request.
func answering(text string) *fakeModel {
	return &fakeModel{answer: func(context.Context, model.Request) (model.Response, error) {
		return model.Response{Text: text}, nil
	}}
}

// failing returns a model that fails every request with err.
func failing(err error) *fakeModel {
	return &fakeModel{answer: func(context.Context, model.Request) (model.Response, error) {
		return model.Response{}, err
	}}
}

// gate holds the requests of a model until the test opens it, or their context ends.
type gate struct {
	// entered receives each request as the model gets it.
	entered chan struct{}
	// open lets every request through once closed.
	open chan struct{}
	// ended receives the error of the context of each request that ended before the gate opened.
	ended chan error
}

func newGate() *gate {
	return &gate{entered: make(chan struct{}, 200), open: make(chan struct{}), ended: make(chan error, 200)}
}

// model returns a model that answers text to each request the gate lets through.
func (g *gate) model(text string) *fakeModel {
	return &fakeModel{answer: func(ctx context.Context, _ model.Request) (model.Response, error) {
		g.entered <- struct{}{}
		select {
		case <-g.open:
			return model.Response{Text: text}, nil
		case <-ctx.Done():
			g.ended <- ctx.Err()
			return model.Response{}, ctx.Err()
		}
	}}
}

// waitEntered waits until a request reached the model.
func (g *gate) waitEntered(t *testing.T) {
	t.Helper()
	select {
	case <-g.entered:
	case <-time.After(bound):
		require.FailNow(t, "no request reached the model")
	}
}

// waitEnded returns the error of the context of the next request that ended at the gate.
func (g *gate) waitEnded(t *testing.T) error {
	t.Helper()
	select {
	case err := <-g.ended:
		return err
	case <-time.After(bound):
		require.FailNow(t, "no request ended at the gate")
		return nil
	}
}

// registry gives the model of each role it holds.
type registry map[model.Role]model.Model

func (r registry) Model(role model.Role) (model.Model, error) {
	m, ok := r[role]
	if !ok {
		return nil, model.ErrUnknownRole
	}
	return m, nil
}

// syncBuffer is a buffer the logger of the recalls writes to from their goroutines.
type syncBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *syncBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *syncBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// world is the Recalls of a test and what it runs on.
type world struct {
	recalls   recall.Recalls
	clock     *clock
	logs      *syncBuffer
	lifecycle *fxtest.Lifecycle
}

// newWorld returns Recalls on fast, strong and searcher, at the time at, started and stopped at
// the end of the test.
func newWorld(t *testing.T, fast, strong model.Model, searcher search.Searcher) *world {
	t.Helper()
	w := &world{clock: &clock{now: at}, logs: &syncBuffer{}, lifecycle: fxtest.NewLifecycle(t)}
	r, err := recall.NewWithClock(w.lifecycle, registry{model.Fast: fast, model.Strong: strong}, searcher,
		zerolog.New(w.logs), w.clock.Now)
	require.NoError(t, err)
	w.recalls = r
	w.lifecycle.RequireStart()
	t.Cleanup(func() { w.lifecycle.RequireStop() })
	return w
}

// start starts the recall of m for p.
func (w *world) start(t *testing.T, p int64, m recall.Message) {
	t.Helper()
	require.NoError(t, w.recalls.Start(t.Context(), p, m))
}

// settled returns where the recall of key of p ends.
func (w *world) settled(t *testing.T, p int64, key recall.Key) recall.Result {
	t.Helper()
	recall.Settle(w.recalls)
	return w.get(t, p, key)
}

// get returns where the recall of key of p stands.
func (w *world) get(t *testing.T, p int64, key recall.Key) recall.Result {
	t.Helper()
	result, err := w.recalls.Get(t.Context(), p, key)
	require.NoError(t, err)
	return result
}

// promptOf returns the JSON object the prompt of req holds.
func promptOf(t *testing.T, req model.Request) map[string]any {
	t.Helper()
	var v map[string]any
	require.NoError(t, json.Unmarshal([]byte(req.Prompt), &v), "the prompt is JSON")
	return v
}
