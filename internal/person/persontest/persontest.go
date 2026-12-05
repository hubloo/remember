// Package persontest is the contract every implementation of the repositories of the people
// passes.
package persontest

import (
	"context"
	"crypto/sha256"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/person"
	"github.com/hubloo/remember/internal/store"
)

// at is a time of the tests, to the nanosecond, which every repository keeps as it is.
var at = time.Date(2026, 12, 5, 9, 30, 0, 123456789, time.UTC)

// Run runs the contract against the repositories open returns, bound to the units of work of a
// new and empty store.
func Run(t *testing.T, open func(t *testing.T) person.Repositories) {
	t.Helper()
	t.Run("people", func(t *testing.T) { runPeople(t, open) })
	t.Run("machines", func(t *testing.T) { runMachines(t, open) })
	t.Run("codes", func(t *testing.T) { runCodes(t, open) })
}

func runPeople(t *testing.T, open func(t *testing.T) person.Repositories) {
	t.Helper()

	t.Run("adds a person, found by id and by name, at the time given in UTC", func(t *testing.T) {
		r := open(t)

		added := addPerson(t, r, "ada", at.In(time.FixedZone("UTC+1", 3600)))

		assert.Positive(t, added.ID)
		want := person.Person{ID: added.ID, Name: "ada", CreatedAt: at}
		assert.Equal(t, want, added)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.People(tx).Get(ctx, added.ID)
			require.NoError(t, err)
			assert.Equal(t, want, got)
			got, err = r.People(tx).ByName(ctx, "ada")
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	})

	t.Run("refuses a name another person goes by", func(t *testing.T) {
		r := open(t)
		addPerson(t, r, "ada", at)

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := r.People(tx).Add(ctx, "ada", at)
			return err
		})

		require.ErrorIs(t, err, person.ErrNameTaken)
	})

	t.Run("finds nobody it does not know", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)

		read(t, r, func(ctx context.Context, tx store.Tx) {
			_, err := r.People(tx).Get(ctx, ada.ID+1)
			require.ErrorIs(t, err, person.ErrPersonNotFound)
			_, err = r.People(tx).ByName(ctx, "grace")
			require.ErrorIs(t, err, person.ErrPersonNotFound)
			_, err = r.People(tx).ByName(ctx, "Ada")
			require.ErrorIs(t, err, person.ErrPersonNotFound, "a name is its exact text")
		})
	})

	t.Run("gives ids that grow", func(t *testing.T) {
		r := open(t)

		first := addPerson(t, r, "ada", at)
		second := addPerson(t, r, "grace", at)

		assert.Greater(t, second.ID, first.ID)
	})

	t.Run("lists the people by name", func(t *testing.T) {
		r := open(t)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			people, err := r.People(tx).List(ctx)
			require.NoError(t, err)
			assert.Empty(t, people)
		})
		grace := addPerson(t, r, "grace", at)
		ada := addPerson(t, r, "ada", at.Add(time.Second))

		read(t, r, func(ctx context.Context, tx store.Tx) {
			people, err := r.People(tx).List(ctx)
			require.NoError(t, err)
			assert.Equal(t, []person.Person{ada, grace}, people)
		})
	})
}

