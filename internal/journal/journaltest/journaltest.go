// Package journaltest is the contract every implementation of the repositories of the journal
// passes: Traces and Entries.
package journaltest

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// Subject is a repository under test: the store whose units of work it is bound to, the
// repository, two people the store knows, and how to remove one.
type Subject[R any] struct {
	// Store runs the units of work the repository is bound to.
	Store store.Store
	// Repository gives the repository bound to a unit of work of Store.
	Repository store.Repository[R]
	// Owner and Other are two people the store knows.
	Owner, Other int64
	// Ledger is the ledger of the runner of the work in the background over the database of the
	// repository, where the contract of the traces sets traces aside.
	Ledger jobs.Ledger
	// RemovePerson removes person from the store, as removing a person does.
	RemovePerson func(ctx context.Context, person int64) error
}

// write runs fn with the repository of s in a unit of work that writes, which fn must not fail.
func write[R any](t *testing.T, s Subject[R], fn func(ctx context.Context, r R)) {
	t.Helper()
	require.NoError(t, s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, s.Repository(tx))
		return nil
	}))
}

// read runs fn with the repository of s in a unit of work that only reads.
func read[R any](t *testing.T, s Subject[R], fn func(ctx context.Context, r R)) {
	t.Helper()
	require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, s.Repository(tx))
		return nil
	}))
}

var (
	// start is when the turns of the contract begin, with nanoseconds, which a repository keeps.
	start = time.Date(2026, 12, 3, 9, 30, 0, 123456789, time.UTC)
	// golang is a project of a public repository.
	golang = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	// session and another are two sessions of the agent Remember plugs into.
	session = records.SessionKey{Agent: journal.ClaudeCode, ID: "0f6c1d4e-session"}
	another = records.SessionKey{Agent: journal.ClaudeCode, ID: "9a2b7c3d-another"}
)

// trace returns a turn of the session key at index, with every field set.
func trace(key records.SessionKey, index int) journal.Trace {
	at := start.Add(time.Duration(index) * time.Hour)
	return journal.Trace{
		Session:         key,
		Turn:            index,
		Project:         golang,
		StartedAt:       at,
		EndedAt:         at.Add(3*time.Minute + 7*time.Nanosecond),
		UserMessage:     "Pourquoi le test de la recap échoue ?",
		PreviousMessage: "The recap is built on request.",
		Actions: []journal.Action{
			{Tool: "Bash", Input: "go test ./src/net/http", Output: "--- FAIL: TestServeMux", Failed: true},
			{Tool: "Edit", Input: "src/net/http/server.go", Output: "edited"},
		},
		Answer:       "The handler matched the wrong pattern; it is fixed.",
		FilesTouched: []string{"src/net/http/server.go", "src/net/http/server_test.go"},
	}
}

