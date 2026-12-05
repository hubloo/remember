package project_test

import (
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	projectapi "github.com/hubloo/remember/internal/api/project"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/search"
	searchmocks "github.com/hubloo/remember/internal/search/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// fixture is the API serving ProjectService on the mock of the index.
type fixture struct {
	*apitest.Server
	index *searchmocks.Index
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{index: searchmocks.NewIndex(t)}
	f.Server = apitest.New(t, projectapi.Module, fx.Provide(func() search.Index { return f.index }))
	return f
}

func TestListAnswersTheProjectsOfThePersonOfTheCaller(t *testing.T) {
	f := newFixture(t)
	golang := project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	notes := project.Project{Key: "folder:notes", Name: "notes"}
	f.index.EXPECT().Projects(mock.Anything, int64(3)).Return([]project.Project{golang, notes}, nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/projects", nil)

	answer := &rememberv1.ListProjectsResponse{}
	apitest.Read(t, rec, answer)
	require.Len(t, answer.GetProjects(), 2)
	assert.Equal(t, "github.com/golang/go", answer.GetProjects()[0].GetKey())
	assert.Equal(t, "github.com/golang", answer.GetProjects()[0].GetOrganization())
	assert.Equal(t, "go", answer.GetProjects()[0].GetName())
	assert.Equal(t, "folder:notes", answer.GetProjects()[1].GetKey())
	assert.Equal(t, "notes", answer.GetProjects()[1].GetName())
}

func TestListAnswersNoProjectForAPersonWithoutAny(t *testing.T) {
	f := newFixture(t)
	f.index.EXPECT().Projects(mock.Anything, int64(1)).Return(nil, nil).Once()

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/projects", nil)

	answer := &rememberv1.ListProjectsResponse{}
	apitest.Read(t, rec, answer)
	assert.Empty(t, answer.GetProjects())
}

func TestListFailsWithTheIndex(t *testing.T) {
	f := newFixture(t)
	f.index.EXPECT().Projects(mock.Anything, int64(3)).Return(nil, errors.New("the database is closed")).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/projects", nil)

	apitest.Failed(t, rec, api.Internal)
}
