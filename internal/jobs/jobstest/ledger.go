// Package jobstest is the contract every Ledger and every Work passes.
package jobstest

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/store"
)

// at is a time of the contract, in UTC, with nanoseconds, as a Ledger gives it back.
func at(seconds int64) time.Time {
	return time.Unix(1_800_000_000+seconds, 123_456_789).UTC()
}

// RunLedger runs the contract against the Ledger open returns, each one new and empty.
func RunLedger(t *testing.T, open func(t *testing.T) jobs.Ledger) {
	t.Helper()

	t.Run("holds nothing when new", func(t *testing.T) {
		l := open(t)

		listed, err := l.List(t.Context(), "journal")
		require.NoError(t, err)
		assert.Empty(t, listed)
		aside, err := l.SetAside(t.Context())
		require.NoError(t, err)
		assert.Empty(t, aside)
	})

	t.Run("keeps the attempts it is given", func(t *testing.T) {
		l := open(t)
		a := jobs.Attempts{Work: "journal", Key: "12:session/2 é", Count: 2, Error: "MODEL_FAILED", NextAt: at(60)}

		require.NoError(t, l.Put(t.Context(), a))

		assert.Equal(t, []jobs.Attempts{a}, list(t, l, "journal"))
	})

	t.Run("keeps the last attempts of an item", func(t *testing.T) {
		l := open(t)
		first := jobs.Attempts{Work: "journal", Key: "7", Count: 4, Error: "MODEL_FAILED", NextAt: at(60)}
		last := jobs.Attempts{Work: "journal", Key: "7", Count: 5, Error: "MODEL_REFUSED", NextAt: at(120), SetAsideAt: at(120)}

		require.NoError(t, l.Put(t.Context(), first))
		require.NoError(t, l.Put(t.Context(), last))

		assert.Equal(t, []jobs.Attempts{last}, list(t, l, "journal"))
	})

	t.Run("lists the attempts of one work, in the order of their keys", func(t *testing.T) {
		l := open(t)
		b := jobs.Attempts{Work: "journal", Key: "b", Count: 1, Error: "MODEL_FAILED", NextAt: at(60)}
		a := jobs.Attempts{Work: "journal", Key: "a", Count: 1, Error: "MODEL_FAILED", NextAt: at(90)}
		other := jobs.Attempts{Work: "session-end", Key: "a", Count: 3, Error: "STORE_NESTED", NextAt: at(30)}
		for _, attempts := range []jobs.Attempts{b, other, a} {
			require.NoError(t, l.Put(t.Context(), attempts))
		}

		assert.Equal(t, []jobs.Attempts{a, b}, list(t, l, "journal"))
		assert.Equal(t, []jobs.Attempts{other}, list(t, l, "session-end"))
	})

	t.Run("forgets the attempts of an item cleared, and those alone", func(t *testing.T) {
		l := open(t)
		cleared := jobs.Attempts{Work: "journal", Key: "a", Count: 1, Error: "MODEL_FAILED", NextAt: at(60)}
		kept := jobs.Attempts{Work: "journal", Key: "b", Count: 1, Error: "MODEL_FAILED", NextAt: at(60)}
		sameKey := jobs.Attempts{Work: "embedding", Key: "a", Count: 1, Error: "MODEL_FAILED", NextAt: at(60)}
		for _, attempts := range []jobs.Attempts{cleared, kept, sameKey} {
			require.NoError(t, l.Put(t.Context(), attempts))
		}

		require.NoError(t, l.Clear(t.Context(), "journal", "a"))

		assert.Equal(t, []jobs.Attempts{kept}, list(t, l, "journal"))
		assert.Equal(t, []jobs.Attempts{sameKey}, list(t, l, "embedding"))
	})

	t.Run("clears an item without attempts", func(t *testing.T) {
		require.NoError(t, open(t).Clear(t.Context(), "journal", "never-failed"))
	})

	t.Run("gives the items set aside of every work, the first set aside first", func(t *testing.T) {
		l := open(t)
		later := jobs.Attempts{Work: "journal", Key: "a", Count: 5, Error: "MODEL_FAILED", NextAt: at(300), SetAsideAt: at(300)}
		tried := jobs.Attempts{Work: "journal", Key: "b", Count: 4, Error: "MODEL_FAILED", NextAt: at(60)}
		first := jobs.Attempts{Work: "session-end", Key: "z", Count: 5, Error: "UNKNOWN", NextAt: at(100), SetAsideAt: at(100)}
		for _, attempts := range []jobs.Attempts{later, tried, first} {
			require.NoError(t, l.Put(t.Context(), attempts))
		}

		aside, err := l.SetAside(t.Context())

		require.NoError(t, err)
		assert.Equal(t, []jobs.Attempts{first, later}, aside)
	})

	t.Run("refuses the context of a unit of work", func(t *testing.T) {
		l := open(t)
		inside := store.ContextInTx(t.Context())
		a := jobs.Attempts{Work: "journal", Key: "a", Count: 1, Error: "MODEL_FAILED", NextAt: at(60)}

		_, listErr := l.List(inside, "journal")
		_, asideErr := l.SetAside(inside)

		require.ErrorIs(t, listErr, store.ErrNested)
		require.ErrorIs(t, l.Put(inside, a), store.ErrNested)
		require.ErrorIs(t, l.Clear(inside, "journal", "a"), store.ErrNested)
		require.ErrorIs(t, asideErr, store.ErrNested)
		assert.Empty(t, list(t, l, "journal"))
	})
}

func list(t *testing.T, l jobs.Ledger, work string) []jobs.Attempts {
	t.Helper()
	listed, err := l.List(t.Context(), work)
	require.NoError(t, err)
	return listed
}
