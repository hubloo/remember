package hook

import (
	"context"
	"path/filepath"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLockWaitsForItsHolderUntilItsContextEnds(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), lockFile)
	unlock, err := lock(context.Background(), path)
	require.NoError(t, err)
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()

	_, err = lock(ctx, path)

	require.ErrorIs(t, err, context.DeadlineExceeded)
	unlock()
	again, err := lock(context.Background(), path)
	require.NoError(t, err, "a lock released is taken")
	again()
}

func TestLockRefusesAFolderThatIsNot(t *testing.T) {
	t.Parallel()
	_, err := lock(context.Background(), filepath.Join(t.TempDir(), "missing", lockFile))

	assert.Error(t, err)
}

func TestARecallIsKeptForItsTurnAndTheTurnAfter(t *testing.T) {
	for _, c := range []struct {
		name    string
		state   state
		turn    int
		kept    bool
		recalls []pendingRecall
	}{
		{"its turn", state{Turn: 2}, 2, true, []pendingRecall{{Turn: 2}}},
		{"the turn after", state{Turn: 3}, 2, true, []pendingRecall{{Turn: 2}}},
		{"two turns after", state{Turn: 4}, 2, false, nil},
		{"kept already", state{Turn: 2, Recalls: []pendingRecall{{Turn: 2, Misses: 1}}}, 2, false, []pendingRecall{{Turn: 2, Misses: 1}}},
		{"delivered already", state{Turn: 2, Delivered: 2}, 2, false, nil},
		{"before the hook that keeps its turn", state{Turn: 1, Folder: "/code/go"}, 2, true, []pendingRecall{{Turn: 2}}},
		{"of the first turn before the hook that keeps it", state{Folder: "/code/go"}, 1, true, []pendingRecall{{Turn: 1}}},
		{"of a session that ended", state{}, 1, false, nil},
	} {
		s := c.state

		assert.Equal(t, c.kept, keepRecall(&s, c.turn, false), c.name)
		assert.Equal(t, c.recalls, s.Recalls, c.name)
	}
}
