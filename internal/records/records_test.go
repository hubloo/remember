package records_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	notes     = project.Project{Key: "folder:notes", Name: "notes"}
)

func TestAFactTakesThePlaceOfItsLevelInItsProject(t *testing.T) {
	cases := []struct {
		level   records.Level
		project project.Project
		want    records.Place
	}{
		{records.LevelUser, goProject, records.Place{Level: records.LevelUser}},
		{records.LevelOrganization, goProject, records.Place{Level: records.LevelOrganization, Key: "github.com/golang"}},
		{records.LevelProject, goProject, records.Place{Level: records.LevelProject, Key: "github.com/golang/go"}},
		{records.LevelOrganization, notes, records.Place{Level: records.LevelProject, Key: "folder:notes"}},
		{records.LevelProject, project.Project{}, records.Place{Level: records.LevelUser}},
		{records.LevelOrganization, project.Project{}, records.Place{Level: records.LevelUser}},
	}
	for _, c := range cases {
		assert.Equal(t, c.want, records.PlaceIn(c.level, c.project), "%s in %q", c.level, c.project.Key)
	}
}

func TestEachKindHasItsFieldsOfText(t *testing.T) {
	assert.Equal(t, []string{"line", "why"}, records.TextFields(store.KindJournalEntry))
	assert.Equal(t, []string{"text"}, records.TextFields(store.KindSessionSummary))
	assert.Equal(t, []string{"subject", "text"}, records.TextFields(store.KindThread))
	assert.Equal(t, []string{"statement", "why"}, records.TextFields(store.KindFact))
	assert.Empty(t, records.TextFields("person"))
}

func TestASessionKeyWithoutAgentOrIDNamesNoSession(t *testing.T) {
	assert.True(t, records.SessionKey{}.IsZero())
	assert.False(t, records.SessionKey{Agent: "claude-code", ID: "a1"}.IsZero())
}

func validFact() records.Restored {
	return records.Restored{
		Kind:      store.KindFact,
		Project:   goProject,
		Level:     records.LevelProject,
		CreatedAt: time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC),
		Text:      "The tests of this repository run with make test.",
		Nature:    records.NatureHowItWorks,
		Origin:    records.OriginObserved,
	}
}

func TestARestoredRecordIsValidWithTheFieldsOfItsKind(t *testing.T) {
	require.NoError(t, validFact().Validate())
	replaced := validFact()
	replaced.State, replaced.ReplacedByRef = records.StateReplaced, "newer"
	require.NoError(t, replaced.Validate())
	entry := records.Restored{
		Kind: store.KindJournalEntry, CreatedAt: time.Now(), Text: "Added the recap.", Genre: records.GenreChange,
	}
	require.NoError(t, entry.Validate())
	summary := records.Restored{Kind: store.KindSessionSummary, CreatedAt: time.Now(), Text: "Built the recap."}
	require.NoError(t, summary.Validate())
}

func TestARestoredRecordIsRefusedWithoutWhatItNeeds(t *testing.T) {
	cases := map[string]func(r *records.Restored){
		"kind":            func(r *records.Restored) { r.Kind = "person" },
		"date":            func(r *records.Restored) { r.CreatedAt = time.Time{} },
		"text":            func(r *records.Restored) { r.Text = "  " },
		"level":           func(r *records.Restored) { r.Level = "team" },
		"nature":          func(r *records.Restored) { r.Nature = "how it works" },
		"origin":          func(r *records.Restored) { r.Origin = "" },
		"state":           func(r *records.Restored) { r.State = "gone" },
		"replaced by ref": func(r *records.Restored) { r.ReplacedByRef = "newer" },
		"genre": func(r *records.Restored) {
			r.Kind = store.KindJournalEntry
			r.Genre = "chore"
		},
	}
	for name, change := range cases {
		r := validFact()
		change(&r)
		assert.ErrorIs(t, r.Validate(), records.ErrInvalidRestore, name)
	}
}

func TestTheKeyOfAJobReadsBack(t *testing.T) {
	job := records.Job{Person: 3, ID: 88123}
	assert.Equal(t, "3/88123", job.Key())
	got, err := records.ParseJob(job.Key())
	require.NoError(t, err)
	assert.Equal(t, job, got)
	for _, key := range []string{"", "3", "3/", "/4", "a/4", "3/b", "0/4", "3/-1"} {
		_, err := records.ParseJob(key)
		assert.ErrorIs(t, err, records.ErrInvalidJob, key)
	}
}

func TestAsKeeperAddsTheKeeperOfAKindToItsGroup(t *testing.T) {
	var got []records.KindKeeper
	app := fxtest.New(t,
		fx.Provide(records.AsKeeper(func() records.KindKeeper {
			return records.KindKeeper{Kind: store.KindFact}
		})),
		fx.Invoke(fx.Annotate(func(keepers []records.KindKeeper) { got = keepers }, fx.ParamTags(records.KeepersGroup))),
	)
	app.RequireStart().RequireStop()
	require.Len(t, got, 1)
	assert.Equal(t, store.KindFact, got[0].Kind)
}
