package jobs_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
)

// named is a Work that does nothing, but tell its name.
type named string

func (n named) Name() string                             { return string(n) }
func (named) Due(context.Context, int) ([]string, error) { return nil, nil }
func (named) Run(context.Context, string) error          { return nil }

// registered returns the works opts register, as the runner finds them.
func registered(t *testing.T, opts ...fx.Option) ([]jobs.Registration, error) {
	t.Helper()
	var all []jobs.Registration
	app := fx.New(fx.NopLogger, fx.Options(opts...), fx.Invoke(fx.Annotate(
		func(r []jobs.Registration) { all = r },
		fx.ParamTags(jobs.Works),
	)))
	return all, app.Err()
}

func TestAsWorkRegistersTheWorkWithOneWorkerByDefault(t *testing.T) {
	all, err := registered(t, fx.Provide(jobs.AsWork(func() named { return "journal" })))

	require.NoError(t, err)
	require.Len(t, all, 1)
	assert.Equal(t, named("journal"), all[0].Work())
	assert.Equal(t, 1, all[0].Workers())
}

func TestAsWorkGivesTheConstructorWhatItNeeds(t *testing.T) {
	type prefix string

	all, err := registered(t,
		fx.Supply(prefix("session")),
		fx.Provide(jobs.AsWork(func(p prefix) (jobs.Work, error) { return named(string(p) + "-end"), nil }, jobs.Workers(3))),
		fx.Provide(jobs.AsWork(func(p prefix, more ...int) named { return named(string(p)) })),
	)

	require.NoError(t, err)
	require.Len(t, all, 2)
	byName := map[string]int{}
	for _, r := range all {
		byName[r.Work().Name()] = r.Workers()
	}
	assert.Equal(t, map[string]int{"session-end": 3, "session": 1}, byName)
}

func TestAsWorkFailsTheStartWithTheErrorOfTheConstructor(t *testing.T) {
	failure := errors.New("failure")

	_, err := registered(t, fx.Provide(jobs.AsWork(func() (jobs.Work, error) { return nil, failure })))

	require.ErrorIs(t, err, failure)
}

func TestAsWorkRefusesWhatIsNoConstructorOfAWork(t *testing.T) {
	for name, constructor := range map[string]any{
		"no function":        named("journal"),
		"no result":          func() {},
		"no work":            func() string { return "journal" },
		"a second non-error": func() (named, int) { return "journal", 0 },
		"three results":      func() (named, error, error) { return "journal", nil, nil },
	} {
		assert.Panics(t, func() { jobs.AsWork(constructor) }, name)
	}
}

func TestWorkersRefusesNoWorker(t *testing.T) {
	assert.Panics(t, func() { jobs.Workers(0) })
}

func TestAWorkHasFifteenMinutesForAnItemByDefault(t *testing.T) {
	assert.Equal(t, 15*time.Minute, jobs.Register(named("journal")).Deadline())
	assert.Equal(t, time.Hour, jobs.Register(named("journal"), jobs.Deadline(time.Hour)).Deadline())
}

func TestDeadlineRefusesNoTime(t *testing.T) {
	assert.Panics(t, func() { jobs.Deadline(0) })
	assert.Panics(t, func() { jobs.Deadline(-time.Minute) })
}
