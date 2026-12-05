package jobs_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/jobs"
)

func TestAttemptsAreSetAsideOnceTheyHaveATime(t *testing.T) {
	assert.False(t, jobs.Attempts{Count: jobs.MaxAttempts - 1}.SetAside())
	assert.True(t, jobs.Attempts{Count: jobs.MaxAttempts, SetAsideAt: time.Unix(1_800_000_000, 0)}.SetAside())
}
