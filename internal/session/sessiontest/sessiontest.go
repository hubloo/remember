// Package sessiontest is the contract every implementation of the repositories of the sessions
// passes: the sessions, also as the journal asks for them, the summaries and the threads.
package sessiontest

import (
	"context"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/store"
)

// Repositories are the repositories under test, each bound to the units of work of Store, and how
// to add the people they keep records of.
type Repositories struct {
	// Store runs the units of work.
	Store store.Store
	// Sessions are the sessions.
	Sessions store.Repository[session.Sessions]
	// Journal are the same sessions, as the journal asks for them.
	Journal store.Repository[journal.Sessions]
	// Summaries are the summaries.
	Summaries store.Repository[session.Summaries]
	// Threads are the threads.
	Threads store.Repository[session.Threads]
	// AddPerson adds a person named name to the store, and returns their id.
	AddPerson func(t *testing.T, name string) int64
	// SetAside has the runner of the work in the background set aside the item key of the work
	// name, as it does once the item failed too many times.
	SetAside func(t *testing.T, work, key string)
}

// at is a time of the tests, to the nanosecond, which every repository keeps as it is.
var at = time.Date(2026, 12, 5, 9, 30, 0, 123456789, time.UTC)

var (
	goProject    = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	toolsProject = project.Project{Key: "github.com/golang/tools", Organization: "github.com/golang", Name: "tools"}
	first        = records.SessionKey{Agent: "claude-code", ID: "a1"}
	second       = records.SessionKey{Agent: "claude-code", ID: "b2"}
)

// Run runs the contract against the repositories open returns, on a new and empty store.
func Run(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()
	t.Run("sessions", func(t *testing.T) { runSessions(t, open) })
	t.Run("ends", func(t *testing.T) { runEnds(t, open) })
	t.Run("summaries", func(t *testing.T) { runSummaries(t, open) })
	t.Run("threads", func(t *testing.T) { runThreads(t, open) })
}

func runSessions(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()

	t.Run("makes a session at its first turn, with its machine and its project", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")

		assert.True(t, receive(t, r, ada, turn(first, 1, 7, goProject, at.In(time.FixedZone("UTC+1", 3600)))))

		want := session.Session{Key: first, Machine: 7, Project: goProject, First: at, Last: at, TurnsReceived: 1}
		got := find(t, r, ada, first)
		assert.Positive(t, got.ID)
		want.ID = got.ID
		assert.Equal(t, want, got)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			byID, err := r.Sessions(tx).Get(ctx, ada, got.ID)
			require.NoError(t, err)
			assert.Equal(t, want, byID)
		})
	})

	t.Run("moves its last turn and its turns received, and keeps its first machine and project", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		receive(t, r, ada, turn(first, 1, 7, goProject, at))

		assert.True(t, receive(t, r, ada, turn(first, 3, 8, toolsProject, at.Add(time.Minute))))

		got := find(t, r, ada, first)
		assert.Equal(t, int64(7), got.Machine)
		assert.Equal(t, goProject, got.Project)
		assert.Equal(t, at, got.First)
		assert.Equal(t, at.Add(time.Minute), got.Last)
		assert.Equal(t, 3, got.TurnsReceived)
	})

	t.Run("changes nothing for a turn it received already, or an earlier one", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		receive(t, r, ada, turn(first, 3, 7, goProject, at))
		before := find(t, r, ada, first)

		assert.False(t, receive(t, r, ada, turn(first, 3, 7, goProject, at.Add(time.Minute))))
		assert.False(t, receive(t, r, ada, turn(first, 2, 7, goProject, at.Add(time.Minute))))

		assert.Equal(t, before, find(t, r, ada, first))
	})

	t.Run("receives the turns the journal stores", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")

		write(t, r, func(ctx context.Context, tx store.Tx) {
			received, err := r.Journal(tx).Receive(ctx, ada, turn(first, 1, 7, goProject, at))
			require.NoError(t, err)
			assert.True(t, received)
			received, err = r.Journal(tx).Receive(ctx, ada, turn(first, 1, 7, goProject, at))
			require.NoError(t, err)
			assert.False(t, received)
		})

		assert.Equal(t, 1, find(t, r, ada, first).TurnsReceived)
	})

	t.Run("keeps the sessions of each person apart", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		receive(t, r, ada, turn(first, 2, 7, goProject, at))

		assert.True(t, receive(t, r, grace, turn(first, 1, 9, toolsProject, at)))

		adas, graces := find(t, r, ada, first), find(t, r, grace, first)
		assert.NotEqual(t, adas.ID, graces.ID)
		assert.Equal(t, 2, adas.TurnsReceived)
		assert.Equal(t, 1, graces.TurnsReceived)
		read(t, r, func(ctx context.Context, tx store.Tx) {
			_, err := r.Sessions(tx).Get(ctx, grace, adas.ID)
			require.ErrorIs(t, err, session.ErrSessionNotFound)
			_, err = r.Sessions(tx).Find(ctx, ada, second)
			require.ErrorIs(t, err, session.ErrSessionNotFound)
		})
	})
}

