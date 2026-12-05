package records_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/records/mocks"
	"github.com/hubloo/remember/internal/store"
)

// The people of the tests.
const (
	owner int64 = 1
	other int64 = 2
)

var day = time.Date(2026, 11, 20, 9, 30, 0, 0, time.UTC)

func entry(text string) records.Restored {
	return records.Restored{
		Kind: store.KindJournalEntry, Project: goProject, CreatedAt: day, Text: text,
		Session: records.SessionKey{Agent: "claude-code", ID: "s1"}, Genre: records.GenreChange,
		Why: "The recap needed it.",
	}
}

func summary(text string) records.Restored {
	return records.Restored{Kind: store.KindSessionSummary, Project: goProject, CreatedAt: day.Add(time.Hour), Text: text}
}

func thread(text string) records.Restored {
	return records.Restored{Kind: store.KindThread, CreatedAt: day.Add(2 * time.Hour), Text: text}
}

func fact(text string) records.Restored {
	f := validFact()
	f.Text = text
	return f
}

// restored restores rs for person in m through the fake keepers of every kind.
func restored(t *testing.T, m *memory, person int64, rs ...records.Restored) []int64 {
	t.Helper()
	ids, err := records.NewRecords(m, allKeepers(t)).Restore(t.Context(), person, rs)
	require.NoError(t, err)
	require.Len(t, ids, len(rs))
	return ids
}

func TestGetReadsRecordsOfEveryKindInTheOrderAsked(t *testing.T) {
	m := newMemory()
	ids := restored(t, m, owner,
		entry("Added the recap of a project."),
		summary("Built the recap and its budget."),
		thread("The budget of the recap is not tested. It needs a test per section."),
		fact("The recap is built without a model."),
	)
	m.units = nil

	found, err := records.NewRecords(m, allKeepers(t)).Get(t.Context(), owner, []int64{ids[3], ids[0], ids[2], ids[1]})

	require.NoError(t, err)
	assert.Empty(t, found.NotFound)
	require.Len(t, found.Records, 4)
	for i, want := range []struct {
		id   int64
		kind store.Kind
		text string
	}{
		{ids[3], store.KindFact, "The recap is built without a model."},
		{ids[0], store.KindJournalEntry, "Added the recap of a project."},
		{ids[2], store.KindThread, "The budget of the recap is not tested. It needs a test per section."},
		{ids[1], store.KindSessionSummary, "Built the recap and its budget."},
	} {
		assert.Equal(t, want.id, found.Records[i].ID, i)
		assert.Equal(t, want.kind, found.Records[i].Kind, i)
		assert.Equal(t, want.text, found.Records[i].Text, i)
	}
	assert.Equal(t, []string{"read"}, m.units, "one unit of work that only reads")
}

func TestGetAnswersTheIdsOfOthersUnknownAndForgottenAlikeNotFound(t *testing.T) {
	m := newMemory()
	mine := restored(t, m, owner, fact("The tests run with the race detector."), entry("Removed a flaky test."))
	theirs := restored(t, m, other, fact("The person prefers tabs."))
	m.forget(mine[1])
	get := records.NewRecords(m, allKeepers(t)).Get

	found, err := get(t.Context(), owner, []int64{theirs[0], mine[0], 9999, mine[1], 0, -3})

	require.NoError(t, err)
	require.Len(t, found.Records, 1)
	assert.Equal(t, mine[0], found.Records[0].ID)
	assert.Equal(t, []int64{theirs[0], 9999, mine[1], 0, -3}, found.NotFound)

	found, err = get(t.Context(), other, []int64{mine[0]})

	require.NoError(t, err)
	assert.Equal(t, records.Found{NotFound: []int64{mine[0]}}, found)
}

