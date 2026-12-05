package jobstest

import (
	"context"
	"regexp"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
)

// Subject is a Work under test, and how the contract makes its items.
type Subject struct {
	// Work is the work under test, with no item ready.
	Work jobs.Work
	// Queue makes a new item ready, newer than those before, which Run succeeds on, and returns
	// the key Due gives it.
	Queue func(t *testing.T) string
	// Ledger is the ledger of the runner over the database of the work, where the contract sets
	// items aside.
	Ledger jobs.Ledger
}

// workName is the form of the name of a work.
var workName = regexp.MustCompile(`^[a-z0-9]+([.-][a-z0-9]+)*$`)

// RunWork runs the contract against the subjects open returns, each one new.
func RunWork(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	t.Run("has a name of lowercase words joined by dots or hyphens", func(t *testing.T) {
		w := open(t).Work

		name := w.Name()

		assert.Regexp(t, workName, name)
		assert.Equal(t, name, w.Name(), "the name stays the same")
	})

	t.Run("gives no item when none is ready", func(t *testing.T) {
		assert.Empty(t, due(t, open(t).Work, 10))
	})

	t.Run("gives the items ready, the oldest first", func(t *testing.T) {
		s := open(t)
		keys := []string{s.Queue(t), s.Queue(t), s.Queue(t)}

		assert.Equal(t, keys, due(t, s.Work, 10))
	})

	t.Run("gives as many items as asked for, while it has", func(t *testing.T) {
		s := open(t)
		keys := []string{s.Queue(t), s.Queue(t), s.Queue(t)}

		assert.Equal(t, keys[:1], due(t, s.Work, 1))
		assert.Equal(t, keys[:2], due(t, s.Work, 2))
		assert.Equal(t, keys, due(t, s.Work, 3))
	})

	t.Run("runs an item, which it gives no more", func(t *testing.T) {
		s := open(t)
		first, second := s.Queue(t), s.Queue(t)

		require.NoError(t, s.Work.Run(t.Context(), first))

		assert.Equal(t, []string{second}, due(t, s.Work, 10))
	})

	t.Run("runs an item done already as a success", func(t *testing.T) {
		s := open(t)
		key := s.Queue(t)
		require.NoError(t, s.Work.Run(t.Context(), key))

		require.NoError(t, s.Work.Run(t.Context(), key))
		assert.Empty(t, due(t, s.Work, 10))
	})

	t.Run("fails a run cancelled before it begins, and keeps its item ready", func(t *testing.T) {
		s := open(t)
		key := s.Queue(t)
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		require.Error(t, s.Work.Run(ctx, key))
		assert.Equal(t, []string{key}, due(t, s.Work, 10))
	})

	t.Run("leaves out the items set aside, not those that wait for their next try", func(t *testing.T) {
		s := open(t)
		aside, waiting, ready := s.Queue(t), s.Queue(t), s.Queue(t)
		now := time.Unix(1_800_000_000, 0).UTC()
		name := s.Work.Name()
		require.NoError(t, s.Ledger.Put(t.Context(), jobs.Attempts{
			Work: name, Key: aside, Count: jobs.MaxAttempts, Error: "MODEL_FAILED", NextAt: now, SetAsideAt: now,
		}))
		require.NoError(t, s.Ledger.Put(t.Context(), jobs.Attempts{
			Work: name, Key: waiting, Count: 1, Error: "MODEL_FAILED", NextAt: now.Add(time.Hour),
		}))
		require.NoError(t, s.Ledger.Put(t.Context(), jobs.Attempts{
			Work: "another." + name, Key: ready, Count: jobs.MaxAttempts, Error: "MODEL_FAILED", NextAt: now, SetAsideAt: now,
		}))

		assert.Equal(t, []string{waiting, ready}, due(t, s.Work, 10))
	})
}

func due(t *testing.T, w jobs.Work, limit int) []string {
	t.Helper()
	keys, err := w.Due(t.Context(), limit)
	require.NoError(t, err)
	return keys
}
