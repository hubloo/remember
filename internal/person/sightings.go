package person

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"time"

	"github.com/rs/zerolog"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
)

// SeenEvery is how often the server records the requests of a machine: the first one, then none
// until SeenEvery has passed since, so that a burst of requests, such as the hooks of a turn, costs
// one write. The time the administration lists is thus right to SeenEvery.
const SeenEvery = time.Minute

// sightingsWaiting bounds the sightings waiting for their write. A machine adds one at most every
// SeenEvery, so they fill it only while the database does not answer: one more is dropped rather
// than kept, and its request never waits for room.
const sightingsWaiting = 256

// sightingTimeout bounds the write of one sighting, its wait for the write lock included, so that a
// database that does not answer holds the writer that long at most.
const sightingTimeout = 10 * time.Second

// sightings records the requests of the machines: in memory as each comes, in the database through
// a writer of its own.
type sightings struct {
	repos Repositories
	now   func() time.Time
	log   zerolog.Logger

	mu sync.Mutex
	// recorded is when each machine was last recorded.
	recorded map[int64]time.Time
	// waiting holds the sightings recorded until the writer writes them.
	waiting chan sighting
	// base is the context of the writes, which the stop cancels once its own ends.
	base   context.Context
	cancel context.CancelFunc
	// stopping closes as the stop begins, done once the writer has returned.
	stopping chan struct{}
	done     chan struct{}
}

// sighting is a request of a machine, recorded at at.
type sighting struct {
	machine transport.Machine
	at      time.Time
}

// NewSightings returns the Sightings of the transports, which record the requests of each machine
// in the machines of repos at most once every SeenEvery. Seen decides in memory, and a writer of its
// own writes what it recorded, from the start of the server to its stop, which writes what waits:
// no request waits for the write lock, nor fails when a write does. now is the clock; time.Now when
// nil. It logs a sighting it could not write, never what the request held.
func NewSightings(lc fx.Lifecycle, repos Repositories, now func() time.Time, log zerolog.Logger) transport.Sightings {
	if now == nil {
		now = time.Now
	}
	base, cancel := context.WithCancel(context.Background())
	s := &sightings{
		repos:    repos,
		now:      now,
		log:      log,
		recorded: map[int64]time.Time{},
		waiting:  make(chan sighting, sightingsWaiting),
		base:     base,
		cancel:   cancel,
		stopping: make(chan struct{}),
		done:     make(chan struct{}),
	}
	lc.Append(fx.StartStopHook(s.start, s.stop))
	return s
}

func (s *sightings) Seen(m transport.Machine) {
	at, due := s.due(m.ID)
	if !due {
		return
	}
	select {
	case s.waiting <- sighting{machine: m, at: at}:
	default:
		s.log.Warn().Int64("person_id", m.PersonID).Int64("machine_id", m.ID).
			Msg("drop the sighting of a machine: too many wait for the database")
	}
}

// due tells whether a request of the machine id made now is recorded, and notes it when it is: the
// first one, or one SeenEvery after the last recorded. A clock set back records one again, rather
// than none until it catches up. It reads the clock under the lock, so that two requests of a
// machine are recorded in the order of their times.
func (s *sightings) due(id int64) (time.Time, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	at := s.now().UTC()
	if last, ok := s.recorded[id]; ok {
		if since := at.Sub(last); since >= 0 && since < SeenEvery {
			return at, false
		}
	}
	s.recorded[id] = at
	return at, true
}

// start starts the writer.
func (s *sightings) start() {
	go s.write()
}

// stop writes the sightings that wait, then ends the writer. Once ctx ends, it cancels the write
// running and drops the others, saying how many.
func (s *sightings) stop(ctx context.Context) error {
	close(s.stopping)
	defer s.cancel()
	select {
	case <-s.done:
		return nil
	case <-ctx.Done():
	}
	s.cancel()
	<-s.done
	if dropped := len(s.waiting); dropped > 0 {
		s.log.Warn().Int("sightings", dropped).Msg("drop the sightings of the machines that wait: the server stops")
	}
	return fmt.Errorf("write the sightings of the machines: %w", ctx.Err())
}

// write writes the sightings as they come until the stop begins, then those that wait.
func (s *sightings) write() {
	defer close(s.done)
	for s.base.Err() == nil {
		select {
		case seen := <-s.waiting:
			s.mark(seen)
		case <-s.stopping:
			s.drain()
			return
		}
	}
}

// drain writes the sightings that wait, until none does or the stop gives up.
func (s *sightings) drain() {
	for s.base.Err() == nil {
		select {
		case seen := <-s.waiting:
			s.mark(seen)
		default:
			return
		}
	}
}

// mark writes one sighting, within sightingTimeout.
func (s *sightings) mark(seen sighting) {
	ctx, cancel := context.WithTimeout(s.base, sightingTimeout)
	defer cancel()
	err := s.repos.Store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return s.repos.Machines(tx).MarkSeen(ctx, seen.machine.PersonID, seen.machine.ID, seen.at)
	})
	if err == nil {
		return
	}
	event := s.log.Warn()
	// A machine removed between its request and the write has nothing left to mark.
	if errors.Is(err, ErrMachineNotFound) {
		event = s.log.Debug()
	}
	event.Err(err).Int64("person_id", seen.machine.PersonID).Int64("machine_id", seen.machine.ID).
		Msg("record when a machine was seen")
}
