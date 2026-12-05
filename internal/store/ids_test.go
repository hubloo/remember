package store_test

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/store"
)

func TestTheKindsOfTheRecordsTheAgentSeesAreKnown(t *testing.T) {
	for _, kind := range []store.Kind{store.KindJournalEntry, store.KindSessionSummary, store.KindThread, store.KindFact} {
		assert.True(t, kind.Known(), kind)
	}
	for _, kind := range []store.Kind{"", "person", "Fact"} {
		assert.False(t, kind.Known(), kind)
	}
}
