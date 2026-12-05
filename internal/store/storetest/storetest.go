// Package storetest is the contract every Store passes.
package storetest

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/store"
)

var errFailure = errors.New("failure")

// Run runs the contract against the Store open returns, new and empty but for two people it knows,
// owner and other.
func Run(t *testing.T, open func(t *testing.T) (s store.Store, owner, other int64)) {
	t.Helper()

	t.Run("gives identifiers that grow, whatever their kind", func(t *testing.T) {
		s, owner, _ := open(t)
		kinds := []store.Kind{store.KindJournalEntry, store.KindSessionSummary, store.KindThread, store.KindFact}
		var ids []int64

		for range 2 {
			require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				for _, kind := range kinds {
					id, err := tx.IDs().Next(ctx, owner, kind)
					require.NoError(t, err)
					ids = append(ids, id)
				}
				return nil
			}))
		}

		for i := 1; i < len(ids); i++ {
			assert.Greater(t, ids[i], ids[i-1])
		}
		require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			for i, id := range ids {
				assertKind(ctx, t, tx, owner, id, kinds[i%len(kinds)])
			}
			return nil
		}))
	})

	t.Run("sees the identifiers it gave before they are kept", func(t *testing.T) {
		s, owner, _ := open(t)

		require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			id := next(ctx, t, tx, owner)
			assertKind(ctx, t, tx, owner, id, store.KindFact)
			return nil
		}))
	})

	t.Run("undoes the identifiers of a unit of work that fails", func(t *testing.T) {
		s, owner, _ := open(t)
		var id int64

		err := s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			id = next(ctx, t, tx, owner)
			return errFailure
		})

		require.ErrorIs(t, err, errFailure)
		assertNotFound(t, s, owner, id)
	})

	t.Run("undoes the identifiers of a unit of work that panics, and goes on", func(t *testing.T) {
		s, owner, _ := open(t)
		var id int64

		assert.PanicsWithValue(t, errFailure, func() {
			_ = s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				id = next(ctx, t, tx, owner)
				panic(errFailure)
			})
		})

		assertNotFound(t, s, owner, id)
		require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			next(ctx, t, tx, owner)
			return nil
		}), "the unit of work that panicked holds nothing back")
	})

	t.Run("keeps the identifiers of a person to that person", func(t *testing.T) {
		s, owner, other := open(t)
		var id int64
		require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			id = next(ctx, t, tx, owner)
			return nil
		}))

		assertNotFound(t, s, other, id)
		assertNotFound(t, s, owner, id+1)
	})

	t.Run("refuses a kind the agent does not see", func(t *testing.T) {
		s, owner, _ := open(t)

		err := s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			for _, kind := range []store.Kind{"", "person"} {
				_, err := tx.IDs().Next(ctx, owner, kind)
				require.ErrorIs(t, err, store.ErrUnknownKind, kind)
			}
			return nil
		})

		require.NoError(t, err)
	})

	t.Run("refuses an identifier to a person it does not know", func(t *testing.T) {
		s, owner, other := open(t)
		stranger := max(owner, other) + 1

		err := s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := tx.IDs().Next(ctx, stranger, store.KindFact)
			return err
		})

		require.Error(t, err)
		assertNotFound(t, s, stranger, 1)
	})

	t.Run("refuses a unit of work inside another, and undoes the outer one", func(t *testing.T) {
		s, owner, _ := open(t)
		var id int64

		err := s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			id = next(ctx, t, tx, owner)
			require.ErrorIs(t, s.Read(ctx, func(context.Context, store.Tx) error { return nil }), store.ErrNested)
			return s.WithTx(ctx, func(context.Context, store.Tx) error { return nil })
		})

		require.ErrorIs(t, err, store.ErrNested)
		assertNotFound(t, s, owner, id)
		err = s.Read(t.Context(), func(ctx context.Context, _ store.Tx) error {
			return s.WithTx(ctx, func(context.Context, store.Tx) error { return nil })
		})
		require.ErrorIs(t, err, store.ErrNested)
	})

	t.Run("gives the units of work that run together identifiers of their own", func(t *testing.T) {
		s, owner, _ := open(t)
		const units = 10
		ids := make([]int64, units)
		errs := make([]error, units)
		var wg sync.WaitGroup
		for i := range units {
			wg.Go(func() {
				errs[i] = s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
					id, err := tx.IDs().Next(ctx, owner, store.KindJournalEntry)
					ids[i] = id
					return err
				})
			})
		}
		wg.Wait()

		require.NoError(t, errors.Join(errs...))
		seen := map[int64]bool{}
		for _, id := range ids {
			assert.False(t, seen[id], "the identifier %d was given twice", id)
			seen[id] = true
		}
	})

	t.Run("gives up a unit of work waiting for another when its context ends", func(t *testing.T) {
		s, owner, _ := open(t)
		begun, release := make(chan struct{}), make(chan struct{})
		held := make(chan error, 1)
		go func() {
			held <- s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				_, err := tx.IDs().Next(ctx, owner, store.KindFact)
				close(begun)
				<-release
				return err
			})
		}()
		select {
		case <-begun:
		case err := <-held:
			require.FailNow(t, "the unit of work that holds the lock ended before the other began", "%v", err)
		}
		ctx, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
		defer cancel()
		start := time.Now()

		err := s.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
			_, err := tx.IDs().Next(ctx, owner, store.KindFact)
			return err
		})
		waited := time.Since(start)
		close(release)

		require.ErrorIs(t, err, context.DeadlineExceeded)
		assert.Less(t, waited, 30*time.Second, "it gave up long before the write lock was released")
		require.NoError(t, <-held, "the unit of work that held the lock is kept")
	})

	t.Run("reads in a unit of work that refuses to write", func(t *testing.T) {
		s, owner, _ := open(t)
		var kept int64
		require.NoError(t, s.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			kept = next(ctx, t, tx, owner)
			return nil
		}))

		err := s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			assertKind(ctx, t, tx, owner, kept, store.KindFact)
			_, err := tx.IDs().Next(ctx, owner, store.KindFact)
			return err
		})

		require.Error(t, err)
		assertNotFound(t, s, owner, kept+1)
	})
}

// next gives a new identifier of a fact of personID in tx.
func next(ctx context.Context, t *testing.T, tx store.Tx, personID int64) int64 {
	t.Helper()
	id, err := tx.IDs().Next(ctx, personID, store.KindFact)
	require.NoError(t, err)
	return id
}

// assertKind fails the test unless id names a record of kind of personID in tx.
func assertKind(ctx context.Context, t *testing.T, tx store.Tx, personID, id int64, kind store.Kind) {
	t.Helper()
	got, err := tx.IDs().Kind(ctx, personID, id)
	require.NoError(t, err)
	assert.Equal(t, kind, got)
}

// assertNotFound fails the test unless s holds no identifier id of personID.
func assertNotFound(t *testing.T, s store.Store, personID, id int64) {
	t.Helper()
	require.NoError(t, s.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		_, err := tx.IDs().Kind(ctx, personID, id)
		require.ErrorIs(t, err, store.ErrIDNotFound)
		return nil
	}))
}
