// Package credentialtest is the contract every credential.Repository and every
// credential.Resolver passes.
package credentialtest

import (
	"context"
	"net/netip"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/store"
)

// Subject is a repository under test, new and empty, and the people it may keep rows for.
type Subject struct {
	Repository credential.Repository
	// People are two people of the subject.
	People [2]int64
	// Removed is a machine of the first person, which the subject removed.
	Removed int64
}

// at is a time of the contract, in UTC, with nanoseconds, as a Repository gives it back.
func at(seconds int64) time.Time {
	return time.Unix(1_800_000_000+seconds, 123_456_789).UTC()
}

// machine is the machine that gives the rows of the contract.
const machine = 11

// row is the row of agent sealed as sealed, set at the second set of the contract by machine.
func row(agent, sealed string, set int64) credential.Row {
	return credential.Row{Agent: agent, Machine: machine, Sealed: []byte(sealed), SetAt: at(set)}
}

// RunRepository runs the contract of a Repository against the subjects open returns.
func RunRepository(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	t.Run("holds nothing when new", func(t *testing.T) {
		s := open(t)

		_, found, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.False(t, found)
		rows, err := s.Repository.List(t.Context(), s.People[0])
		require.NoError(t, err)
		assert.Empty(t, rows)
	})

	t.Run("keeps the row it is given", func(t *testing.T) {
		s := open(t)
		r := row(credential.ClaudeCode, "sealed-1", 1)

		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], r))

		got, found, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, r, got)
	})

	t.Run("keeps the last row of an agent, its failures with it", func(t *testing.T) {
		s := open(t)
		first := row(credential.ClaudeCode, "sealed-1", 1)
		first.FailedAt, first.Failure, first.Failures = at(2), credential.FailureRefused, 3
		last := row(credential.ClaudeCode, "sealed-2", 3)
		last.Machine = machine + 1
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], first))

		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], last))

		got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, last, got)
		rows, err := s.Repository.List(t.Context(), s.People[0])
		require.NoError(t, err)
		assert.Equal(t, []credential.Row{last}, rows)
	})

	t.Run("lists the rows of a person in the order of their agents", func(t *testing.T) {
		s := open(t)
		codex, claude := row("codex", "sealed-x", 2), row(credential.ClaudeCode, "sealed-c", 1)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], codex))
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], claude))

		rows, err := s.Repository.List(t.Context(), s.People[0])

		require.NoError(t, err)
		assert.Equal(t, []credential.Row{claude, codex}, rows)
	})

	t.Run("keeps the rows of each person apart", func(t *testing.T) {
		s := open(t)
		mine, theirs := row(credential.ClaudeCode, "sealed-mine", 1), row(credential.ClaudeCode, "sealed-theirs", 2)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], mine))
		require.NoError(t, s.Repository.Put(t.Context(), s.People[1], theirs))

		failed, err := s.Repository.Fail(t.Context(), s.People[1], credential.ClaudeCode, mine.Sealed, credential.FailureRefused, at(2), at(3))
		require.NoError(t, err)
		assert.False(t, failed, "the seal of another person fails nothing")
		removed, err := s.Repository.Delete(t.Context(), s.People[1], credential.ClaudeCode)
		require.NoError(t, err)
		require.True(t, removed)

		got, found, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.True(t, found)
		assert.Equal(t, mine, got)
		rows, err := s.Repository.List(t.Context(), s.People[1])
		require.NoError(t, err)
		assert.Empty(t, rows)
	})

	t.Run("forgets a row deleted", func(t *testing.T) {
		s := open(t)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], row(credential.ClaudeCode, "sealed-1", 1)))

		removed, err := s.Repository.Delete(t.Context(), s.People[0], credential.ClaudeCode)

		require.NoError(t, err)
		assert.True(t, removed)
		_, found, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.False(t, found)
		again, err := s.Repository.Delete(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.False(t, again)
	})

	t.Run("counts the failures of a row in a row, with the last reason, and forgets them", func(t *testing.T) {
		s := open(t)
		r := row(credential.ClaudeCode, "sealed-1", 1)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], r))

		for i, why := range []credential.Failure{credential.FailureRefused, credential.FailureUnreachable} {
			when := at(int64(2 + i))
			failed, err := s.Repository.Fail(t.Context(), s.People[0], credential.ClaudeCode, r.Sealed, why, when, when)
			require.NoError(t, err)
			assert.True(t, failed)
			got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
			require.NoError(t, err)
			assert.Equal(t, when, got.FailedAt)
			assert.Equal(t, why, got.Failure)
			assert.Equal(t, i+1, got.Failures)
		}
		cleared, err := s.Repository.Clear(t.Context(), s.People[0], credential.ClaudeCode, r.Sealed)
		require.NoError(t, err)
		assert.True(t, cleared)

		got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, r, got, "no failure left")
		again, err := s.Repository.Clear(t.Context(), s.People[0], credential.ClaudeCode, r.Sealed)
		require.NoError(t, err)
		assert.False(t, again, "a row without failures clears nothing")
	})

	t.Run("counts no failure of a call that began before the last failure", func(t *testing.T) {
		s := open(t)
		r := row(credential.ClaudeCode, "sealed-1", 1)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], r))
		failed, err := s.Repository.Fail(t.Context(), s.People[0], credential.ClaudeCode, r.Sealed, credential.FailureTimeout, at(2), at(5))
		require.NoError(t, err)
		require.True(t, failed)

		for _, began := range []time.Time{at(3), at(5)} {
			failed, err = s.Repository.Fail(t.Context(), s.People[0], credential.ClaudeCode, r.Sealed, credential.FailureRefused, began, at(6))

			require.NoError(t, err)
			assert.False(t, failed, "a call that ran when the hold began")
		}
		got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, at(5), got.FailedAt)
		assert.Equal(t, credential.FailureTimeout, got.Failure)
		assert.Equal(t, 1, got.Failures)

		failed, err = s.Repository.Fail(t.Context(), s.People[0], credential.ClaudeCode, r.Sealed, credential.FailureRefused, at(7), at(8))
		require.NoError(t, err)
		assert.True(t, failed, "a call that began once the hold was over")
		got, _, err = s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, 2, got.Failures)
	})

	t.Run("refuses a row of a machine removed", func(t *testing.T) {
		s := open(t)
		removed := row(credential.ClaudeCode, "sealed-removed", 2)
		removed.Machine = s.Removed

		require.ErrorIs(t, s.Repository.Put(t.Context(), s.People[0], removed), credential.ErrMachineRemoved)

		_, found, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.False(t, found)
		kept := row(credential.ClaudeCode, "sealed-kept", 1)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], kept))
		require.ErrorIs(t, s.Repository.Put(t.Context(), s.People[0], removed), credential.ErrMachineRemoved,
			"nor in place of a row kept")
		got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, kept, got)
	})

	t.Run("records no failure of a row replaced or gone", func(t *testing.T) {
		s := open(t)
		before := row(credential.ClaudeCode, "sealed-before", 1)
		after := row(credential.ClaudeCode, "sealed-after", 2)
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], before))
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], after))

		failed, err := s.Repository.Fail(t.Context(), s.People[0], credential.ClaudeCode, before.Sealed, credential.FailureRefused, at(3), at(3))
		require.NoError(t, err)
		assert.False(t, failed)
		got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, after, got)
		_, err = s.Repository.Delete(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		failed, err = s.Repository.Fail(t.Context(), s.People[0], credential.ClaudeCode, after.Sealed, credential.FailureRefused, at(4), at(4))
		require.NoError(t, err)
		assert.False(t, failed)
	})

	t.Run("clears no failure of a row replaced", func(t *testing.T) {
		s := open(t)
		before := row(credential.ClaudeCode, "sealed-before", 1)
		after := row(credential.ClaudeCode, "sealed-after", 2)
		after.FailedAt, after.Failure, after.Failures = at(3), credential.FailureUnreachable, 1
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], before))
		require.NoError(t, s.Repository.Put(t.Context(), s.People[0], after))

		cleared, err := s.Repository.Clear(t.Context(), s.People[0], credential.ClaudeCode, before.Sealed)

		require.NoError(t, err)
		assert.False(t, cleared)
		got, _, err := s.Repository.Get(t.Context(), s.People[0], credential.ClaudeCode)
		require.NoError(t, err)
		assert.Equal(t, after, got)
	})

	t.Run("refuses the context of a unit of work", func(t *testing.T) {
		s := open(t)

		requireNested(t, store.ContextInTx(t.Context()), s)

		rows, err := s.Repository.List(t.Context(), s.People[0])
		require.NoError(t, err)
		assert.Empty(t, rows)
	})
}