// RunTraces runs the contract of Traces against the subjects open returns, each new and empty.
func RunTraces(t *testing.T, open func(t *testing.T) Subject[journal.Traces]) {
	t.Helper()

	t.Run("keeps a trace as its machine sent it, with that machine", func(t *testing.T) {
		s := open(t)
		tr := trace(session, 1)
		var id int64
		write(t, s, func(ctx context.Context, r journal.Traces) {
			var err error
			id, err = r.Add(ctx, s.Owner, 7, tr)
			require.NoError(t, err)
		})

		read(t, s, func(ctx context.Context, r journal.Traces) {
			got, err := r.Get(ctx, s.Owner, id)
			require.NoError(t, err)
			assert.Equal(t, journal.Pending{ID: id, Machine: 7, Trace: tr}, got)
		})
	})

	t.Run("keeps a trace without a start, a project, actions or files", func(t *testing.T) {
		s := open(t)
		tr := journal.Trace{Session: session, Turn: 1, EndedAt: start, UserMessage: "hello"}
		var id int64
		write(t, s, func(ctx context.Context, r journal.Traces) {
			var err error
			id, err = r.Add(ctx, s.Owner, 7, tr)
			require.NoError(t, err)
		})

		read(t, s, func(ctx context.Context, r journal.Traces) {
			got, err := r.Get(ctx, s.Owner, id)
			require.NoError(t, err)
			assert.Equal(t, journal.Pending{ID: id, Machine: 7, Trace: tr}, got)
		})
	})

	t.Run("keeps one trace per turn: a turn sent again changes nothing", func(t *testing.T) {
		s := open(t)
		first := trace(session, 2)
		again := trace(session, 2)
		again.Answer = "Another answer."
		write(t, s, func(ctx context.Context, r journal.Traces) {
			id, err := r.Add(ctx, s.Owner, 7, first)
			require.NoError(t, err)

			sent, err := r.Add(ctx, s.Owner, 8, again)
			require.NoError(t, err)

			assert.Equal(t, id, sent)
			got, err := r.Get(ctx, s.Owner, id)
			require.NoError(t, err)
			assert.Equal(t, journal.Pending{ID: id, Machine: 7, Trace: first}, got)
		})
	})

	t.Run("keeps the turns, the sessions and the agents apart", func(t *testing.T) {
		s := open(t)
		otherAgent := records.SessionKey{Agent: "codex", ID: session.ID}
		ids := map[int64]bool{}
		write(t, s, func(ctx context.Context, r journal.Traces) {
			for _, tr := range []journal.Trace{trace(session, 1), trace(session, 2), trace(another, 1), trace(otherAgent, 1)} {
				id, err := r.Add(ctx, s.Owner, 7, tr)
				require.NoError(t, err)
				ids[id] = true
			}
		})

		assert.Len(t, ids, 4)
	})

	t.Run("keeps the traces of a person to that person", func(t *testing.T) {
		s := open(t)
		tr := trace(session, 1)
		var mine, theirs int64
		write(t, s, func(ctx context.Context, r journal.Traces) {
			var err error
			mine, err = r.Add(ctx, s.Owner, 7, tr)
			require.NoError(t, err)
			theirs, err = r.Add(ctx, s.Other, 9, tr)
			require.NoError(t, err)
			require.ErrorIs(t, r.Delete(ctx, s.Other, mine), journal.ErrTraceNotFound)
		})

		assert.NotEqual(t, mine, theirs)
		read(t, s, func(ctx context.Context, r journal.Traces) {
			_, err := r.Get(ctx, s.Other, mine)
			require.ErrorIs(t, err, journal.ErrTraceNotFound)
			got, err := r.Get(ctx, s.Owner, mine)
			require.NoError(t, err, "the deletion of another person changed nothing")
			assert.Equal(t, int64(7), got.Machine)
			got, err = r.Get(ctx, s.Other, theirs)
			require.NoError(t, err)
			assert.Equal(t, int64(9), got.Machine)
		})
	})

	t.Run("finds no trace it never kept", func(t *testing.T) {
		s := open(t)

		read(t, s, func(ctx context.Context, r journal.Traces) {
			_, err := r.Get(ctx, s.Owner, 1)
			require.ErrorIs(t, err, journal.ErrTraceNotFound)
		})
	})

	t.Run("deletes a trace, and never gives its row again", func(t *testing.T) {
		s := open(t)
		tr := trace(session, 1)
		var id int64
		write(t, s, func(ctx context.Context, r journal.Traces) {
			var err error
			id, err = r.Add(ctx, s.Owner, 7, tr)
			require.NoError(t, err)
		})

		write(t, s, func(ctx context.Context, r journal.Traces) {
			require.NoError(t, r.Delete(ctx, s.Owner, id))
			require.ErrorIs(t, r.Delete(ctx, s.Owner, id), journal.ErrTraceNotFound, "a trace deleted already is not found")
		})

		write(t, s, func(ctx context.Context, r journal.Traces) {
			_, err := r.Get(ctx, s.Owner, id)
			require.ErrorIs(t, err, journal.ErrTraceNotFound)
			again, err := r.Add(ctx, s.Owner, 7, tr)
			require.NoError(t, err)
			assert.Greater(t, again, id)
		})
	})

	t.Run("counts the pending traces of a session", func(t *testing.T) {
		s := open(t)
		var first int64
		write(t, s, func(ctx context.Context, r journal.Traces) {
			var err error
			first, err = r.Add(ctx, s.Owner, 7, trace(session, 1))
			require.NoError(t, err)
			for _, tr := range []journal.Trace{trace(session, 2), trace(another, 1)} {
				_, err := r.Add(ctx, s.Owner, 7, tr)
				require.NoError(t, err)
			}
			_, err = r.Add(ctx, s.Other, 9, trace(session, 3))
			require.NoError(t, err)
		})

		read(t, s, func(ctx context.Context, r journal.Traces) {
			assertPending(ctx, t, r, s.Owner, session, 2)
			assertPending(ctx, t, r, s.Owner, another, 1)
			assertPending(ctx, t, r, s.Owner, records.SessionKey{Agent: "codex", ID: session.ID}, 0)
			assertPending(ctx, t, r, s.Other, session, 1)
		})
		write(t, s, func(ctx context.Context, r journal.Traces) {
			require.NoError(t, r.Delete(ctx, s.Owner, first))
		})
		read(t, s, func(ctx context.Context, r journal.Traces) {
			assertPending(ctx, t, r, s.Owner, session, 1)
		})
	})

	t.Run("gives the oldest pending traces of every person", func(t *testing.T) {
		s := open(t)
		var jobs []records.Job
		write(t, s, func(ctx context.Context, r journal.Traces) {
			for _, add := range []struct {
				person int64
				trace  journal.Trace
			}{
				{s.Owner, trace(session, 1)},
				{s.Other, trace(session, 1)},
				{s.Owner, trace(another, 1)},
				{s.Owner, trace(session, 2)},
			} {
				id, err := r.Add(ctx, add.person, 7, add.trace)
				require.NoError(t, err)
				jobs = append(jobs, records.Job{Person: add.person, ID: id})
			}
		})

		read(t, s, func(ctx context.Context, r journal.Traces) {
			assertDue(ctx, t, r, 10, jobs)
			assertDue(ctx, t, r, 2, jobs[:2])
			assertDue(ctx, t, r, 0, nil)
		})
		write(t, s, func(ctx context.Context, r journal.Traces) {
			require.NoError(t, r.Delete(ctx, s.Owner, jobs[0].ID))
		})
		read(t, s, func(ctx context.Context, r journal.Traces) {
			assertDue(ctx, t, r, 10, jobs[1:])
		})
	})

	t.Run("leaves the traces set aside out of what is due and pending", func(t *testing.T) {
		s := open(t)
		var aside, waiting, theirs records.Job
		write(t, s, func(ctx context.Context, r journal.Traces) {
			for _, add := range []struct {
				job    *records.Job
				person int64
				trace  journal.Trace
			}{
				{&aside, s.Owner, trace(session, 1)},
				{&waiting, s.Owner, trace(session, 2)},
				{&theirs, s.Other, trace(session, 1)},
			} {
				id, err := r.Add(ctx, add.person, 7, add.trace)
				require.NoError(t, err)
				*add.job = records.Job{Person: add.person, ID: id}
			}
		})
		now := time.Unix(1_800_000_000, 0).UTC()
		for _, a := range []jobs.Attempts{
			{Work: journal.WorkName, Key: aside.Key(), Count: jobs.MaxAttempts, NextAt: now, SetAsideAt: now},
			{Work: journal.WorkName, Key: waiting.Key(), Count: 1, NextAt: now.Add(time.Hour)},
			{Work: "another." + journal.WorkName, Key: theirs.Key(), Count: jobs.MaxAttempts, NextAt: now, SetAsideAt: now},
		} {
			a.Error = "MODEL_FAILED"
			require.NoError(t, s.Ledger.Put(t.Context(), a))
		}

		read(t, s, func(ctx context.Context, r journal.Traces) {
			assertDue(ctx, t, r, 10, []records.Job{waiting, theirs})
			assertPending(ctx, t, r, s.Owner, session, 1)
			assertPending(ctx, t, r, s.Other, session, 1)
			_, err := r.Get(ctx, s.Owner, aside.ID)
			require.NoError(t, err, "a trace set aside is still held")
		})
	})

	t.Run("removes the traces of a person removed, and theirs alone", func(t *testing.T) {
		s := open(t)
		var mine, theirs int64
		write(t, s, func(ctx context.Context, r journal.Traces) {
			var err error
			mine, err = r.Add(ctx, s.Owner, 7, trace(session, 1))
			require.NoError(t, err)
			theirs, err = r.Add(ctx, s.Other, 9, trace(session, 1))
			require.NoError(t, err)
		})

		require.NoError(t, s.RemovePerson(t.Context(), s.Owner))

		read(t, s, func(ctx context.Context, r journal.Traces) {
			_, err := r.Get(ctx, s.Owner, mine)
			require.ErrorIs(t, err, journal.ErrTraceNotFound)
			assertPending(ctx, t, r, s.Owner, session, 0)
			assertDue(ctx, t, r, 10, []records.Job{{Person: s.Other, ID: theirs}})
			_, err = r.Get(ctx, s.Other, theirs)
			require.NoError(t, err)
		})
	})

	t.Run("gives nothing due without a pending trace", func(t *testing.T) {
		s := open(t)

		read(t, s, func(ctx context.Context, r journal.Traces) {
			assertDue(ctx, t, r, 10, nil)
		})
	})
}