func TestGetReadsAnIdAskedTwiceOnceAtItsFirstPlace(t *testing.T) {
	m := newMemory()
	ids := restored(t, m, owner, fact("The server listens on a Unix socket."), fact("The socket is 0600."))

	found, err := records.NewRecords(m, allKeepers(t)).Get(t.Context(), owner, []int64{ids[1], ids[0], ids[1], 404, ids[0], 404})

	require.NoError(t, err)
	require.Len(t, found.Records, 2)
	assert.Equal(t, ids[1], found.Records[0].ID)
	assert.Equal(t, ids[0], found.Records[1].ID)
	assert.Equal(t, []int64{404}, found.NotFound)
	assert.Equal(t, [][]int64{{ids[1], ids[0]}}, m.asked, "each kind asked once, each id once")
}

func TestGetAsksTheKeeperOfEachKindOnceForAllItsIds(t *testing.T) {
	m := newMemory()
	ids := restored(t, m, owner, fact("One."), entry("Two."), fact("Three."), entry("Four."))

	_, err := records.NewRecords(m, allKeepers(t)).Get(t.Context(), owner, ids)

	require.NoError(t, err)
	assert.Equal(t, [][]int64{{ids[0], ids[2]}, {ids[1], ids[3]}}, m.asked)
}

func TestGetAnswersTheIdsOfAKindNoDomainKeepsNotFound(t *testing.T) {
	m := newMemory()
	ids := restored(t, m, owner, fact("The journal keeps one entry per turn."))
	untended := m.give(owner, store.KindThread)
	keepers, err := records.NewKeepers([]records.KindKeeper{kindKeeper(store.KindFact)})
	require.NoError(t, err)

	found, err := records.NewRecords(m, keepers).Get(t.Context(), owner, []int64{untended, ids[0]})

	require.NoError(t, err)
	require.Len(t, found.Records, 1)
	assert.Equal(t, ids[0], found.Records[0].ID)
	assert.Equal(t, []int64{untended}, found.NotFound)
}

func TestGetReadsUpToItsLimit(t *testing.T) {
	m := newMemory()
	ids := make([]int64, records.GetLimit+1)
	for i := range ids {
		ids[i] = int64(i + 1)
	}
	get := records.NewRecords(m, allKeepers(t)).Get

	_, err := get(t.Context(), owner, ids)

	require.ErrorIs(t, err, records.ErrTooMany)
	assert.Empty(t, m.units, "nothing read")

	found, err := get(t.Context(), owner, ids[:records.GetLimit])

	require.NoError(t, err)
	assert.Len(t, found.NotFound, records.GetLimit)
}

func TestGetOfNoIdReadsNothing(t *testing.T) {
	m := newMemory()

	found, err := records.NewRecords(m, allKeepers(t)).Get(t.Context(), owner, nil)

	require.NoError(t, err)
	assert.Equal(t, records.Found{}, found)
	assert.Empty(t, m.units)
}

func TestGetFailsWithWhatItReads(t *testing.T) {
	cases := map[string]func(t *testing.T, m *memory, id int64) records.Records{
		"the unit of work": func(t *testing.T, m *memory, _ int64) records.Records {
			m.begin = errFailure
			return records.NewRecords(m, allKeepers(t))
		},
		"the sequence": func(t *testing.T, m *memory, _ int64) records.Records {
			m.kind = errFailure
			return records.NewRecords(m, allKeepers(t))
		},
		"the keepers": func(t *testing.T, m *memory, _ int64) records.Records {
			keepers := mocks.NewKeepers(t)
			keepers.EXPECT().Of(mock.Anything, store.KindFact).Return(nil, errFailure)
			return records.NewRecords(m, keepers)
		},
		"a keeper": func(t *testing.T, m *memory, id int64) records.Records {
			k := mocks.NewKeeper(t)
			k.EXPECT().Get(mock.Anything, owner, []int64{id}).Return(nil, errFailure)
			keepers, err := records.NewKeepers([]records.KindKeeper{
				{Kind: store.KindFact, Keeper: func(store.Tx) records.Keeper { return k }},
			})
			require.NoError(t, err)
			return records.NewRecords(m, keepers)
		},
	}
	for name, build := range cases {
		t.Run(name, func(t *testing.T) {
			m := newMemory()
			id := restored(t, m, owner, fact("The index follows its rows."))[0]

			_, err := build(t, m, id).Get(t.Context(), owner, []int64{id})

			require.ErrorIs(t, err, errFailure)
		})
	}
}