func runMachines(t *testing.T, open func(t *testing.T) person.Repositories) {
	t.Helper()

	t.Run("registers a machine, found by id and by key", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)

		added := addMachine(t, r, ada.ID, "laptop", key(1), at.In(time.FixedZone("UTC-5", -5*3600)))

		assert.Positive(t, added.ID)
		want := person.Machine{ID: added.ID, PersonID: ada.ID, Name: "laptop", PublicKey: key(1), JoinedAt: at}
		assert.Equal(t, want, added)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Machines(tx).Get(ctx, added.ID)
			require.NoError(t, err)
			assert.Equal(t, want, got)
			got, err = r.Machines(tx).ByKey(ctx, key(1))
			require.NoError(t, err)
			assert.Equal(t, want, got)
		})
	})

	t.Run("registers the server's own machine without a key, once", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			_, err := r.Machines(tx).Own(ctx)
			require.ErrorIs(t, err, person.ErrMachineNotFound)
		})

		own := addMachine(t, r, ada.ID, "server", nil, at)

		assert.True(t, own.Own())
		assert.Nil(t, own.PublicKey)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Machines(tx).Own(ctx)
			require.NoError(t, err)
			assert.Equal(t, own, got)
			_, err = r.Machines(tx).ByKey(ctx, nil)
			require.ErrorIs(t, err, person.ErrMachineNotFound, "no key names the server's own machine")
		})
		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := r.Machines(tx).Add(ctx, ada.ID, "another server", nil, at)
			return err
		})
		require.ErrorIs(t, err, person.ErrKeyRegistered)
	})

	t.Run("refuses a key a machine holds, for any person", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		grace := addPerson(t, r, "grace", at)
		addMachine(t, r, ada.ID, "laptop", key(1), at)

		for _, personID := range []int64{ada.ID, grace.ID} {
			err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				_, err := r.Machines(tx).Add(ctx, personID, "another", key(1), at)
				return err
			})
			require.ErrorIs(t, err, person.ErrKeyRegistered)
		}
	})

	t.Run("refuses a machine of a person it does not know", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := r.Machines(tx).Add(ctx, ada.ID+1, "laptop", key(1), at)
			return err
		})

		require.ErrorIs(t, err, person.ErrPersonNotFound)
	})

	t.Run("finds no machine it does not know", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		laptop := addMachine(t, r, ada.ID, "laptop", key(1), at)

		read(t, r, func(ctx context.Context, tx store.Tx) {
			_, err := r.Machines(tx).Get(ctx, laptop.ID+1)
			require.ErrorIs(t, err, person.ErrMachineNotFound)
			_, err = r.Machines(tx).ByKey(ctx, key(2))
			require.ErrorIs(t, err, person.ErrMachineNotFound)
		})
	})

	t.Run("removes a machine, whose key is found no more and never registered again", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		laptop := addMachine(t, r, ada.ID, "laptop", key(1), at)
		desktop := addMachine(t, r, ada.ID, "desktop", key(2), at)

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Machines(tx).Remove(ctx, laptop.ID, at.Add(time.Hour)))
		})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			_, err := r.Machines(tx).Get(ctx, laptop.ID)
			require.ErrorIs(t, err, person.ErrMachineNotFound)
			_, err = r.Machines(tx).ByKey(ctx, key(1))
			require.ErrorIs(t, err, person.ErrMachineNotFound)
			machines, err := r.Machines(tx).List(ctx)
			require.NoError(t, err)
			assert.Equal(t, []person.Machine{desktop}, machines)
			got, err := r.Machines(tx).ByKey(ctx, key(2))
			require.NoError(t, err)
			assert.Equal(t, desktop, got, "the other machines stay")
		})
		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := r.Machines(tx).Add(ctx, ada.ID, "laptop again", key(1), at)
			return err
		})
		require.ErrorIs(t, err, person.ErrKeyRegistered)
		err = r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return r.Machines(tx).Remove(ctx, laptop.ID, at)
		})
		require.ErrorIs(t, err, person.ErrMachineNotFound, "a machine is removed once")
		err = r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return r.Machines(tx).Remove(ctx, desktop.ID+1, at)
		})
		require.ErrorIs(t, err, person.ErrMachineNotFound)
	})

	t.Run("lists the machines of a person alone, in the order they joined", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		grace := addPerson(t, r, "grace", at)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			machines, err := r.Machines(tx).OfPerson(ctx, ada.ID)
			require.NoError(t, err)
			assert.Empty(t, machines)
		})
		own := addMachine(t, r, ada.ID, "server", nil, at)
		laptop := addMachine(t, r, grace.ID, "laptop", key(1), at.Add(time.Minute))
		desktop := addMachine(t, r, ada.ID, "desktop", key(2), at.Add(2*time.Minute))
		removed := addMachine(t, r, ada.ID, "removed", key(3), at.Add(3*time.Minute))
		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Machines(tx).Remove(ctx, removed.ID, at.Add(time.Hour)))
		})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			machines, err := r.Machines(tx).OfPerson(ctx, ada.ID)
			require.NoError(t, err)
			assert.Equal(t, []person.Machine{own, desktop}, machines)
			machines, err = r.Machines(tx).OfPerson(ctx, grace.ID)
			require.NoError(t, err)
			assert.Equal(t, []person.Machine{laptop}, machines)
			machines, err = r.Machines(tx).OfPerson(ctx, grace.ID+1)
			require.NoError(t, err)
			assert.Empty(t, machines, "a person it does not know has none")
		})
	})

	t.Run("lists the machines of every person in the order they joined", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		grace := addPerson(t, r, "grace", at)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			machines, err := r.Machines(tx).List(ctx)
			require.NoError(t, err)
			assert.Empty(t, machines)
		})
		own := addMachine(t, r, ada.ID, "server", nil, at)
		laptop := addMachine(t, r, grace.ID, "laptop", key(1), at.Add(time.Minute))
		desktop := addMachine(t, r, ada.ID, "desktop", key(2), at.Add(2*time.Minute))

		read(t, r, func(ctx context.Context, tx store.Tx) {
			machines, err := r.Machines(tx).List(ctx)
			require.NoError(t, err)
			assert.Equal(t, []person.Machine{own, laptop, desktop}, machines)
		})
	})

	t.Run("marks a machine seen, which every read of it tells, in UTC", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		own := addMachine(t, r, ada.ID, "server", nil, at)
		laptop := addMachine(t, r, ada.ID, "laptop", key(1), at)
		desktop := addMachine(t, r, ada.ID, "desktop", key(2), at)
		assert.Zero(t, laptop.LastSeenAt, "a machine is never seen as it joins")
		seen := at.Add(time.Hour)

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Machines(tx).MarkSeen(ctx, ada.ID, laptop.ID, seen.In(time.FixedZone("UTC+3", 3*3600))))
			require.NoError(t, r.Machines(tx).MarkSeen(ctx, ada.ID, own.ID, seen.Add(time.Minute)))
		})

		laptop.LastSeenAt, own.LastSeenAt = seen, seen.Add(time.Minute)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Machines(tx).Get(ctx, laptop.ID)
			require.NoError(t, err)
			assert.Equal(t, laptop, got)
			got, err = r.Machines(tx).ByKey(ctx, key(1))
			require.NoError(t, err)
			assert.Equal(t, laptop, got)
			got, err = r.Machines(tx).Own(ctx)
			require.NoError(t, err)
			assert.Equal(t, own, got)
			machines, err := r.Machines(tx).OfPerson(ctx, ada.ID)
			require.NoError(t, err)
			assert.Equal(t, []person.Machine{own, laptop, desktop}, machines, "the others stay unseen")
			machines, err = r.Machines(tx).List(ctx)
			require.NoError(t, err)
			assert.Equal(t, []person.Machine{own, laptop, desktop}, machines)
		})
	})

	t.Run("marks a machine seen again at a later time alone", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		laptop := addMachine(t, r, ada.ID, "laptop", key(1), at)
		lastSeen := func() time.Time {
			t.Helper()
			var got person.Machine
			read(t, r, func(ctx context.Context, tx store.Tx) {
				var err error
				got, err = r.Machines(tx).Get(ctx, laptop.ID)
				require.NoError(t, err)
			})
			return got.LastSeenAt
		}
		mark := func(seenAt time.Time) {
			t.Helper()
			write(t, r, func(ctx context.Context, tx store.Tx) {
				require.NoError(t, r.Machines(tx).MarkSeen(ctx, ada.ID, laptop.ID, seenAt))
			})
		}
		seen := at.Add(time.Hour)

		mark(seen)
		mark(seen)
		assert.Equal(t, seen, lastSeen(), "marked twice at the same time, as once")
		mark(seen.Add(-time.Minute))
		assert.Equal(t, seen, lastSeen(), "a time before the one kept never moves it back")
		mark(seen.Add(time.Minute))
		assert.Equal(t, seen.Add(time.Minute), lastSeen())
	})

	t.Run("marks no machine of another person, removed, or unknown", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		grace := addPerson(t, r, "grace", at)
		laptop := addMachine(t, r, ada.ID, "laptop", key(1), at)
		removed := addMachine(t, r, ada.ID, "removed", key(2), at)
		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Machines(tx).Remove(ctx, removed.ID, at))
		})

		for name, mark := range map[string]struct{ personID, id int64 }{
			"a machine of another person": {grace.ID, laptop.ID},
			"a person it does not know":   {grace.ID + 1, laptop.ID},
			"a machine removed":           {ada.ID, removed.ID},
			"a machine it does not know":  {ada.ID, removed.ID + 1},
		} {
			err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
				return r.Machines(tx).MarkSeen(ctx, mark.personID, mark.id, at.Add(time.Hour))
			})
			require.ErrorIs(t, err, person.ErrMachineNotFound, name)
		}
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Machines(tx).Get(ctx, laptop.ID)
			require.NoError(t, err)
			assert.Zero(t, got.LastSeenAt, "the machine of ada stays unseen")
		})
	})
}