func runEnds(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()

	t.Run("asks for the end of a session it received a turn of only", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		receive(t, r, ada, turn(first, 2, 7, goProject, at))

		assert.True(t, askEnd(t, r, ada, first, 4))
		assert.False(t, askEnd(t, r, ada, second, 4))
		assert.False(t, askEnd(t, r, grace, first, 4))

		assert.Equal(t, 4, find(t, r, ada, first).EndAsked)
	})

	t.Run("never lowers the end asked of a session", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		receive(t, r, ada, turn(first, 2, 7, goProject, at))
		askEnd(t, r, ada, first, 4)

		assert.True(t, askEnd(t, r, ada, first, 3))
		assert.Equal(t, 4, find(t, r, ada, first).EndAsked, "an end asked late for fewer turns keeps the later one")

		askEnd(t, r, ada, first, 5)
		assert.Equal(t, 5, find(t, r, ada, first).EndAsked)
	})

	t.Run("sets the turns ended, and clears the end asked they cover", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		receive(t, r, ada, turn(first, 2, 7, goProject, at))
		id := find(t, r, ada, first).ID
		askEnd(t, r, ada, first, 3)

		ended(t, r, ada, id, 2)
		got := find(t, r, ada, first)
		assert.Equal(t, 2, got.TurnsEnded)
		assert.Equal(t, 3, got.EndAsked, "an end asked for more turns than the end covered stays asked")

		ended(t, r, ada, id, 3)
		got = find(t, r, ada, first)
		assert.Equal(t, 3, got.TurnsEnded)
		assert.Zero(t, got.EndAsked)

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.ErrorIs(t, r.Sessions(tx).Ended(ctx, grace, id, 4), session.ErrSessionNotFound)
		})
	})

	t.Run("finds the ends due of every person, the oldest last turn first", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		now := at.Add(10 * time.Hour)
		silent := key("silent")
		receive(t, r, ada, turn(silent, 1, 7, goProject, now.Add(-session.Silence)))
		asked := key("asked")
		receive(t, r, ada, turn(asked, 1, 7, goProject, now))
		askEnd(t, r, ada, asked, 1)
		quiet := key("quiet")
		receive(t, r, ada, turn(quiet, 1, 7, goProject, now.Add(-session.Silence+time.Second)))
		done := key("done")
		receive(t, r, ada, turn(done, 2, 7, goProject, now.Add(-3*session.Silence)))
		askEnd(t, r, ada, done, 2)
		ended(t, r, ada, find(t, r, ada, done).ID, 2)
		resumed := key("resumed")
		receive(t, r, grace, turn(resumed, 2, 9, toolsProject, now.Add(-4*session.Silence)))
		ended(t, r, grace, find(t, r, grace, resumed).ID, 1)

		want := []records.Job{
			{Person: grace, ID: find(t, r, grace, resumed).ID},
			{Person: ada, ID: find(t, r, ada, silent).ID},
			{Person: ada, ID: find(t, r, ada, asked).ID},
		}
		read(t, r, func(ctx context.Context, tx store.Tx) {
			due, err := r.Sessions(tx).Due(ctx, now, 10)
			require.NoError(t, err)
			assert.Equal(t, want, due)
			due, err = r.Sessions(tx).Due(ctx, now, 2)
			require.NoError(t, err)
			assert.Equal(t, want[:2], due)
		})
	})

	t.Run("leaves out the ends the work in the background set aside", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		now := at.Add(10 * time.Hour)
		receive(t, r, ada, turn(first, 1, 7, goProject, now.Add(-2*session.Silence)))
		receive(t, r, ada, turn(second, 1, 7, goProject, now.Add(-session.Silence)))
		aside := records.Job{Person: ada, ID: find(t, r, ada, first).ID}
		kept := records.Job{Person: ada, ID: find(t, r, ada, second).ID}

		r.SetAside(t, session.WorkName, aside.Key())
		r.SetAside(t, "journal.write", kept.Key())

		read(t, r, func(ctx context.Context, tx store.Tx) {
			due, err := r.Sessions(tx).Due(ctx, now, 10)
			require.NoError(t, err)
			assert.Equal(t, []records.Job{kept}, due)
		})
	})
}

