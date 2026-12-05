package records_test

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func TestTheKeepersGiveTheKeeperOfAKindBoundToTheUnitOfWork(t *testing.T) {
	keepers := allKeepers(t)
	unit := &tx{memory: newMemory()}

	for _, kind := range []store.Kind{store.KindJournalEntry, store.KindSessionSummary, store.KindThread, store.KindFact} {
		got, err := keepers.Of(unit, kind)

		require.NoError(t, err, kind)
		require.IsType(t, &keeper{}, got)
		assert.Equal(t, kind, got.(*keeper).kind)
		assert.Same(t, unit, got.(*keeper).tx, kind)
	}
}

func TestTheKeepersKnowNoKindNoDomainKeeps(t *testing.T) {
	keepers, err := records.NewKeepers([]records.KindKeeper{kindKeeper(store.KindFact)})
	require.NoError(t, err)

	_, err = keepers.Of(&tx{memory: newMemory()}, store.KindThread)

	require.ErrorIs(t, err, store.ErrUnknownKind)
}

func TestTheKeepersWithoutAnyKnowNoKind(t *testing.T) {
	keepers, err := records.NewKeepers(nil)
	require.NoError(t, err)

	_, err = keepers.Of(&tx{memory: newMemory()}, store.KindFact)

	require.ErrorIs(t, err, store.ErrUnknownKind)
}

func TestTheKeepersRefuseTwoKeepersOfOneKind(t *testing.T) {
	_, err := records.NewKeepers([]records.KindKeeper{
		kindKeeper(store.KindFact), kindKeeper(store.KindThread), kindKeeper(store.KindFact),
	})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `"fact"`)
}

func TestTheKeepersRefuseAKindTheSequenceNeverGives(t *testing.T) {
	_, err := records.NewKeepers([]records.KindKeeper{kindKeeper("person")})

	require.ErrorIs(t, err, store.ErrUnknownKind)
}

func TestTheKeepersRefuseAKindWithoutItsKeeper(t *testing.T) {
	_, err := records.NewKeepers([]records.KindKeeper{{Kind: store.KindThread}})

	require.Error(t, err)
	assert.Contains(t, err.Error(), `"thread"`)
}
