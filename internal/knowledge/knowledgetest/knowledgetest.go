// Package knowledgetest is the contract every implementation of the repositories of the knowledge
// passes: knowledge.Facts, knowledge.Drafts and knowledge.Rewrites.
package knowledgetest

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/knowledge"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

var errFailure = errors.New("failure")

// Subject is the repositories under test, each bound to a unit of work of Store, which is new and
// empty but for two people it knows, Owner and Other. RunFacts reads Facts alone, RunDrafts Drafts,
// Rewrites and Ledger, RunRewrites Rewrites and Ledger.
type Subject struct {
	Store    store.Store
	Facts    store.Repository[knowledge.Facts]
	Drafts   store.Repository[knowledge.Drafts]
	Rewrites store.Repository[knowledge.Rewrites]
	// Ledger is the ledger of the runner of the work over the same database, where the contract
	// sets pieces of work aside.
	Ledger jobs.Ledger
	Owner  int64
	Other  int64
}

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	toolsRepo = project.Project{Key: "github.com/golang/tools", Organization: "github.com/golang", Name: "tools"}
	day       = time.Date(2026, 12, 3, 9, 30, 0, 123456789, time.UTC)
)

// fact returns a fact of the project level of goProject, active, without an id.
func fact(statement string, at time.Time) knowledge.Fact {
	return knowledge.Fact{
		Statement: statement,
		Place:     records.PlaceIn(records.LevelProject, goProject),
		Project:   goProject,
		Nature:    records.NatureHowItWorks,
		Origin:    records.OriginObserved,
		Why:       "It was seen in a session.",
		Sources:   []int64{91002, 91003},
		State:     records.StateActive,
		CreatedAt: at,
	}
}

// draft returns a draft of the organization level of goProject.
func draft(statement string) knowledge.Draft {
	return knowledge.Draft{
		Statement: statement,
		Place:     records.PlaceIn(records.LevelOrganization, goProject),
		Project:   goProject,
		Nature:    records.NatureRule,
		Origin:    records.OriginSaidByUser,
		Why:       "The user said so.",
		Sources:   []int64{91002},
		CreatedAt: day,
	}
}

// write runs fn in a unit of work of s that must be kept.
func write(t *testing.T, s Subject, fn func(ctx context.Context, tx store.Tx)) {
	t.Helper()
	require.NoError(t, s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		fn(ctx, tx)
		return nil
	}))
}

// addFact adds f for person and returns its id.
func addFact(t *testing.T, s Subject, person int64, f knowledge.Fact) int64 {
	t.Helper()
	var id int64
	write(t, s, func(ctx context.Context, tx store.Tx) {
		var err error
		id, err = s.Facts(tx).Add(ctx, person, f)
		require.NoError(t, err)
	})
	return id
}

// getFacts returns the facts of ids person holds.
func getFacts(t *testing.T, s Subject, person int64, ids ...int64) []knowledge.Fact {
	t.Helper()
	var got []knowledge.Fact
	require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
		var err error
		got, err = s.Facts(tx).Get(ctx, person, ids)
		return err
	}))
	return got
}

// getFact returns the fact id of person, which must hold it.
func getFact(t *testing.T, s Subject, person, id int64) knowledge.Fact {
	t.Helper()
	got := getFacts(t, s, person, id)
	require.Len(t, got, 1)
	return got[0]
}

// factError returns the error fn returns for the facts of s, in a unit of work then undone.
func factError(t *testing.T, s Subject, fn func(ctx context.Context, facts knowledge.Facts) error) error {
	t.Helper()
	var got error
	err := s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
		got = fn(ctx, s.Facts(tx))
		return errFailure
	})
	require.ErrorIs(t, err, errFailure)
	return got
}

// setAside has the ledger of s set the piece of work aside of work aside, and give retried a next
// try, which leaves it waiting, as does its setting aside by another work.
func setAside(t *testing.T, s Subject, work string, aside, retried records.Job) {
	t.Helper()
	now := time.Unix(1_800_000_000, 0).UTC()
	require.NoError(t, s.Ledger.Put(t.Context(), jobs.Attempts{
		Work: work, Key: aside.Key(), Count: jobs.MaxAttempts, Error: "MODEL_FAILED", NextAt: now, SetAsideAt: now,
	}))
	require.NoError(t, s.Ledger.Put(t.Context(), jobs.Attempts{
		Work: work, Key: retried.Key(), Count: 1, Error: "MODEL_FAILED", NextAt: now.Add(time.Hour),
	}))
	require.NoError(t, s.Ledger.Put(t.Context(), jobs.Attempts{
		Work: "another." + work, Key: retried.Key(), Count: jobs.MaxAttempts, Error: "MODEL_FAILED", NextAt: now,
		SetAsideAt: now,
	}))
}

