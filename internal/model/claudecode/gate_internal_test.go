package claudecode

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/credential"
)

func TestTheGateCountsNoFailureOfACallThatBeganBeforeTheLastFailure(t *testing.T) {
	g := &gate{}
	key := fingerprintOf("sk-of-the-provider")
	start := time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC)
	failedAt := start.Add(2 * time.Second)

	until, counted := g.failed(key, credential.FailureRefused, start, failedAt)
	assert.True(t, counted)
	assert.Equal(t, failedAt.Add(credential.HoldFor(1)), until)

	for _, began := range []time.Time{start.Add(time.Second), failedAt} {
		until, counted = g.failed(key, credential.FailureUnreachable, began, failedAt.Add(time.Second))

		assert.False(t, counted, "a call that ran when the hold began")
		assert.Equal(t, failedAt.Add(credential.HoldFor(1)), until, "the hold stays as it was")
	}
	why, at, held := g.held(key, failedAt.Add(time.Second))
	assert.True(t, held)
	assert.Equal(t, credential.FailureRefused, why)
	assert.Equal(t, failedAt, at)

	later := failedAt.Add(credential.HoldFor(1))
	until, counted = g.failed(key, credential.FailureUnreachable, later, later.Add(time.Second))
	assert.True(t, counted, "a call that began once the hold was over")
	assert.Equal(t, later.Add(time.Second).Add(credential.HoldFor(2)), until)
}

func TestTheGateStartsOverForAnotherKey(t *testing.T) {
	g := &gate{}
	old, renewed := fingerprintOf("sk-old"), fingerprintOf("sk-renewed")
	at := time.Date(2026, 3, 2, 11, 0, 0, 0, time.UTC)
	g.failed(old, credential.FailureRefused, at, at)

	until, counted := g.failed(renewed, credential.FailureRefused, at.Add(-time.Second), at.Add(time.Second))

	assert.True(t, counted, "a failure of another key, whatever began when")
	assert.Equal(t, at.Add(time.Second).Add(credential.HoldFor(1)), until)
	_, _, held := g.held(old, at.Add(2*time.Second))
	assert.False(t, held, "the gate holds the key that failed last")
}
