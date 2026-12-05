package knowledge

import (
	"context"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestATurnIsHeldByOneAtATimeAndForgottenOnceFree(t *testing.T) {
	turns := newTurns()
	give, err := turns.take(t.Context(), 1)
	require.NoError(t, err)

	ended, cancel := context.WithCancel(t.Context())
	cancel()
	_, err = turns.take(ended, 1)
	require.ErrorIs(t, err, context.Canceled, "the turn is held: one can only wait for it")
	other, err := turns.take(t.Context(), 2)
	require.NoError(t, err, "another person does not wait")
	other()

	took := make(chan func(), 1)
	go func() {
		next, err := turns.take(context.Background(), 1)
		if err == nil {
			took <- next
		}
	}()
	give()
	(<-took)()

	assert.Empty(t, turns.of, "a turn no one uses is forgotten")
}