func ids(facts []knowledge.Fact) []int64 {
	out := make([]int64, len(facts))
	for i, f := range facts {
		out[i] = f.ID
	}
	return out
}

// RunFacts runs the contract of knowledge.Facts against the subjects open returns, each one new.
func RunFacts(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	t.Run("adds a fact under an id of the sequence, and reads it back as written", func(t *testing.T) {
		s := open(t)
		f := fact("The tests of this repository run with make test.", day)
		f.Place = records.PlaceIn(records.LevelOrganization, goProject)
		f.State, f.ReplacedBy = records.StateReplaced, 88123

		id := addFact(t, s, s.Owner, f)

		assert.Positive(t, id)
		f.ID = id
		assert.Equal(t, f, getFact(t, s, s.Owner, id))
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			kind, err := tx.IDs().Kind(ctx, s.Owner, id)
			require.NoError(t, err)
			assert.Equal(t, store.KindFact, kind)
			return nil
		}))
	})

	t.Run("reads back a fact of the user level without a project, sources or why", func(t *testing.T) {
		s := open(t)
		f := knowledge.Fact{
			Statement: "Prefers small commits with a clear why.",
			Place:     records.Place{Level: records.LevelUser},
			Nature:    records.NaturePreference,
			Origin:    records.OriginSaidByUser,
			State:     records.StateActive,
			CreatedAt: day,
		}

		f.ID = addFact(t, s, s.Owner, f)

		assert.Equal(t, f, getFact(t, s, s.Owner, f.ID))
	})

	t.Run("refuses a fact that comes with an id", func(t *testing.T) {
		s := open(t)
		f := fact("The server listens on a Unix socket only.", day)
		f.ID = 42

		err := factError(t, s, func(ctx context.Context, facts knowledge.Facts) error {
			_, err := facts.Add(ctx, s.Owner, f)
			return err
		})

		require.ErrorIs(t, err, records.ErrIDGiven)
	})

	t.Run("keeps nothing of a unit of work undone", func(t *testing.T) {
		s := open(t)
		var id int64

		err := s.Store.WithTx(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			id, err = s.Facts(tx).Add(ctx, s.Owner, fact("The recap is built on request.", day))
			require.NoError(t, err)
			return errFailure
		})

		require.ErrorIs(t, err, errFailure)
		assert.Empty(t, getFacts(t, s, s.Owner, id))
	})

	t.Run("gets the facts of the person alone", func(t *testing.T) {
		s := open(t)
		first := addFact(t, s, s.Owner, fact("The journal is written by the strong model.", day))
		second := addFact(t, s, s.Owner, fact("The recall answers at once.", day))
		others := addFact(t, s, s.Other, fact("The recap has a budget of 8 KB.", day))

		got := getFacts(t, s, s.Owner, second, others, first, 999999)

		assert.ElementsMatch(t, []int64{first, second}, ids(got))
		assert.Empty(t, getFacts(t, s, s.Owner))
		assert.Empty(t, getFacts(t, s, s.Other, first))
	})

	t.Run("gives the active facts of a place by nature, the most recent first within one", func(t *testing.T) {
		s := open(t)
		at := func(statement string, nature records.Nature, hours int) knowledge.Fact {
			f := fact(statement, day.Add(time.Duration(hours)*time.Hour))
			f.Nature = nature
			return f
		}
		oldPitfall := addFact(t, s, s.Owner, at("An old pitfall.", records.NaturePitfall, 1))
		pointer := addFact(t, s, s.Owner, at("A pointer.", records.NaturePointer, 5))
		newPitfall := addFact(t, s, s.Owner, at("A new pitfall.", records.NaturePitfall, 3))
		rule := addFact(t, s, s.Owner, at("A rule.", records.NatureRule, 0))
		replaced := at("A replaced rule.", records.NatureRule, 9)
		replaced.State = records.StateReplaced
		addFact(t, s, s.Owner, replaced)
		contested := at("A contested rule.", records.NatureRule, 9)
		contested.State = records.StateContested
		addFact(t, s, s.Owner, contested)
		elsewhere := at("A rule of another project.", records.NatureRule, 9)
		elsewhere.Place, elsewhere.Project = records.PlaceIn(records.LevelProject, toolsRepo), toolsRepo
		addFact(t, s, s.Owner, elsewhere)
		addFact(t, s, s.Other, at("A rule of someone else.", records.NatureRule, 9))

		var got []knowledge.Fact
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			got, err = s.Facts(tx).Active(ctx, s.Owner, records.PlaceIn(records.LevelProject, goProject))
			return err
		}))

		assert.Equal(t, []int64{rule, newPitfall, oldPitfall, pointer}, ids(got))
	})

	t.Run("sets the state of a fact and the fact that replaced it", func(t *testing.T) {
		s := open(t)
		id := addFact(t, s, s.Owner, fact("The tests run with make test.", day))

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).SetState(ctx, s.Owner, id, records.StateReplaced, 88123))
		})
		got := getFact(t, s, s.Owner, id)
		assert.Equal(t, records.StateReplaced, got.State)
		assert.Equal(t, int64(88123), got.ReplacedBy)

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).SetState(ctx, s.Owner, id, records.StateContested, 0))
		})
		got = getFact(t, s, s.Owner, id)
		assert.Equal(t, records.StateContested, got.State)
		assert.Zero(t, got.ReplacedBy)
	})

	t.Run("changes no fact of another person", func(t *testing.T) {
		s := open(t)
		id := addFact(t, s, s.Owner, fact("The tests run with make test.", day))
		changes := map[string]func(ctx context.Context, facts knowledge.Facts) error{
			"set state": func(ctx context.Context, facts knowledge.Facts) error {
				return facts.SetState(ctx, s.Other, id, records.StateReplaced, 0)
			},
			"add sources": func(ctx context.Context, facts knowledge.Facts) error {
				return facts.AddSources(ctx, s.Other, id, []int64{1})
			},
			"update": func(ctx context.Context, facts knowledge.Facts) error {
				return facts.Update(ctx, s.Other, knowledge.Fact{ID: id, Statement: "Changed."})
			},
			"delete": func(ctx context.Context, facts knowledge.Facts) error {
				return facts.Delete(ctx, s.Other, id)
			},
		}
		for name, change := range changes {
			require.ErrorIs(t, factError(t, s, change), knowledge.ErrFactNotFound, name)
		}
		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).DropSource(ctx, s.Other, 91002))
			require.NoError(t, s.Facts(tx).ClearReplacedBy(ctx, s.Other, 0))
		})

		want := fact("The tests run with make test.", day)
		want.ID = id
		assert.Equal(t, want, getFact(t, s, s.Owner, id))
	})

	t.Run("adds the sources a fact does not have", func(t *testing.T) {
		s := open(t)
		id := addFact(t, s, s.Owner, fact("The tests run with make test.", day))

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).AddSources(ctx, s.Owner, id, []int64{91003, 91010, 91010}))
		})

		assert.Equal(t, []int64{91002, 91003, 91010}, getFact(t, s, s.Owner, id).Sources)
	})

	t.Run("finds the facts an entry is a source of, and drops it from them", func(t *testing.T) {
		s := open(t)
		both := addFact(t, s, s.Owner, fact("Both sources.", day))
		other := fact("Another source.", day)
		other.Sources = []int64{91003}
		another := addFact(t, s, s.Owner, other)
		alone := fact("This source alone.", day)
		alone.Sources = []int64{91002}
		single := addFact(t, s, s.Owner, alone)
		unsorted := fact("Sources in no order.", day)
		unsorted.Sources = []int64{91005, 91002, 91001}
		ordered := addFact(t, s, s.Owner, unsorted)
		someone := addFact(t, s, s.Other, fact("Someone else's.", day))

		var found []int64
		write(t, s, func(ctx context.Context, tx store.Tx) {
			var err error
			found, err = s.Facts(tx).SourcedBy(ctx, s.Owner, 91002)
			require.NoError(t, err)
			require.NoError(t, s.Facts(tx).DropSource(ctx, s.Owner, 91002))
		})

		assert.Equal(t, []int64{both, single, ordered}, found)
		assert.Equal(t, []int64{91003}, getFact(t, s, s.Owner, both).Sources)
		assert.Equal(t, []int64{91003}, getFact(t, s, s.Owner, another).Sources)
		assert.Empty(t, getFact(t, s, s.Owner, single).Sources)
		assert.Equal(t, []int64{91005, 91001}, getFact(t, s, s.Owner, ordered).Sources, "the others keep their order")
		assert.Equal(t, []int64{91002, 91003}, getFact(t, s, s.Other, someone).Sources)
		write(t, s, func(ctx context.Context, tx store.Tx) {
			left, err := s.Facts(tx).SourcedBy(ctx, s.Owner, 91002)
			require.NoError(t, err)
			assert.Empty(t, left)
		})
	})

	t.Run("clears the fact that replaced others once it is forgotten, and they stay replaced", func(t *testing.T) {
		s := open(t)
		replaced := fact("The tests ran with go test.", day)
		replaced.State, replaced.ReplacedBy = records.StateReplaced, 88123
		id := addFact(t, s, s.Owner, replaced)
		other := addFact(t, s, s.Other, replaced)

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).ClearReplacedBy(ctx, s.Owner, 88123))
		})

		got := getFact(t, s, s.Owner, id)
		assert.Equal(t, records.StateReplaced, got.State)
		assert.Zero(t, got.ReplacedBy)
		assert.Equal(t, int64(88123), getFact(t, s, s.Other, other).ReplacedBy)
	})

	t.Run("finds a fact by its project, its date and its statement", func(t *testing.T) {
		s := open(t)
		id := addFact(t, s, s.Owner, fact("The tests run with make test.", day))
		find := func(person int64, key string, at time.Time, statement string) (int64, bool) {
			t.Helper()
			var found int64
			var ok bool
			require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
				var err error
				found, ok, err = s.Facts(tx).Find(ctx, person, key, at, statement)
				return err
			}))
			return found, ok
		}

		found, ok := find(s.Owner, goProject.Key, day, "The tests run with make test.")
		assert.True(t, ok)
		assert.Equal(t, id, found)
		for _, missed := range []struct {
			person    int64
			key       string
			at        time.Time
			statement string
		}{
			{s.Other, goProject.Key, day, "The tests run with make test."},
			{s.Owner, toolsRepo.Key, day, "The tests run with make test."},
			{s.Owner, goProject.Key, day.Add(time.Nanosecond), "The tests run with make test."},
			{s.Owner, goProject.Key, day, "The tests run with go test."},
		} {
			_, ok := find(missed.person, missed.key, missed.at, missed.statement)
			assert.False(t, ok, missed)
		}
	})

	t.Run("rewrites the statement and the why of a fact, and nothing else", func(t *testing.T) {
		s := open(t)
		id := addFact(t, s, s.Owner, fact("The tests run with make test on the laptop.", day))

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).Update(ctx, s.Owner, knowledge.Fact{
				ID: id, Statement: "The tests run with make test.", Why: "", Nature: records.NaturePointer,
			}))
		})

		want := fact("The tests run with make test.", day)
		want.ID, want.Why = id, ""
		assert.Equal(t, want, getFact(t, s, s.Owner, id))
	})

	t.Run("deletes a fact, once", func(t *testing.T) {
		s := open(t)
		id := addFact(t, s, s.Owner, fact("The tests run with make test.", day))

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Facts(tx).Delete(ctx, s.Owner, id))
		})

		assert.Empty(t, getFacts(t, s, s.Owner, id))
		err := factError(t, s, func(ctx context.Context, facts knowledge.Facts) error {
			return facts.Delete(ctx, s.Owner, id)
		})
		require.ErrorIs(t, err, knowledge.ErrFactNotFound)
	})
}

