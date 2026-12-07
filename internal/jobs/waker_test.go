package jobs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/jobs"
)

func TestAWorkWokenSeveralTimesIsWokenOnce(t *testing.T) {
	w := jobs.NewWaker()

	w.Wake("journal")
	w.Wake("journal")

	assert.Len(t, w.Signal("journal"), 1)
	<-w.Signal("journal")
	assert.Empty(t, w.Signal("journal"))
}

func TestWakingAWorkWakesNoOther(t *testing.T) {
	w := jobs.NewWaker()

	w.Wake("journal")

	assert.Empty(t, w.Signal("session-end"))
	assert.Len(t, w.Signal("journal"), 1)
}

func TestAReleaseReachesTheRunnerOfEveryWorkOnceWithThePeopleReleased(t *testing.T) {
	w := jobs.NewWaker()
	journal, ends := w.Release("journal"), w.Release("session.end")

	w.ReleaseHeld(3)
	w.ReleaseHeld(4)
	w.ReleaseHeld(3)

	assert.Len(t, journal, 1)
	assert.Len(t, ends, 1)
	assert.Empty(t, w.Signal("journal"), "a release wakes no work but through its release")
	assert.ElementsMatch(t, []int64{3, 4}, w.Released("journal"))
	assert.Empty(t, w.Released("journal"), "the people released are taken once")
	assert.ElementsMatch(t, []int64{3, 4}, w.Released("session.end"), "each work takes its own")
}
