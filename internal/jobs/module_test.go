package jobs_test

import (
	"context"
	"slices"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/jobs"
)

// journal is a Work whose items succeed at once, and which tells each run on ran.
type journal struct {
	mu  sync.Mutex
	due []string
	ran chan string
}

func (*journal) Name() string { return "journal.write" }

func (j *journal) Due(_ context.Context, limit int) ([]string, error) {
	j.mu.Lock()
	defer j.mu.Unlock()
	return slices.Clone(j.due[:min(limit, len(j.due))]), nil
}

func (j *journal) Run(_ context.Context, key string) error {
	j.mu.Lock()
	j.due = slices.DeleteFunc(j.due, func(k string) bool { return k == key })
	j.mu.Unlock()
	j.ran <- key
	return nil
}

// queue makes key ready.
func (j *journal) queue(key string) {
	j.mu.Lock()
	defer j.mu.Unlock()
	j.due = append(j.due, key)
}

func TestModuleRunsTheWorksFromTheStartOfTheServerToItsStop(t *testing.T) {
	work := &journal{due: []string{"1/1"}, ran: make(chan string, 10)}
	now := time.Unix(1_800_000_000, 0).UTC()
	setAside := jobs.Attempts{Work: "session.end", Key: "1/9", Count: jobs.MaxAttempts, Error: "MODEL_FAILED", NextAt: now, SetAsideAt: now}
	var waker jobs.Waker
	var releaser jobs.Releaser
	var runner jobs.Runner
	app := fxtest.New(t,
		jobs.Module,
		fx.Supply(zerolog.Nop(), fx.Annotate(newFakeLedger(setAside), fx.As(new(jobs.Ledger)))),
		fx.Provide(jobs.AsWork(func() *journal { return work }, jobs.Workers(2))),
		fx.Populate(&waker, &releaser, &runner),
	)
	app.RequireStart()
	defer app.RequireStop()

	assert.Equal(t, "1/1", ran(t, work))
	work.queue("1/2")
	waker.Wake("journal.write")
	assert.Equal(t, "1/2", ran(t, work))
	work.queue("1/3")
	releaser.ReleaseHeld(1)
	assert.Equal(t, "1/3", ran(t, work), "a release has the runner ask the works for their items")
	aside, err := runner.SetAside(t.Context())
	require.NoError(t, err)
	assert.Equal(t, []jobs.Attempts{setAside}, aside)
}

func TestModuleRefusesToStartWithTwoWorksOfOneName(t *testing.T) {
	app := fx.New(fx.NopLogger,
		jobs.Module,
		fx.Supply(zerolog.Nop(), fx.Annotate(newFakeLedger(), fx.As(new(jobs.Ledger)))),
		fx.Provide(jobs.AsWork(func() named { return "journal.write" })),
		fx.Provide(jobs.AsWork(func() *journal { return &journal{} })),
	)

	require.ErrorContains(t, app.Err(), "two works have its name")
}

// ran returns the key of the next item work ran.
func ran(t *testing.T, work *journal) string {
	t.Helper()
	select {
	case key := <-work.ran:
		return key
	case <-time.After(bound):
		require.FailNow(t, "the runner ran no item")
		return ""
	}
}
