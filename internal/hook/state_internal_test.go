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