func runSummaries(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()

	t.Run("adds a summary with an id of the sequence, read back by its id", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		s := session.Summary{
			Session: first, Machine: 7, Project: goProject, Text: "Moved the parser to a package.",
			CreatedAt: at.In(time.FixedZone("UTC-5", -5*3600)),
		}

		id := addSummary(t, r, ada, s)

		s.ID, s.CreatedAt = id, at
		read(t, r, func(ctx context.Context, tx store.Tx) {
			kind, err := tx.IDs().Kind(ctx, ada, id)
			require.NoError(t, err)
			assert.Equal(t, store.KindSessionSummary, kind)
			got, err := r.Summaries(tx).Get(ctx, ada, []int64{id})
			require.NoError(t, err)
			assert.Equal(t, []session.Summary{s}, got)
		})
	})

	t.Run("refuses a summary that comes with an id", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := r.Summaries(tx).Add(ctx, ada, session.Summary{ID: 12, Text: "Given."})
			return err
		})

		require.ErrorIs(t, err, records.ErrIDGiven)
	})

	t.Run("keeps a summary restored without its session, machine or project", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		s := session.Summary{Text: "Restored.", CreatedAt: at}

		s.ID = addSummary(t, r, ada, s)

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Summaries(tx).Get(ctx, ada, []int64{s.ID})
			require.NoError(t, err)
			assert.Equal(t, []session.Summary{s}, got)
		})
	})

	t.Run("reads the summaries of the person alone", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		adas := addSummary(t, r, ada, session.Summary{Session: first, Text: "Ada's.", CreatedAt: at})
		graces := addSummary(t, r, grace, session.Summary{Session: first, Text: "Grace's.", CreatedAt: at})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Summaries(tx).Get(ctx, ada, []int64{graces, adas, graces + 100})
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, adas, got[0].ID)
			got, err = r.Summaries(tx).Get(ctx, ada, nil)
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	})

	t.Run("gives the latest summary of a session", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		read(t, r, func(ctx context.Context, tx store.Tx) {
			_, found, err := r.Summaries(tx).Latest(ctx, ada, first)
			require.NoError(t, err)
			assert.False(t, found)
		})
		addSummary(t, r, ada, session.Summary{Session: first, Text: "Earlier.", CreatedAt: at})
		latest := addSummary(t, r, ada, session.Summary{Session: first, Text: "Later.", CreatedAt: at.Add(time.Hour)})
		addSummary(t, r, ada, session.Summary{Session: second, Text: "Other.", CreatedAt: at.Add(2 * time.Hour)})
		addSummary(t, r, grace, session.Summary{Session: first, Text: "Grace's.", CreatedAt: at.Add(2 * time.Hour)})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, found, err := r.Summaries(tx).Latest(ctx, ada, first)
			require.NoError(t, err)
			require.True(t, found)
			assert.Equal(t, latest, got.ID)
			assert.Equal(t, "Later.", got.Text)
		})
	})

	t.Run("finds the summaries of sessions", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		one := addSummary(t, r, ada, session.Summary{Session: first, Text: "One.", CreatedAt: at})
		two := addSummary(t, r, ada, session.Summary{Session: first, Text: "Two.", CreatedAt: at})
		other := addSummary(t, r, ada, session.Summary{Session: second, Text: "Other.", CreatedAt: at})
		addSummary(t, r, ada, session.Summary{Session: key("third"), Text: "Third.", CreatedAt: at})
		addSummary(t, r, grace, session.Summary{Session: first, Text: "Grace's.", CreatedAt: at})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			ids, err := r.Summaries(tx).OfSessions(ctx, ada, []records.SessionKey{first, second})
			require.NoError(t, err)
			assert.ElementsMatch(t, []int64{one, two, other}, ids)
			ids, err = r.Summaries(tx).OfSessions(ctx, ada, nil)
			require.NoError(t, err)
			assert.Empty(t, ids)
		})
	})

	t.Run("finds a summary by its project, its date and its text", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		id := addSummary(t, r, ada, session.Summary{Project: goProject, Text: "Found.", CreatedAt: at})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, ok, err := r.Summaries(tx).Find(ctx, ada, goProject.Key, at, "Found.")
			require.NoError(t, err)
			assert.True(t, ok)
			assert.Equal(t, id, got)
			for _, miss := range []struct {
				person int64
				key    string
				date   time.Time
				text   string
			}{
				{ada, toolsProject.Key, at, "Found."},
				{ada, goProject.Key, at.Add(time.Nanosecond), "Found."},
				{ada, goProject.Key, at, "found."},
				{grace, goProject.Key, at, "Found."},
			} {
				_, ok, err := r.Summaries(tx).Find(ctx, miss.person, miss.key, miss.date, miss.text)
				require.NoError(t, err)
				assert.False(t, ok, "%+v", miss)
			}
		})
	})

	t.Run("rewrites and deletes a summary of the person", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		s := session.Summary{Session: first, Machine: 7, Project: goProject, Text: "Before.", CreatedAt: at}
		s.ID = addSummary(t, r, ada, s)

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.ErrorIs(t, r.Summaries(tx).Update(ctx, grace, session.Summary{ID: s.ID, Text: "Theirs."}),
				records.ErrNotFound)
			require.NoError(t, r.Summaries(tx).Update(ctx, ada, session.Summary{ID: s.ID, Text: "After."}))
		})
		s.Text = "After."
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Summaries(tx).Get(ctx, ada, []int64{s.ID})
			require.NoError(t, err)
			assert.Equal(t, []session.Summary{s}, got, "a rewrite keeps everything but the text")
		})

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.ErrorIs(t, r.Summaries(tx).Delete(ctx, grace, s.ID), records.ErrNotFound)
			require.NoError(t, r.Summaries(tx).Delete(ctx, ada, s.ID))
			require.ErrorIs(t, r.Summaries(tx).Delete(ctx, ada, s.ID), records.ErrNotFound)
			require.ErrorIs(t, r.Summaries(tx).Update(ctx, ada, s), records.ErrNotFound)
		})
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Summaries(tx).Get(ctx, ada, []int64{s.ID})
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	})
}