func runCodes(t *testing.T, open func(t *testing.T) person.Repositories) {
	t.Helper()

	t.Run("keeps a code, found by its id", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		code := newCode("code-1", ada.ID)
		code.CreatedAt = at.In(time.FixedZone("UTC+9", 9*3600))

		addCode(t, r, code)

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Codes(tx).Get(ctx, "code-1")
			require.NoError(t, err)
			want := newCode("code-1", ada.ID)
			assert.Equal(t, want, got)
			_, err = r.Codes(tx).Get(ctx, "code-2")
			require.ErrorIs(t, err, person.ErrCodeNotFound)
		})
	})

	t.Run("refuses a code whose id another has", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		addCode(t, r, newCode("code-1", ada.ID))

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return r.Codes(tx).Add(ctx, newCode("code-1", ada.ID))
		})

		require.Error(t, err)
	})

	t.Run("refuses a code of a person it does not know", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return r.Codes(tx).Add(ctx, newCode("code-1", ada.ID+1))
		})

		require.ErrorIs(t, err, person.ErrPersonNotFound)
	})

	t.Run("counts the wrong secrets of a code", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		addCode(t, r, newCode("code-1", ada.ID))
		addCode(t, r, newCode("code-2", ada.ID))

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Codes(tx).Fail(ctx, "code-1"))
			require.NoError(t, r.Codes(tx).Fail(ctx, "code-1"))
			require.ErrorIs(t, r.Codes(tx).Fail(ctx, "code-3"), person.ErrCodeNotFound)
		})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			assert.Equal(t, 2, getCode(ctx, t, r, tx, "code-1").FailedAttempts)
			assert.Zero(t, getCode(ctx, t, r, tx, "code-2").FailedAttempts)
		})
	})

	t.Run("uses a code once", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		addCode(t, r, newCode("code-1", ada.ID))
		used := at.Add(time.Minute).In(time.FixedZone("UTC+2", 2*3600))

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Codes(tx).Use(ctx, "code-1", used))
		})

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return r.Codes(tx).Use(ctx, "code-1", used.Add(time.Second))
		})
		require.ErrorIs(t, err, person.ErrCodeNotFound)
		err = r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			return r.Codes(tx).Use(ctx, "code-2", used)
		})
		require.ErrorIs(t, err, person.ErrCodeNotFound)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			assert.Equal(t, used.UTC(), getCode(ctx, t, r, tx, "code-1").UsedAt)
		})
	})

	t.Run("tells whether a code is pending", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		pending := func(now time.Time) bool {
			t.Helper()
			var got bool
			read(t, r, func(ctx context.Context, tx store.Tx) {
				var err error
				got, err = r.Codes(tx).Pending(ctx, now)
				require.NoError(t, err)
			})
			return got
		}
		assert.False(t, pending(at), "no code")

		addCode(t, r, newCode("code-1", ada.ID))
		expires := newCode("code-1", ada.ID).ExpiresAt

		assert.True(t, pending(at))
		assert.True(t, pending(expires.Add(-time.Nanosecond)))
		assert.False(t, pending(expires), "a code expired")
		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Codes(tx).Use(ctx, "code-1", at))
		})
		assert.False(t, pending(at), "a code used")
		addCode(t, r, newCode("code-2", ada.ID))
		write(t, r, func(ctx context.Context, tx store.Tx) {
			for range person.MaxFailedAttempts - 1 {
				require.NoError(t, r.Codes(tx).Fail(ctx, "code-2"))
			}
		})
		assert.True(t, pending(at), "a code not burnt yet")
		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Codes(tx).Fail(ctx, "code-2"))
		})
		assert.False(t, pending(at), "a code burnt")
	})

	t.Run("prunes the codes no longer pending", func(t *testing.T) {
		r := open(t)
		ada := addPerson(t, r, "ada", at)
		for _, id := range []string{"used", "burnt", "expired", "pending"} {
			addCode(t, r, newCode(id, ada.ID))
		}
		later := newCode("pending", ada.ID)
		later.ID, later.ExpiresAt = "later", later.ExpiresAt.Add(time.Minute)
		addCode(t, r, later)
		now := later.ExpiresAt.Add(-time.Minute)
		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Codes(tx).Use(ctx, "used", at))
			for range person.MaxFailedAttempts {
				require.NoError(t, r.Codes(tx).Fail(ctx, "burnt"))
			}
		})

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, r.Codes(tx).Prune(ctx, now))
		})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			for _, id := range []string{"used", "burnt", "pending"} {
				_, err := r.Codes(tx).Get(ctx, id)
				require.ErrorIs(t, err, person.ErrCodeNotFound, id)
			}
			assert.Equal(t, later, getCode(ctx, t, r, tx, "later"))
		})
	})
}

