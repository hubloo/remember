package recall

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/search"
)

const (
	// PerPerson is how many recalls of a person the server keeps at most: a new one pushes out the
	// oldest, whose work stops. A recall is asked for within its turn or the next, long before a
	// person starts this many more.
	PerPerson = 100
	// sweepEvery is how often a start looks for the recalls Keep old, to forget them.
	sweepEvery = time.Minute
)

// recalls keeps the recalls of every person in the memory of the server, and runs each in a
// goroutine of its own as it starts.
type recalls struct {
	pipeline pipeline
	log      zerolog.Logger
	now      func() time.Time

	// base is the context of every recall at work, cancelled as the server stops.
	base context.Context
	stop context.CancelFunc
	// running counts the recalls at work.
	running sync.WaitGroup

	mu sync.Mutex
	// people holds the recalls of each person by their key: a person reads its own alone.
	people map[int64]map[Key]*kept
	// swept is when a start last looked for the recalls Keep old.
	swept time.Time
	// started counts the recalls started, which orders them.
	started uint64
}

// kept is a recall the server keeps.
type kept struct {
	// order is the place of the recall among those started, from 1.
	order uint64
	// at is when it started.
	at     time.Time
	result Result
	// dropped are the records forgotten while the recall is at work, which its items leave out.
	dropped []int64
	// cancel stops the work of the recall; nil once it is done.
	cancel context.CancelFunc
}

// NewRecalls returns the Recalls of the server, which run the rewriter on the fast model of models
// and the selector on its strong one, and search the memory with searcher. It logs why a recall
// failed, never what it holds. The recalls at work stop with the server.
func NewRecalls(lc fx.Lifecycle, models model.Registry, searcher search.Searcher, log zerolog.Logger) (Recalls, error) {
	return newRecalls(lc, models, searcher, log, time.Now)
}

func newRecalls(lc fx.Lifecycle, models model.Registry, searcher search.Searcher, log zerolog.Logger,
	now func() time.Time,
) (*recalls, error) {
	fast, err := models.Model(model.Fast)
	if err != nil {
		return nil, fmt.Errorf("the model of the rewriter: %w", err)
	}
	strong, err := models.Model(model.Strong)
	if err != nil {
		return nil, fmt.Errorf("the model of the selector: %w", err)
	}
	base, stop := context.WithCancel(context.Background())
	r := &recalls{
		pipeline: pipeline{fast: fast, strong: strong, searcher: searcher},
		log:      log,
		now:      now,
		base:     base,
		stop:     stop,
		people:   make(map[int64]map[Key]*kept),
	}
	lc.Append(fx.StopHook(r.close))
	return r, nil
}

func (r *recalls) Start(_ context.Context, person int64, m Message) error {
	if err := m.Validate(); err != nil {
		return err
	}
	now := r.now()
	key := m.Key()
	r.mu.Lock()
	defer r.mu.Unlock()
	// A server that stops starts nothing more: the machine reads no recall, as after a restart.
	if r.base.Err() != nil {
		return nil
	}
	r.sweep(now)
	if k, ok := r.people[person][key]; ok {
		if !k.expired(now) {
			return nil
		}
		r.forget(person, key)
	}
	mine := r.people[person]
	if mine == nil {
		mine = make(map[Key]*kept)
		r.people[person] = mine
	}
	for len(mine) >= PerPerson {
		r.forget(person, oldest(mine))
	}
	// The recall is kept no longer than Keep: its work ends by then. The agent asks for it from its
	// first actions: its model calls come before any other work.
	ctx, cancel := context.WithTimeout(jobs.WithPriority(r.base, jobs.PriorityRecall), Keep)
	r.started++
	k := &kept{order: r.started, at: now, result: Result{State: StatePending}, cancel: cancel}
	mine[key] = k
	// The recall holds the last earlier messages alone, in a list of its own.
	m.SessionSoFar = append([]string{}, m.SessionSoFar[max(0, len(m.SessionSoFar)-SessionSoFar):]...)
	r.running.Add(1)
	go r.work(ctx, cancel, person, key, k, m)
	return nil
}

