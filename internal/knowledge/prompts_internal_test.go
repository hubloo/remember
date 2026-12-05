package knowledge

import (
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/store"
)

func TestAKindIsNamedInWords(t *testing.T) {
	assert.Equal(t, "journal entry", kindWords(store.KindJournalEntry))
	assert.Equal(t, "session summary", kindWords(store.KindSessionSummary))
	assert.Equal(t, "thread", kindWords(store.KindThread))
	assert.Equal(t, "fact", kindWords(store.KindFact))
	assert.Equal(t, "pairing code", kindWords("pairing_code"))
}

func TestAnIDAnsweredReadsBackWithOrWithoutItsHash(t *testing.T) {
	for _, s := range []string{"1204", "#1204", " #1204\n"} {
		id, ok := parseID(s)
		assert.True(t, ok, s)
		assert.Equal(t, int64(1204), id, s)
	}
	for _, s := range []string{"", "0", "-3", "#", "the first", "12.5"} {
		_, ok := parseID(s)
		assert.False(t, ok, s)
	}
}