func assertPending(ctx context.Context, t *testing.T, r journal.Traces, person int64, key records.SessionKey, want int) {
	t.Helper()
	n, err := r.Pending(ctx, person, key)
	require.NoError(t, err)
	assert.Equal(t, want, n, "the pending traces of %v", key)
}

func assertDue(ctx context.Context, t *testing.T, r journal.Traces, limit int, want []records.Job) {
	t.Helper()
	got, err := r.Due(ctx, limit)
	require.NoError(t, err)
	if len(want) == 0 {
		assert.Empty(t, got)
		return
	}
	assert.Equal(t, want, got)
}

// entry returns an entry of turn index of the session key, every field set but its id.
func entry(key records.SessionKey, index int) journal.Entry {
	return journal.Entry{
		Session:   key,
		Turn:      index,
		Machine:   7,
		Project:   golang,
		Genre:     records.GenreChange,
		Line:      "Fixed the pattern matching of ServeMux in src/net/http/server.go.",
		Why:       "A handler answered the requests of another pattern.",
		Files:     []string{"src/net/http/server.go"},
		CreatedAt: start.Add(time.Duration(index) * time.Hour),
	}
}

// add writes e for person in a unit of work of s and returns it with its id.
func add(t *testing.T, s Subject[journal.Entries], person int64, e journal.Entry) journal.Entry {
	t.Helper()
	write(t, s, func(ctx context.Context, r journal.Entries) {
		id, err := r.Add(ctx, person, e)
		require.NoError(t, err)
		e.ID = id
	})
	return e
}