func runThreads(t *testing.T, open func(t *testing.T) Repositories) {
	t.Helper()

	t.Run("adds an open thread with an id of the sequence, read back by its id", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")
		th := session.Thread{
			Session: first, Machine: 7, Project: goProject, Subject: "Pairing",
			Text: "The join step fails behind the proxy.", CreatedAt: at.In(time.FixedZone("UTC+1", 3600)),
		}

		id := addThread(t, r, ada, th)

		th.ID, th.CreatedAt = id, at
		read(t, r, func(ctx context.Context, tx store.Tx) {
			kind, err := tx.IDs().Kind(ctx, ada, id)
			require.NoError(t, err)
			assert.Equal(t, store.KindThread, kind)
			got, err := r.Threads(tx).Get(ctx, ada, []int64{id})
			require.NoError(t, err)
			assert.Equal(t, []session.Thread{th}, got)
		})
	})

	t.Run("refuses a thread that comes with an id", func(t *testing.T) {
		r := open(t)
		ada := r.AddPerson(t, "ada")

		err := r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			_, err := r.Threads(tx).Add(ctx, ada, session.Thread{ID: 12, Subject: "Given", Text: "Given."})
			return err
		})

		require.ErrorIs(t, err, records.ErrIDGiven)
	})

	t.Run("reads the threads of the person alone", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		adas := addThread(t, r, ada, session.Thread{Session: first, Subject: "Ada's", Text: "Ada's.", CreatedAt: at})
		graces := addThread(t, r, grace, session.Thread{Session: first, Subject: "Grace's", Text: "Grace's.", CreatedAt: at})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Threads(tx).Get(ctx, ada, []int64{graces, adas, graces + 100})
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.Equal(t, adas, got[0].ID)
		})
	})

	t.Run("gives the open threads of a project written since a time, the most recent first, up to a limit", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		thread := func(person int64, p project.Project, subject string, created time.Time) int64 {
			return addThread(t, r, person, session.Thread{
				Session: first, Project: p, Subject: subject, Text: subject + ".", CreatedAt: created,
			})
		}
		oldest := thread(ada, goProject, "Oldest", at)
		middle := thread(ada, goProject, "Middle", at.Add(time.Hour))
		latest := thread(ada, goProject, "Latest", at.Add(2*time.Hour))
		closed := thread(ada, goProject, "Closed", at.Add(3*time.Hour))
		thread(ada, toolsProject, "Tools", at.Add(time.Hour))
		outside := thread(ada, project.Project{}, "Outside", at.Add(time.Hour))
		thread(grace, goProject, "Grace's", at.Add(time.Hour))
		closeThreads(t, r, ada, []int64{closed}, second)

		read(t, r, func(ctx context.Context, tx store.Tx) {
			open := func(key string, since time.Time, limit int) []int64 {
				threads, err := r.Threads(tx).Open(ctx, ada, key, since, limit)
				require.NoError(t, err)
				ids := make([]int64, len(threads))
				for i, th := range threads {
					ids[i] = th.ID
				}
				return ids
			}
			assert.Equal(t, []int64{latest, middle, oldest}, open(goProject.Key, time.Time{}, 0))
			assert.Equal(t, []int64{latest, middle}, open(goProject.Key, at.Add(time.Hour), 0))
			assert.Equal(t, []int64{latest, middle}, open(goProject.Key, time.Time{}, 2))
			assert.Equal(t, []int64{latest}, open(goProject.Key, at.Add(time.Hour), 1))
			assert.Equal(t, []int64{outside}, open("", time.Time{}, 0))
			assert.Empty(t, open("github.com/golang/net", time.Time{}, 0))
		})
	})

	t.Run("closes the open threads of the person, and names the session that closed them", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		th := session.Thread{Session: first, Project: goProject, Subject: "Pairing", Text: "Pairing.", CreatedAt: at}
		th.ID = addThread(t, r, ada, th)
		graces := addThread(t, r, grace, session.Thread{Session: first, Subject: "Grace's", Text: "Grace's.", CreatedAt: at})

		closeThreads(t, r, ada, []int64{th.ID, graces, graces + 100}, second)
		closeThreads(t, r, ada, []int64{th.ID}, key("later"))
		closeThreads(t, r, ada, nil, key("later"))

		th.Closed, th.ClosedBy = true, second
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Threads(tx).Get(ctx, ada, []int64{th.ID})
			require.NoError(t, err)
			assert.Equal(t, []session.Thread{th}, got, "a thread closed already keeps the session that closed it")
			got, err = r.Threads(tx).Get(ctx, grace, []int64{graces})
			require.NoError(t, err)
			require.Len(t, got, 1)
			assert.False(t, got[0].Closed)
		})
	})

	t.Run("finds the threads of sessions", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		one := addThread(t, r, ada, session.Thread{Session: first, Subject: "One", Text: "One.", CreatedAt: at})
		other := addThread(t, r, ada, session.Thread{Session: second, Subject: "Other", Text: "Other.", CreatedAt: at})
		addThread(t, r, ada, session.Thread{Session: key("third"), Subject: "Third", Text: "Third.", CreatedAt: at})
		addThread(t, r, grace, session.Thread{Session: first, Subject: "Grace's", Text: "Grace's.", CreatedAt: at})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			ids, err := r.Threads(tx).OfSessions(ctx, ada, []records.SessionKey{first, second})
			require.NoError(t, err)
			assert.ElementsMatch(t, []int64{one, other}, ids)
		})
	})

	t.Run("finds a thread by its project, its date and its text", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		id := addThread(t, r, ada, session.Thread{Project: goProject, Subject: "Found", Text: "Found.", CreatedAt: at})

		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, ok, err := r.Threads(tx).Find(ctx, ada, goProject.Key, at, "Found.")
			require.NoError(t, err)
			assert.True(t, ok)
			assert.Equal(t, id, got)
			_, ok, err = r.Threads(tx).Find(ctx, ada, goProject.Key, at, "Found")
			require.NoError(t, err)
			assert.False(t, ok, "the text is looked for, not the subject")
			_, ok, err = r.Threads(tx).Find(ctx, grace, goProject.Key, at, "Found.")
			require.NoError(t, err)
			assert.False(t, ok)
		})
	})

	t.Run("rewrites and deletes a thread of the person", func(t *testing.T) {
		r := open(t)
		ada, grace := r.AddPerson(t, "ada"), r.AddPerson(t, "grace")
		th := session.Thread{Session: first, Machine: 7, Project: goProject, Subject: "Before", Text: "Before.", CreatedAt: at}
		th.ID = addThread(t, r, ada, th)

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.ErrorIs(t, r.Threads(tx).Update(ctx, grace, session.Thread{ID: th.ID, Subject: "Theirs", Text: "Theirs."}),
				records.ErrNotFound)
			require.NoError(t, r.Threads(tx).Update(ctx, ada, session.Thread{ID: th.ID, Subject: "After", Text: "After."}))
		})
		th.Subject, th.Text = "After", "After."
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Threads(tx).Get(ctx, ada, []int64{th.ID})
			require.NoError(t, err)
			assert.Equal(t, []session.Thread{th}, got, "a rewrite keeps everything but the subject and the text")
		})

		write(t, r, func(ctx context.Context, tx store.Tx) {
			require.ErrorIs(t, r.Threads(tx).Delete(ctx, grace, th.ID), records.ErrNotFound)
			require.NoError(t, r.Threads(tx).Delete(ctx, ada, th.ID))
			require.ErrorIs(t, r.Threads(tx).Delete(ctx, ada, th.ID), records.ErrNotFound)
			require.ErrorIs(t, r.Threads(tx).Update(ctx, ada, th), records.ErrNotFound)
		})
		read(t, r, func(ctx context.Context, tx store.Tx) {
			got, err := r.Threads(tx).Get(ctx, ada, []int64{th.ID})
			require.NoError(t, err)
			assert.Empty(t, got)
		})
	})
}