// RunDrafts runs the contract of knowledge.Drafts against the subjects open returns, each one new.
func RunDrafts(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	addDraft := func(t *testing.T, s Subject, person int64, d knowledge.Draft) int64 {
		t.Helper()
		var id int64
		write(t, s, func(ctx context.Context, tx store.Tx) {
			var err error
			id, err = s.Drafts(tx).Add(ctx, person, d)
			require.NoError(t, err)
		})
		return id
	}
	getDraft := func(t *testing.T, s Subject, person, id int64) (knowledge.Draft, error) {
		t.Helper()
		var d knowledge.Draft
		var got error
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			d, got = s.Drafts(tx).Get(ctx, person, id)
			return nil
		}))
		return d, got
	}

	t.Run("keeps a draft and reads it back as added", func(t *testing.T) {
		s := open(t)
		d := draft("Every repository of the organization signs its commits.")

		id := addDraft(t, s, s.Owner, d)

		assert.Positive(t, id)
		got, err := getDraft(t, s, s.Owner, id)
		require.NoError(t, err)
		d.ID = id
		assert.Equal(t, d, got)
	})

	t.Run("gives no draft of another person", func(t *testing.T) {
		s := open(t)
		id := addDraft(t, s, s.Owner, draft("Every repository signs its commits."))

		_, err := getDraft(t, s, s.Other, id)

		require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
	})

	t.Run("finds the drafts an entry is a source of, those of the person alone", func(t *testing.T) {
		s := open(t)
		alone := addDraft(t, s, s.Owner, draft("This source alone."))
		other := draft("Another source.")
		other.Sources = []int64{91003}
		addDraft(t, s, s.Owner, other)
		both := draft("Both sources.")
		both.Sources = []int64{91003, 91002}
		withBoth := addDraft(t, s, s.Owner, both)
		addDraft(t, s, s.Other, draft("Someone else's."))

		var found []int64
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			found, err = s.Drafts(tx).SourcedBy(ctx, s.Owner, 91002)
			return err
		}))

		assert.Equal(t, []int64{alone, withBoth}, found)
	})

	t.Run("rewrites the statement and the why of a draft, and nothing else", func(t *testing.T) {
		s := open(t)
		id := addDraft(t, s, s.Owner, draft("Every repository signs its commits with a key of the laptop."))

		var others error
		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Drafts(tx).Update(ctx, s.Owner, knowledge.Draft{
				ID: id, Statement: "Every repository signs its commits.", Nature: records.NaturePointer,
			}))
			others = s.Drafts(tx).Update(ctx, s.Other, knowledge.Draft{ID: id, Statement: "Theirs."})
		})

		require.ErrorIs(t, others, knowledge.ErrDraftNotFound)
		want := draft("Every repository signs its commits.")
		want.ID, want.Why = id, ""
		got, err := getDraft(t, s, s.Owner, id)
		require.NoError(t, err)
		assert.Equal(t, want, got)
	})

	t.Run("drops a forgotten entry from the sources of the drafts of the person", func(t *testing.T) {
		s := open(t)
		mine := addDraft(t, s, s.Owner, draft("Every repository signs its commits."))
		theirs := addDraft(t, s, s.Other, draft("Every repository signs its commits."))

		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Drafts(tx).DropSource(ctx, s.Owner, 91002))
		})

		d, err := getDraft(t, s, s.Owner, mine)
		require.NoError(t, err)
		assert.Empty(t, d.Sources)
		d, err = getDraft(t, s, s.Other, theirs)
		require.NoError(t, err)
		assert.Equal(t, []int64{91002}, d.Sources)
	})

	t.Run("deletes a draft once merged, once", func(t *testing.T) {
		s := open(t)
		id := addDraft(t, s, s.Owner, draft("Every repository signs its commits."))

		var again, others error
		write(t, s, func(ctx context.Context, tx store.Tx) {
			others = s.Drafts(tx).Delete(ctx, s.Other, id)
			require.NoError(t, s.Drafts(tx).Delete(ctx, s.Owner, id))
			again = s.Drafts(tx).Delete(ctx, s.Owner, id)
		})

		require.ErrorIs(t, others, knowledge.ErrDraftNotFound)
		require.ErrorIs(t, again, knowledge.ErrDraftNotFound)
		_, err := getDraft(t, s, s.Owner, id)
		require.ErrorIs(t, err, knowledge.ErrDraftNotFound)
	})

	t.Run("gives the drafts waiting of every person, the oldest first", func(t *testing.T) {
		s := open(t)
		first := addDraft(t, s, s.Owner, draft("First."))
		second := addDraft(t, s, s.Other, draft("Second."))
		merged := addDraft(t, s, s.Owner, draft("Merged."))
		third := addDraft(t, s, s.Owner, draft("Third."))
		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Drafts(tx).Delete(ctx, s.Owner, merged))
		})

		var all, two []records.Job
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			if all, err = s.Drafts(tx).Due(ctx, 10); err != nil {
				return err
			}
			two, err = s.Drafts(tx).Due(ctx, 2)
			return err
		}))

		want := []records.Job{{Person: s.Owner, ID: first}, {Person: s.Other, ID: second}, {Person: s.Owner, ID: third}}
		assert.Equal(t, want, all)
		assert.Equal(t, want[:2], two)
	})

	t.Run("leaves out the drafts set aside by the work in the background", func(t *testing.T) {
		s := open(t)
		aside := records.Job{Person: s.Owner, ID: addDraft(t, s, s.Owner, draft("Aside."))}
		retried := records.Job{Person: s.Other, ID: addDraft(t, s, s.Other, draft("Retried."))}
		setAside(t, s, knowledge.MergeWorkName, aside, retried)

		var due []records.Job
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			due, err = s.Drafts(tx).Due(ctx, 10)
			return err
		}))

		assert.Equal(t, []records.Job{retried}, due)
	})

	t.Run("leaves out the drafts a rewrite of their person holds", func(t *testing.T) {
		s := open(t)
		held := addDraft(t, s, s.Owner, draft("Held."))
		free := addDraft(t, s, s.Owner, draft("Free."))
		theirs := addDraft(t, s, s.Other, draft("Theirs."))
		write(t, s, func(ctx context.Context, tx store.Tx) {
			for person, drafts := range map[int64][]int64{s.Owner: {held}, s.Other: {free}} {
				_, err := s.Rewrites(tx).Add(ctx, person, knowledge.Rewrite{
					Forgotten: records.Text{ID: 91002, Kind: store.KindJournalEntry, Fields: map[string]string{}},
					Drafts:    drafts,
				})
				require.NoError(t, err)
			}
		})

		var due []records.Job
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			due, err = s.Drafts(tx).Due(ctx, 10)
			return err
		}))

		assert.Equal(t, []records.Job{{Person: s.Owner, ID: free}, {Person: s.Other, ID: theirs}}, due,
			"a rewrite holds the drafts of its person alone")
	})

	t.Run("gives a new row to each draft, never that of a draft merged", func(t *testing.T) {
		s := open(t)
		merged := addDraft(t, s, s.Owner, draft("Merged."))
		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Drafts(tx).Delete(ctx, s.Owner, merged))
		})

		assert.Greater(t, addDraft(t, s, s.Owner, draft("Next.")), merged)
	})
}

