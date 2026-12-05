package search_test

import (
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

var (
	goProject = project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	tools     = project.Project{Key: "github.com/golang/tools", Organization: "github.com/golang", Name: "tools"}
	day       = time.Date(2026, 12, 3, 9, 30, 0, 0, time.UTC)
	session   = records.SessionKey{Agent: "claude-code", ID: "s1"}
)

func entry(p project.Project) search.Document {
	return search.Document{Kind: store.KindJournalEntry, Project: p.Key, Organization: p.Organization, Session: session, CreatedAt: day, Live: true}
}

func fact(level records.Level, p project.Project, state records.State) search.Document {
	org := p.Organization
	return search.Document{
		Kind: store.KindFact, Project: p.Key, Organization: org, Level: level, State: state,
		CreatedAt: day, Live: state.Live(),
	}
}

func TestTheCurrentScopeHoldsTheProjectItsOrganizationAndTheUser(t *testing.T) {
	f := search.Within(goProject)
	assert.True(t, f.Matches(entry(goProject)))
	assert.False(t, f.Matches(entry(tools)))
	assert.False(t, f.Matches(entry(project.Project{})))
	assert.True(t, f.Matches(fact(records.LevelUser, tools, records.StateActive)))
	assert.True(t, f.Matches(fact(records.LevelOrganization, tools, records.StateActive)))
	assert.True(t, f.Matches(fact(records.LevelProject, goProject, records.StateActive)))
	assert.False(t, f.Matches(fact(records.LevelProject, tools, records.StateActive)))
	assert.False(t, f.Matches(fact(records.LevelProject, goProject, records.StateContested)))
	closed := entry(goProject)
	closed.Live = false
	assert.False(t, f.Matches(closed))
}

func TestAScopeHoldsAFactWhereRecordsPlacesIt(t *testing.T) {
	notes := project.Project{Key: "folder:notes", Name: "notes"}
	inFolder := fact(records.LevelOrganization, notes, records.StateActive)
	outside := fact(records.LevelProject, project.Project{}, records.StateActive)

	assert.True(t, search.Within(notes).Matches(inFolder), "a fact of the organization written in a folder holds in it")
	assert.False(t, search.Within(goProject).Matches(inFolder))
	assert.False(t, search.Within(project.Project{}).Matches(inFolder))
	assert.True(t, search.Within(goProject).Matches(outside), "a fact written outside any project is the user's")
	assert.True(t, search.Within(notes).Matches(outside))
	assert.True(t, search.Within(goProject).Matches(fact("", goProject, records.StateActive)), "a fact of no level holds in its project")
}

func TestOutsideAnyProjectTheScopeHoldsWhatWasWrittenOutsideAndTheUser(t *testing.T) {
	f := search.Within(project.Project{})
	assert.True(t, f.Matches(entry(project.Project{})))
	assert.False(t, f.Matches(entry(goProject)))
	assert.True(t, f.Matches(fact(records.LevelUser, goProject, records.StateActive)))
	assert.False(t, f.Matches(fact(records.LevelOrganization, goProject, records.StateActive)))
}

func TestTheScopeAllHoldsEveryLiveRecord(t *testing.T) {
	f := search.Filter{All: true}
	assert.True(t, f.Matches(entry(tools)))
	assert.True(t, f.Matches(fact(records.LevelProject, tools, records.StateActive)))
	assert.False(t, f.Matches(fact(records.LevelProject, tools, records.StateReplaced)))
}

func TestTheRecallLeavesOutTheNewerAndTheRecentRecordsOfItsSession(t *testing.T) {
	f := search.Within(goProject)
	f.Before = day.Add(time.Hour)
	assert.True(t, f.Matches(entry(goProject)))
	f.Before = day
	assert.False(t, f.Matches(entry(goProject)))
	f.Before = time.Time{}
	f.Session, f.Since = session, day.Add(-time.Hour)
	assert.False(t, f.Matches(entry(goProject)))
	other := entry(goProject)
	other.Session = records.SessionKey{Agent: "claude-code", ID: "s2"}
	assert.True(t, f.Matches(other))
	f.Since = day.Add(time.Minute)
	assert.True(t, f.Matches(entry(goProject)))
}

func TestAPlaceHoldsItsFactsActiveOrContested(t *testing.T) {
	place := records.Place{Level: records.LevelOrganization, Key: "github.com/golang"}
	f := search.Filter{Place: &place}
	assert.True(t, f.Matches(fact(records.LevelOrganization, tools, records.StateActive)))
	assert.True(t, f.Matches(fact(records.LevelOrganization, goProject, records.StateContested)))
	assert.False(t, f.Matches(fact(records.LevelOrganization, goProject, records.StateReplaced)))
	assert.False(t, f.Matches(fact(records.LevelProject, goProject, records.StateActive)))
	assert.False(t, f.Matches(entry(goProject)))
}

func TestTheScopesParseBack(t *testing.T) {
	for _, s := range search.Scopes() {
		got, err := search.ParseScope(string(s))
		require.NoError(t, err)
		assert.Equal(t, s, got)
	}
	got, err := search.ParseScope("")
	require.NoError(t, err)
	assert.Equal(t, search.ScopeCurrent, got)
	_, err = search.ParseScope("CURRENT")
	assert.ErrorIs(t, err, search.ErrInvalidScope)
}
