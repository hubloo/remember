package store_test

import (
	"testing"

	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/store"
)

func TestOutsideRefusesTheContextOfAUnitOfWork(t *testing.T) {
	inside := store.ContextInTx(t.Context())

	require.NoError(t, store.Outside(t.Context()))
	require.ErrorIs(t, store.Outside(inside), store.ErrNested)
	require.ErrorIs(t, store.Outside(store.ContextInTx(inside)), store.ErrNested)
}
