package jobs_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/jobs"
)

func TestAContextCarriesThePriorityOfItsCalls(t *testing.T) {
	ctx := jobs.WithPriority(t.Context(), jobs.PriorityJournal)

	assert.Equal(t, jobs.PriorityJournal, jobs.PriorityOf(ctx))
	assert.Equal(t, jobs.PriorityRecall, jobs.PriorityOf(jobs.WithPriority(ctx, jobs.PriorityRecall)))
}

func TestAContextWithoutPriorityIsOfTheRest(t *testing.T) {
	assert.Equal(t, jobs.PriorityRest, jobs.PriorityOf(t.Context()))
}

func TestThePrioritiesServeTheRecallFirstAndTheRestLast(t *testing.T) {
	order := []jobs.Priority{
		jobs.PriorityRecall, jobs.PriorityRemember, jobs.PriorityJournal, jobs.PrioritySessionEnd, jobs.PriorityRest,
	}

	for i := 1; i < len(order); i++ {
		assert.Greater(t, order[i-1], order[i])
	}
}