// RunRewrites runs the contract of knowledge.Rewrites against the subjects open returns, each one
// new.
func RunRewrites(t *testing.T, open func(t *testing.T) Subject) {
	t.Helper()

	addRewrite := func(t *testing.T, s Subject, person int64, w knowledge.Rewrite) int64 {
		t.Helper()
		var id int64
		write(t, s, func(ctx context.Context, tx store.Tx) {
			var err error
			id, err = s.Rewrites(tx).Add(ctx, person, w)
			require.NoError(t, err)
		})
		return id
	}
	getRewrite := func(t *testing.T, s Subject, person, id int64) (knowledge.Rewrite, error) {
		t.Helper()
		var w knowledge.Rewrite
		var got error
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			w, got = s.Rewrites(tx).Get(ctx, person, id)
			return nil
		}))
		return w, got
	}
	rewrite := func() knowledge.Rewrite {
		return knowledge.Rewrite{
			Forgotten: records.Text{
				ID:      91002,
				Kind:    store.KindJournalEntry,
				Session: records.SessionKey{Agent: "claude-code", ID: "a1"},
				Fields:  map[string]string{records.FieldLine: "Moved the socket.", records.FieldWhy: "It was in /tmp."},
			},
			Records: []int64{88123, 91010},
			Drafts:  []int64{3, 7},
		}
	}
	holds := func(t *testing.T, s Subject, person, draft int64) bool {
		t.Helper()
		var held bool
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			held, err = s.Rewrites(tx).Holds(ctx, person, draft)
			return err
		}))
		return held
	}

	t.Run("keeps a rewrite and the text of its forgotten record, and reads them back", func(t *testing.T) {
		s := open(t)
		w := rewrite()

		id := addRewrite(t, s, s.Owner, w)

		assert.Positive(t, id)
		got, err := getRewrite(t, s, s.Owner, id)
		require.NoError(t, err)
		w.ID = id
		assert.Equal(t, w, got)
	})

	t.Run("reads back the rewrite of a fact, which has no session", func(t *testing.T) {
		s := open(t)
		w := knowledge.Rewrite{
			Forgotten: records.Text{ID: 88123, Kind: store.KindFact, Fields: map[string]string{records.FieldStatement: "A fact."}},
			Records:   []int64{91002},
		}

		w.ID = addRewrite(t, s, s.Owner, w)

		got, err := getRewrite(t, s, s.Owner, w.ID)
		require.NoError(t, err)
		assert.Equal(t, w, got)
	})

	t.Run("tells the drafts a rewrite of the person holds, until it is done", func(t *testing.T) {
		s := open(t)
		id := addRewrite(t, s, s.Owner, rewrite())

		assert.True(t, holds(t, s, s.Owner, 3))
		assert.True(t, holds(t, s, s.Owner, 7))
		assert.False(t, holds(t, s, s.Owner, 5))
		assert.False(t, holds(t, s, s.Other, 3), "a rewrite holds the drafts of its person alone")
		write(t, s, func(ctx context.Context, tx store.Tx) {
			require.NoError(t, s.Rewrites(tx).Delete(ctx, s.Owner, id))
		})
		assert.False(t, holds(t, s, s.Owner, 3))
	})

	t.Run("counts the misses of a rewrite, which it reads back", func(t *testing.T) {
		s := open(t)
		id := addRewrite(t, s, s.Owner, rewrite())

		var first, second int
		var others error
		write(t, s, func(ctx context.Context, tx store.Tx) {
			var err error
			first, err = s.Rewrites(tx).Miss(ctx, s.Owner, id)
			require.NoError(t, err)
			second, err = s.Rewrites(tx).Miss(ctx, s.Owner, id)
			require.NoError(t, err)
			_, others = s.Rewrites(tx).Miss(ctx, s.Other, id)
		})

		assert.Equal(t, 1, first)
		assert.Equal(t, 2, second)
		require.ErrorIs(t, others, knowledge.ErrRewriteNotFound)
		got, err := getRewrite(t, s, s.Owner, id)
		require.NoError(t, err)
		assert.Equal(t, 2, got.Misses)
	})

	t.Run("gives no rewrite of another person", func(t *testing.T) {
		s := open(t)
		id := addRewrite(t, s, s.Owner, rewrite())

		_, err := getRewrite(t, s, s.Other, id)

		require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
	})

	t.Run("deletes a rewrite and the text it kept, once", func(t *testing.T) {
		s := open(t)
		id := addRewrite(t, s, s.Owner, rewrite())

		var again, others error
		write(t, s, func(ctx context.Context, tx store.Tx) {
			others = s.Rewrites(tx).Delete(ctx, s.Other, id)
			require.NoError(t, s.Rewrites(tx).Delete(ctx, s.Owner, id))
			again = s.Rewrites(tx).Delete(ctx, s.Owner, id)
		})

		require.ErrorIs(t, others, knowledge.ErrRewriteNotFound)
		require.ErrorIs(t, again, knowledge.ErrRewriteNotFound)
		_, err := getRewrite(t, s, s.Owner, id)
		require.ErrorIs(t, err, knowledge.ErrRewriteNotFound)
	})

	t.Run("gives the rewrites waiting of every person, the oldest first", func(t *testing.T) {
		s := open(t)
		first := addRewrite(t, s, s.Other, rewrite())
		second := addRewrite(t, s, s.Owner, rewrite())

		var all, one []records.Job
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			if all, err = s.Rewrites(tx).Due(ctx, 10); err != nil {
				return err
			}
			one, err = s.Rewrites(tx).Due(ctx, 1)
			return err
		}))

		want := []records.Job{{Person: s.Other, ID: first}, {Person: s.Owner, ID: second}}
		assert.Equal(t, want, all)
		assert.Equal(t, want[:1], one)
	})

	t.Run("leaves out the rewrites set aside by the work in the background", func(t *testing.T) {
		s := open(t)
		aside := records.Job{Person: s.Owner, ID: addRewrite(t, s, s.Owner, rewrite())}
		retried := records.Job{Person: s.Other, ID: addRewrite(t, s, s.Other, rewrite())}
		setAside(t, s, knowledge.RewriteWorkName, aside, retried)

		var due []records.Job
		require.NoError(t, s.Store.Read(t.Context(), func(ctx context.Context, tx store.Tx) error {
			var err error
			due, err = s.Rewrites(tx).Due(ctx, 10)
			return err
		}))

		assert.Equal(t, []records.Job{retried}, due)
	})
}
