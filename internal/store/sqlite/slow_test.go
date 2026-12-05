package sqlite_test

import (
	"bytes"
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/database/sqlite/sqlitetest"
	"github.com/hubloo/remember/internal/store"
	"github.com/hubloo/remember/internal/store/sqlite"
)

// clock returns a clock that moves by the next of steps each time it is read, and no more once
// they run out.
func clock(steps ...time.Duration) func() time.Time {
	var mu sync.Mutex
	now := time.Unix(1_800_000_000, 0)
	return func() time.Time {
		mu.Lock()
		defer mu.Unlock()
		read := now
		if len(steps) > 0 {
			now, steps = now.Add(steps[0]), steps[1:]
		}
		return read
	}
}

// decodeLog returns the one line logs holds, decoded.
func decodeLog(t *testing.T, logs *bytes.Buffer) map[string]any {
	t.Helper()
	lines := strings.Split(strings.TrimSpace(logs.String()), "\n")
	require.Len(t, lines, 1, logs.String())
	var line map[string]any
	require.NoError(t, json.Unmarshal([]byte(lines[0]), &line))
	return line
}

func nothing(context.Context, store.Tx) error { return nil }

func TestASlowUnitOfWorkIsLoggedWithTheFunctionsThatRanIt(t *testing.T) {
	var logs bytes.Buffer
	// Asked for, begun at once, done two seconds later.
	s := sqlite.NewWithClock(sqlitetest.Open(t), zerolog.New(&logs), clock(0, 2*time.Second))

	require.NoError(t, s.WithTx(t.Context(), nothing))

	line := decodeLog(t, &logs)
	assert.Equal(t, "slow unit of work", line["message"])
	assert.Equal(t, "warn", line["level"])
	assert.InDelta(t, 2000.0, line["held"], 0)
	assert.InDelta(t, 0.0, line["waited"], 0)
	assert.NotContains(t, line, "error")
	unit, ok := line["unit"].(string)
	require.True(t, ok, "the log names the unit of work")
	assert.True(t, strings.HasPrefix(unit, "internal/store/sqlite_test.TestASlowUnitOfWorkIsLoggedWithTheFunctionsThatRanIt < "), unit)
	assert.NotContains(t, unit, "internal/store/sqlite.")
	assert.NotContains(t, unit, "github.com/hubloo/remember/")
}

func TestAUnitOfWorkUndoneIsMeasuredToo(t *testing.T) {
	var logs bytes.Buffer
	s := sqlite.NewWithClock(sqlitetest.Open(t), zerolog.New(&logs), clock(0, 2*time.Second))

	err := s.WithTx(t.Context(), func(context.Context, store.Tx) error { return errFailure })

	require.ErrorIs(t, err, errFailure)
	assert.InDelta(t, 2000.0, decodeLog(t, &logs)["held"], 0)
}

func TestAUnitOfWorkThatWaitedForTheWriteLockIsLogged(t *testing.T) {
	var logs bytes.Buffer
	// Asked for, begun two seconds later, done at once.
	s := sqlite.NewWithClock(sqlitetest.Open(t), zerolog.New(&logs), clock(2*time.Second))

	require.NoError(t, s.WithTx(t.Context(), nothing))

	line := decodeLog(t, &logs)
	assert.InDelta(t, 2000.0, line["waited"], 0)
	assert.InDelta(t, 0.0, line["held"], 0)
}

func TestAUnitOfWorkThatWaitedInVainIsLogged(t *testing.T) {
	var logs bytes.Buffer
	s := sqlite.NewWithClock(sqlitetest.Open(t), zerolog.New(&logs), clock(2*time.Second))
	ctx, cancel := context.WithCancel(t.Context())
	cancel()

	err := s.WithTx(ctx, nothing)

	require.ErrorIs(t, err, context.Canceled)
	require.ErrorContains(t, err, "begin a unit of work")
	line := decodeLog(t, &logs)
	assert.InDelta(t, 2000.0, line["waited"], 0)
	assert.Equal(t, context.Canceled.Error(), line["error"])
	assert.Contains(t, line["unit"], "TestAUnitOfWorkThatWaitedInVainIsLogged")
}

func TestAQuickUnitOfWorkIsNotLogged(t *testing.T) {
	var logs bytes.Buffer
	// Nine hundred milliseconds to wait, as many to hold the lock: each under a second.
	s := sqlite.NewWithClock(sqlitetest.Open(t), zerolog.New(&logs), clock(900*time.Millisecond, 900*time.Millisecond))

	require.NoError(t, s.WithTx(t.Context(), nothing))

	assert.Empty(t, logs.String())
}

func TestASlowReadIsNotLogged(t *testing.T) {
	var logs bytes.Buffer
	s := sqlite.NewWithClock(sqlitetest.Open(t), zerolog.New(&logs), clock(2*time.Second, 2*time.Second))

	require.NoError(t, s.Read(t.Context(), nothing))

	assert.Empty(t, logs.String())
}
