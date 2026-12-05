package person_test

import (
	"context"
	"fmt"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/person/mocks"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/transport"
)

var (
	// laptop and desktop are two machines of a person of the tests.
	laptop  = transport.Machine{ID: 7, PersonID: 3}
	desktop = transport.Machine{ID: 8, PersonID: 3}
)

// hooks is the lifecycle of a test, whose hooks run when the test says.
type hooks []fx.Hook

func (h *hooks) Append(hook fx.Hook) { *h = append(*h, hook) }

// start runs the start of every hook.
func (h hooks) start(t *testing.T) {
	t.Helper()
	for _, hook := range h {
		require.NoError(t, hook.OnStart(t.Context()))
	}
}

// stop runs the stop of every hook with ctx, the last first, and returns the first error.
func (h hooks) stop(ctx context.Context) error {
	for i := len(h) - 1; i >= 0; i-- {
		if err := h[i].OnStop(ctx); err != nil {
			return err
		}
	}
	return nil
}

// seen is the sightings of a test, on a mock of the machines and the clock of the test.
type seen struct {
	sightings transport.Sightings
	machines  *mocks.MachineRepository
	clock     *clock
	logs      *logs
	hooks     *hooks
}

// newSeen returns the sightings of a test, not started.
func newSeen(t *testing.T) *seen {
	t.Helper()
	s := &seen{machines: mocks.NewMachineRepository(t), clock: &clock{now: start}, logs: &logs{}, hooks: &hooks{}}
	repos := person.Repositories{
		Store:    fakeStore{},
		Machines: func(store.Tx) person.MachineRepository { return s.machines },
	}
	s.sightings = person.NewSightings(s.hooks, repos, s.clock.Now, zerolog.New(s.logs))
	return s
}

// expect expects one write of m seen at at: the mock fails the test on any other.
func (s *seen) expect(m transport.Machine, at time.Time) *mocks.MachineRepository_MarkSeen_Call {
	call := s.machines.EXPECT().MarkSeen(mock.Anything, m.PersonID, m.ID, at)
	call.Once()
	return call
}

func TestSightingsWriteAMachineOnceAMinute(t *testing.T) {
	s := newSeen(t)
	s.expect(laptop, start).Return(nil)
	s.expect(desktop, start.Add(59*time.Second)).Return(nil)
	s.expect(laptop, start.Add(person.SeenEvery)).Return(nil)
	s.hooks.start(t)

	s.sightings.Seen(laptop)
	s.clock.Advance(59 * time.Second)
	s.sightings.Seen(laptop)
	s.sightings.Seen(desktop)
	s.clock.Advance(time.Second)
	s.sightings.Seen(laptop)
	s.sightings.Seen(desktop)

	require.NoError(t, s.hooks.stop(t.Context()), "the stop writes what waits")
}

func TestSightingsWriteAMachineAgainOnceTheClockIsSetBack(t *testing.T) {
	s := newSeen(t)
	s.expect(laptop, start).Return(nil)
	s.expect(laptop, start.Add(-time.Hour)).Return(nil)
	s.hooks.start(t)

	s.sightings.Seen(laptop)
	s.clock.Advance(-time.Hour)
	s.sightings.Seen(laptop)

	require.NoError(t, s.hooks.stop(t.Context()))
}

func TestSightingsWriteInUTCWhatTheyRecordBeforeTheyStart(t *testing.T) {
	s := newSeen(t)
	s.clock.now = start.In(time.FixedZone("UTC+9", 9*3600))
	s.expect(laptop, start).RunAndReturn(func(_ context.Context, _, _ int64, at time.Time) error {
		assert.Equal(t, time.UTC, at.Location())
		return nil
	})

	s.sightings.Seen(laptop)
	s.hooks.start(t)

	require.NoError(t, s.hooks.stop(t.Context()))
}

func TestSightingsLogTheWritesThatFail(t *testing.T) {
	s := newSeen(t)
	s.expect(laptop, start).Return(errFailure)
	s.expect(desktop, start).Return(fmt.Errorf("mark: %w", person.ErrMachineNotFound))
	s.hooks.start(t)

	s.sightings.Seen(laptop)
	s.sightings.Seen(desktop)
	s.sightings.Seen(laptop)

	require.NoError(t, s.hooks.stop(t.Context()))
	logs := s.logs.String()
	assert.Contains(t, logs,
		`{"level":"warn","error":"failure","person_id":3,"machine_id":7,"message":"record when a machine was seen"}`)
	assert.Contains(t, logs,
		`{"level":"debug","error":"mark: MACHINE_NOT_FOUND","person_id":3,"machine_id":8,"message":"record when a machine was seen"}`,
		"a machine removed since its request")
}

func TestSightingsNeverWaitForTheDatabase(t *testing.T) {
	s := newSeen(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s.expect(laptop, start).RunAndReturn(func(context.Context, int64, int64, time.Time) error {
		close(entered)
		<-release
		return nil
	})
	s.hooks.start(t)
	s.sightings.Seen(laptop)
	<-entered
	for id := range int64(person.SightingsWaiting) {
		m := transport.Machine{ID: 100 + id, PersonID: 3}
		s.expect(m, start).Return(nil)
		s.sightings.Seen(m)
	}

	s.sightings.Seen(desktop)

	assert.Contains(t, s.logs.String(),
		`{"level":"warn","person_id":3,"machine_id":8,"message":"drop the sighting of a machine: too many wait for the database"}`)
	close(release)
	require.NoError(t, s.hooks.stop(t.Context()), "the stop writes the others")
}

func TestSightingsWriteWhatWaitsAsTheyStop(t *testing.T) {
	s := newSeen(t)
	entered, release := make(chan struct{}), make(chan struct{})
	s.expect(laptop, start).RunAndReturn(func(context.Context, int64, int64, time.Time) error {
		close(entered)
		<-release
		return nil
	})
	s.expect(desktop, start).Return(nil)
	s.hooks.start(t)
	s.sightings.Seen(laptop)
	<-entered
	s.sightings.Seen(desktop)
	stopping := &watched{Context: t.Context(), waiting: make(chan struct{})}
	stopped := make(chan error, 1)

	go func() { stopped <- s.hooks.stop(stopping) }()
	<-stopping.waiting
	close(release)

	require.NoError(t, <-stopped)
}

// watched is the context of a stop, which tells once the stop waits on it: the stop has begun.
type watched struct {
	context.Context
	once    sync.Once
	waiting chan struct{}
}

func (w *watched) Done() <-chan struct{} {
	w.once.Do(func() { close(w.waiting) })
	return w.Context.Done()
}

func TestTheStopOfTheSightingsGivesUpWithItsContext(t *testing.T) {
	s := newSeen(t)
	entered := make(chan struct{})
	s.expect(laptop, start).RunAndReturn(func(ctx context.Context, _, _ int64, _ time.Time) error {
		close(entered)
		<-ctx.Done()
		return ctx.Err()
	})
	s.hooks.start(t)
	s.sightings.Seen(laptop)
	// It waits behind the write that never ends, and is dropped with it.
	s.sightings.Seen(desktop)
	<-entered
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := s.hooks.stop(ctx)

	require.ErrorIs(t, err, context.Canceled)
	logs := s.logs.String()
	assert.Contains(t, logs, `"machine_id":7,"message":"record when a machine was seen"`)
	assert.Contains(t, logs,
		`{"level":"warn","sightings":1,"message":"drop the sightings of the machines that wait: the server stops"}`)
}