// work runs the recall k of m and keeps where it ends. The message lives in this goroutine alone,
// so that it is gone once the recall is done.
func (r *recalls) work(ctx context.Context, cancel context.CancelFunc, person int64, key Key, k *kept, m Message) {
	defer r.running.Done()
	defer cancel()
	result, err := r.pipeline.run(ctx, person, m, k.at, func(id int64) bool { return r.dropped(k, id) })
	if err != nil {
		result = Result{State: StateFailed}
	}
	if !r.finish(person, key, k, result) {
		return
	}
	log := r.log.With().Int64("person", person).Int("turn", key.Turn).Logger()
	// A recall stopped with the server fails for no fault of its own.
	if err != nil && !errors.Is(ctx.Err(), context.Canceled) {
		log.Warn().Err(err).Msg("the recall failed")
	}
	log.Debug().Str("state", string(result.State)).Int("items", len(result.Items)).
		Dur("took", r.now().Sub(k.at)).Msg("the recall ended")
}

// dropped tells whether the record id was forgotten while the recall k is at work.
func (r *recalls) dropped(k *kept, id int64) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return slices.Contains(k.dropped, id)
}

// finish keeps result as where the recall k ends, without the records forgotten while it was at
// work, and tells whether the server still keeps k.
func (r *recalls) finish(person int64, key Key, k *kept, result Result) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	k.cancel = nil
	if r.people[person][key] != k {
		return false
	}
	k.result = without(result, k.dropped)
	k.dropped = nil
	return true
}

func (r *recalls) Get(_ context.Context, person int64, key Key) (Result, error) {
	now := r.now()
	r.mu.Lock()
	defer r.mu.Unlock()
	k, ok := r.people[person][key]
	if !ok {
		return Result{State: StateNotFound}, nil
	}
	if k.expired(now) {
		r.forget(person, key)
		return Result{State: StateNotFound}, nil
	}
	return Result{State: k.result.State, Items: slices.Clone(k.result.Items)}, nil
}

func (r *recalls) Drop(_ context.Context, person, id int64) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, k := range r.people[person] {
		if k.result.State == StatePending {
			k.dropped = append(k.dropped, id)
			continue
		}
		k.result = without(k.result, []int64{id})
	}
	return nil
}

// sweep forgets the recalls Keep old, at most once every sweepEvery: a person who stops asking
// leaves nothing behind. r.mu is held.
func (r *recalls) sweep(now time.Time) {
	if now.Sub(r.swept) < sweepEvery {
		return
	}
	r.swept = now
	for person, mine := range r.people {
		for key, k := range mine {
			if k.expired(now) {
				r.forget(person, key)
			}
		}
	}
}

// forget forgets the recall of key of person, and stops its work. r.mu is held.
func (r *recalls) forget(person int64, key Key) {
	mine := r.people[person]
	if k := mine[key]; k.cancel != nil {
		k.cancel()
	}
	delete(mine, key)
	if len(mine) == 0 {
		delete(r.people, person)
	}
}

// close stops the recalls at work, and waits for them until ctx ends.
func (r *recalls) close(ctx context.Context) error {
	r.mu.Lock()
	r.stop()
	r.mu.Unlock()
	done := make(chan struct{})
	go func() {
		r.running.Wait()
		close(done)
	}()
	select {
	case <-done:
		return nil
	case <-ctx.Done():
		return fmt.Errorf("stop the recalls at work: %w", ctx.Err())
	}
}

// expired tells whether k is Keep old at now.
func (k *kept) expired(now time.Time) bool {
	return !now.Before(k.at.Add(Keep))
}

// oldest returns the key of the recall started first among mine, which is not empty.
func oldest(mine map[Key]*kept) Key {
	var first Key
	var order uint64
	for key, k := range mine {
		if order == 0 || k.order < order {
			first, order = key, k.order
		}
	}
	return first
}

// without returns result without the items of ids: StateEmpty when it has none left.
func without(result Result, ids []int64) Result {
	if result.State != StateReady || len(ids) == 0 {
		return result
	}
	items := slices.DeleteFunc(slices.Clone(result.Items), func(item Item) bool {
		return slices.Contains(ids, item.ID)
	})
	if len(items) == 0 {
		return Result{State: StateEmpty}
	}
	return Result{State: StateReady, Items: items}
}
