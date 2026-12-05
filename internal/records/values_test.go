package records_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/records"
)

// values checks that every value of an enum parses back to itself and is valid, and that words
// that name none are refused with invalid.
func values[T ~string](t *testing.T, all []T, parse func(string) (T, error), valid func(T) bool, invalid error, wrong ...string) {
	t.Helper()
	require.NotEmpty(t, all)
	for _, v := range all {
		got, err := parse(string(v))
		require.NoError(t, err)
		assert.Equal(t, v, got)
		assert.True(t, valid(v), v)
	}
	for _, w := range append(wrong, "") {
		_, err := parse(w)
		require.ErrorIs(t, err, invalid, w)
		assert.False(t, valid(T(w)), w)
	}
}

func TestTheValuesOfTheRecordsParseBack(t *testing.T) {
	values(t, records.Levels(), records.ParseLevel, records.Level.Valid, records.ErrInvalidLevel, "User", "team")
	values(t, records.Genres(), records.ParseGenre, records.Genre.Valid, records.ErrInvalidGenre, "chore")
	values(t, records.Natures(), records.ParseNature, records.Nature.Valid, records.ErrInvalidNature, "how it works")
	values(t, records.Origins(), records.ParseOrigin, records.Origin.Valid, records.ErrInvalidOrigin, "said by user")
	values(t, records.States(), records.ParseState, records.State.Valid, records.ErrInvalidState, "closed")
}

func TestTheNaturesComeInTheOrderOfTheRecap(t *testing.T) {
	assert.Equal(t, []records.Nature{"rule", "decision", "preference", "pitfall", "how-it-works", "pointer"}, records.Natures())
}

func TestOnlyAnActiveFactIsLive(t *testing.T) {
	assert.True(t, records.StateActive.Live())
	assert.False(t, records.StateReplaced.Live())
	assert.False(t, records.StateContested.Live())
}
