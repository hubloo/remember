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