// requireNested checks that every method of s refuses ctx, the context of a unit of work.
func requireNested(t *testing.T, ctx context.Context, s Subject) {
	t.Helper()
	r, person := s.Repository, s.People[0]
	_, _, err := r.Get(ctx, person, credential.ClaudeCode)
	require.ErrorIs(t, err, store.ErrNested)
	_, err = r.List(ctx, person)
	require.ErrorIs(t, err, store.ErrNested)
	require.ErrorIs(t, r.Put(ctx, person, row(credential.ClaudeCode, "sealed", 1)), store.ErrNested)
	_, err = r.Delete(ctx, person, credential.ClaudeCode)
	require.ErrorIs(t, err, store.ErrNested)
	_, err = r.Fail(ctx, person, credential.ClaudeCode, []byte("sealed"), credential.FailureRefused, at(2), at(2))
	require.ErrorIs(t, err, store.ErrNested)
	_, err = r.Clear(ctx, person, credential.ClaudeCode, []byte("sealed"))
	require.ErrorIs(t, err, store.ErrNested)
}

// RunResolver runs the contract of a Resolver against the resolvers open returns. It reaches no
// DNS: an address resolves to itself, localhost to the loopback.
func RunResolver(t *testing.T, open func(t *testing.T) credential.Resolver) {
	t.Helper()

	t.Run("resolves an address to itself", func(t *testing.T) {
		r := open(t)

		for _, addr := range []string{"192.0.2.10", "2001:db8::1"} {
			got, err := r.Resolve(t.Context(), addr)

			require.NoError(t, err, addr)
			assert.Equal(t, []netip.Addr{netip.MustParseAddr(addr)}, got, addr)
		}
	})

	t.Run("resolves localhost to the loopback", func(t *testing.T) {
		got, err := open(t).Resolve(t.Context(), "localhost")

		require.NoError(t, err)
		require.NotEmpty(t, got)
		for _, addr := range got {
			assert.True(t, addr.Unmap().IsLoopback(), addr)
		}
	})

	t.Run("fails once its context ended", func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		cancel()

		_, err := open(t).Resolve(ctx, "gateway.example.com")

		require.Error(t, err)
	})
}