// RunEntries runs the contract of Entries against the subjects open returns, each new and empty.
func RunEntries(t *testing.T, open func(t *testing.T) Subject[journal.Entries]) {
	t.Helper()

	t.Run("writes an entry with an id of the journal entries from the sequence", func(t *testing.T) {
		s := open(t)
		e := entry(session, 1)
		e.Files = []string{"src/net/http/server.go", "src/net/http/server_test.go"}
		var id int64
		require.NoError(t, s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			id, err = s.Repository(tx).Add(ctx, s.Owner, e)
			require.NoError(t, err)
			kind, err := tx.IDs().Kind(ctx, s.Owner, id)
			require.NoError(t, err)
			assert.Equal(t, store.KindJournalEntry, kind)
			return nil
		}))

		e.ID = id
		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{id})
			require.NoError(t, err)
			assert.Equal(t, []journal.Entry{e}, got)
		})
	})

	t.Run("refuses an entry that comes with an id", func(t *testing.T) {
		s := open(t)
		e := entry(session, 1)
		e.ID = 88123

		write(t, s, func(ctx context.Context, r journal.Entries) {
			_, err := r.Add(ctx, s.Owner, e)
			require.ErrorIs(t, err, records.ErrIDGiven)
		})
	})

	t.Run("writes an entry restored without its session, turn, machine, project or files", func(t *testing.T) {
		s := open(t)
		e := add(t, s, s.Owner, journal.Entry{
			Genre: records.GenreDecision, Line: "Chose SQLite for the store.", Why: "One file to back up.", CreatedAt: start,
		})

		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{e.ID})
			require.NoError(t, err)
			assert.Equal(t, []journal.Entry{e}, got)
		})
	})

	t.Run("gives the entries of ids it holds, in any order", func(t *testing.T) {
		s := open(t)
		first := add(t, s, s.Owner, entry(session, 1))
		second := add(t, s, s.Owner, entry(session, 2))
		theirs := add(t, s, s.Other, entry(session, 1))

		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{second.ID, theirs.ID, first.ID, second.ID + 1000})
			require.NoError(t, err)
			assert.ElementsMatch(t, []journal.Entry{first, second}, got)
			got, err = r.Get(ctx, s.Owner, nil)
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	})

	t.Run("keeps the entries of a person to that person", func(t *testing.T) {
		s := open(t)
		mine := add(t, s, s.Owner, entry(session, 1))

		write(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Other, []int64{mine.ID})
			require.NoError(t, err)
			assert.Empty(t, got)
			covered, err := r.OfTurns(ctx, s.Other, session, 0, 10)
			require.NoError(t, err)
			assert.Empty(t, covered)
			ids, err := r.OfSessions(ctx, s.Other, []records.SessionKey{session})
			require.NoError(t, err)
			assert.Empty(t, ids)
			_, found, err := r.Find(ctx, s.Other, mine.Project.Key, mine.CreatedAt, mine.Line)
			require.NoError(t, err)
			assert.False(t, found)
			changed := mine
			changed.Line = "Another line."
			require.ErrorIs(t, r.Update(ctx, s.Other, changed), records.ErrNotFound)
			require.ErrorIs(t, r.Delete(ctx, s.Other, mine.ID), records.ErrNotFound)
		})

		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{mine.ID})
			require.NoError(t, err)
			assert.Equal(t, []journal.Entry{mine}, got)
		})
	})

	t.Run("gives the entries of the turns an end covers, in the order of their turns", func(t *testing.T) {
		s := open(t)
		var byTurn []journal.Entry
		for _, turn := range []int{3, 1, 4, 2} {
			byTurn = append(byTurn, add(t, s, s.Owner, entry(session, turn)))
		}
		add(t, s, s.Owner, entry(another, 2))
		add(t, s, s.Other, entry(session, 2))

		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.OfTurns(ctx, s.Owner, session, 1, 3)
			require.NoError(t, err)
			assert.Equal(t, []journal.Entry{byTurn[3], byTurn[0]}, got)
			got, err = r.OfTurns(ctx, s.Owner, session, 4, 9)
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	})

	t.Run("gives the ids of the entries of sessions", func(t *testing.T) {
		s := open(t)
		first := add(t, s, s.Owner, entry(session, 1))
		second := add(t, s, s.Owner, entry(another, 1))
		add(t, s, s.Owner, entry(records.SessionKey{Agent: "codex", ID: session.ID}, 1))
		add(t, s, s.Owner, journal.Entry{Genre: records.GenreChange, Line: "Restored.", CreatedAt: start})

		read(t, s, func(ctx context.Context, r journal.Entries) {
			ids, err := r.OfSessions(ctx, s.Owner, []records.SessionKey{session, another})
			require.NoError(t, err)
			assert.ElementsMatch(t, []int64{first.ID, second.ID}, ids)
			ids, err = r.OfSessions(ctx, s.Owner, []records.SessionKey{{}})
			require.NoError(t, err)
			assert.Empty(t, ids, "the zero session names no session, not the entries restored without one")
			ids, err = r.OfSessions(ctx, s.Owner, nil)
			require.NoError(t, err)
			assert.Empty(t, ids)
		})
	})

	t.Run("finds an entry by its project, its date and its line", func(t *testing.T) {
		s := open(t)
		e := add(t, s, s.Owner, entry(session, 1))
		outside := add(t, s, s.Owner, journal.Entry{Genre: records.GenreChange, Line: "Set up the dotfiles.", CreatedAt: start})

		read(t, s, func(ctx context.Context, r journal.Entries) {
			id, found, err := r.Find(ctx, s.Owner, e.Project.Key, e.CreatedAt, e.Line)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, e.ID, id)
			id, found, err = r.Find(ctx, s.Owner, "", outside.CreatedAt, outside.Line)
			require.NoError(t, err)
			assert.True(t, found)
			assert.Equal(t, outside.ID, id)
			for name, find := range map[string]struct {
				project string
				at      time.Time
				line    string
			}{
				"another project": {"github.com/golang/tools", e.CreatedAt, e.Line},
				"another date":    {e.Project.Key, e.CreatedAt.Add(time.Nanosecond), e.Line},
				"another line":    {e.Project.Key, e.CreatedAt, e.Line + " Again."},
			} {
				_, found, err := r.Find(ctx, s.Owner, find.project, find.at, find.line)
				require.NoError(t, err)
				assert.False(t, found, name)
			}
		})
	})

	t.Run("updates the line and the why of an entry, and nothing else", func(t *testing.T) {
		s := open(t)
		e := add(t, s, s.Owner, entry(session, 1))
		changed := entry(another, 2)
		changed.ID = e.ID
		changed.Genre = records.GenreFailure
		changed.Line = "Fixed the pattern matching of ServeMux."
		changed.Why = "A handler answered the wrong requests."
		changed.Files = nil

		write(t, s, func(ctx context.Context, r journal.Entries) {
			require.NoError(t, r.Update(ctx, s.Owner, changed))
		})

		e.Line, e.Why = changed.Line, changed.Why
		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{e.ID})
			require.NoError(t, err)
			assert.Equal(t, []journal.Entry{e}, got)
		})
	})

	t.Run("removes the entries of a person removed, and theirs alone", func(t *testing.T) {
		s := open(t)
		mine := add(t, s, s.Owner, entry(session, 1))
		theirs := add(t, s, s.Other, entry(session, 1))

		require.NoError(t, s.RemovePerson(t.Context(), s.Owner))

		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{mine.ID})
			require.NoError(t, err)
			assert.Empty(t, got)
			ids, err := r.OfSessions(ctx, s.Owner, []records.SessionKey{session})
			require.NoError(t, err)
			assert.Empty(t, ids)
			got, err = r.Get(ctx, s.Other, []int64{theirs.ID})
			require.NoError(t, err)
			assert.Equal(t, []journal.Entry{theirs}, got)
		})
	})

	t.Run("deletes an entry, whose id is never given again", func(t *testing.T) {
		s := open(t)
		e := add(t, s, s.Owner, entry(session, 1))

		write(t, s, func(ctx context.Context, r journal.Entries) {
			require.NoError(t, r.Delete(ctx, s.Owner, e.ID))
			require.ErrorIs(t, r.Delete(ctx, s.Owner, e.ID), records.ErrNotFound)
			require.ErrorIs(t, r.Update(ctx, s.Owner, e), records.ErrNotFound)
		})

		read(t, s, func(ctx context.Context, r journal.Entries) {
			got, err := r.Get(ctx, s.Owner, []int64{e.ID})
			require.NoError(t, err)
			assert.Empty(t, got)
		})
		again := add(t, s, s.Owner, entry(session, 1))
		assert.Greater(t, again.ID, e.ID)
	})
}