// key returns a public key of the tests, the same for the same n: the repositories keep any bytes.
func key(n byte) []byte {
	return []byte{0x30, 0x59, n}
}

// newCode returns a code of the person personID, made at at, unused, and pending until it expires.
func newCode(id string, personID int64) person.Code {
	return person.Code{
		ID:         id,
		PersonID:   personID,
		SecretHash: sha256.Sum256([]byte("secret of " + id)),
		CreatedAt:  at,
		ExpiresAt:  at.Add(person.CodeLifetime),
	}
}

// write runs fn in a unit of work of r that must be kept.
func write(t *testing.T, r person.Repositories, fn func(ctx context.Context, tx store.Tx)) {
	t.Helper()
	require.NoError(t, r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

// read runs fn in a unit of work of r that only reads.
func read(t *testing.T, r person.Repositories, fn func(ctx context.Context, tx store.Tx)) {
	t.Helper()
	require.NoError(t, r.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

// addPerson adds a person named name, made at createdAt.
func addPerson(t *testing.T, r person.Repositories, name string, createdAt time.Time) person.Person {
	t.Helper()
	var added person.Person
	write(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		added, err = r.People(tx).Add(ctx, name, createdAt)
		require.NoError(t, err)
	})
	return added
}

// addMachine registers a machine of the person personID.
func addMachine(t *testing.T, r person.Repositories, personID int64, name string, publicKey []byte, joinedAt time.Time) person.Machine {
	t.Helper()
	var added person.Machine
	write(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		added, err = r.Machines(tx).Add(ctx, personID, name, publicKey, joinedAt)
		require.NoError(t, err)
	})
	return added
}

// addCode keeps code.
func addCode(t *testing.T, r person.Repositories, code person.Code) {
	t.Helper()
	write(t, r, func(ctx context.Context, tx store.Tx) {
		require.NoError(t, r.Codes(tx).Add(ctx, code))
	})
}

// getCode returns the code of id, which r holds.
func getCode(ctx context.Context, t *testing.T, r person.Repositories, tx store.Tx, id string) person.Code {
	t.Helper()
	code, err := r.Codes(tx).Get(ctx, id)
	require.NoError(t, err)
	return code
}