// key returns the key of a session of the tests named id.
func key(id string) records.SessionKey {
	return records.SessionKey{Agent: "claude-code", ID: id}
}

// turn returns the turn index of the session k, which machine sent from p and the server received
// at receivedAt.
func turn(k records.SessionKey, index int, machine int64, p project.Project, receivedAt time.Time) journal.Turn {
	return journal.Turn{Session: k, Index: index, Machine: machine, Project: p, ReceivedAt: receivedAt}
}

// write runs fn in a unit of work of r that must be kept.
func write(t *testing.T, r Repositories, fn func(ctx context.Context, tx store.Tx)) {
	t.Helper()
	require.NoError(t, r.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

// read runs fn in a unit of work of r that only reads.
func read(t *testing.T, r Repositories, fn func(ctx context.Context, tx store.Tx)) {
	t.Helper()
	require.NoError(t, r.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

func receive(t *testing.T, r Repositories, person int64, turn journal.Turn) bool {
	t.Helper()
	var received bool
	write(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		received, err = r.Sessions(tx).Receive(ctx, person, turn)
		require.NoError(t, err)
	})
	return received
}

func find(t *testing.T, r Repositories, person int64, k records.SessionKey) session.Session {
	t.Helper()
	var s session.Session
	read(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		s, err = r.Sessions(tx).Find(ctx, person, k)
		require.NoError(t, err)
	})
	return s
}

func askEnd(t *testing.T, r Repositories, person int64, k records.SessionKey, turnCount int) bool {
	t.Helper()
	var asked bool
	write(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		asked, err = r.Sessions(tx).AskEnd(ctx, person, k, turnCount)
		require.NoError(t, err)
	})
	return asked
}

func ended(t *testing.T, r Repositories, person, id int64, turns int) {
	t.Helper()
	write(t, r, func(ctx context.Context, tx store.Tx) {
		require.NoError(t, r.Sessions(tx).Ended(ctx, person, id, turns))
	})
}

func addSummary(t *testing.T, r Repositories, person int64, s session.Summary) int64 {
	t.Helper()
	var id int64
	write(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = r.Summaries(tx).Add(ctx, person, s)
		require.NoError(t, err)
	})
	assert.Positive(t, id)
	return id
}

func addThread(t *testing.T, r Repositories, person int64, th session.Thread) int64 {
	t.Helper()
	var id int64
	write(t, r, func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = r.Threads(tx).Add(ctx, person, th)
		require.NoError(t, err)
	})
	assert.Positive(t, id)
	return id
}

func closeThreads(t *testing.T, r Repositories, person int64, ids []int64, by records.SessionKey) {
	t.Helper()
	write(t, r, func(ctx context.Context, tx store.Tx) {
		require.NoError(t, r.Threads(tx).Close(ctx, person, ids, by))
	})
}
