package recap_test

import (
	"context"
	"net/http"
	"testing"
	"time"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	recapapi "github.com/hubloo/remember/internal/api/recap"
	"github.com/hubloo/remember/internal/project"
	"github.com/hubloo/remember/internal/recap"
	recapmocks "github.com/hubloo/remember/internal/recap/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// now is the time on the clock of the tests.
var now = time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC)

// fixture is the API serving RecapService on the mock of the builder and the clock of the tests.
type fixture struct {
	*apitest.Server
	builder *recapmocks.Builder
}

func newFixture(t *testing.T) *fixture {
	t.Helper()
	f := &fixture{builder: recapmocks.NewBuilder(t)}
	f.Server = apitest.New(t, api.Routes(func() []api.Route {
		return recapapi.RoutesAt(f.builder, func() time.Time { return now })
	}))
	return f
}

func TestGetBuildsTheRecapOfTheProjectOfTheQuery(t *testing.T) {
	f := newFixture(t)
	golang := project.Project{Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go"}
	f.builder.EXPECT().Build(mock.Anything, int64(3), golang).Return("# Memory (Remember)\n", nil).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet,
		"/v1/recap?project.key=github.com/golang/go&project.organization=github.com/golang&project.name=go", nil)

	answer := &rememberv1.GetRecapResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, "# Memory (Remember)\n", answer.GetText())
	assert.Equal(t, now, answer.GetBuiltAt().AsTime())
}

func TestGetBuildsTheRecapOfThePersonAloneOutsideAnyProject(t *testing.T) {
	f := newFixture(t)
	f.builder.EXPECT().Build(mock.Anything, int64(1), project.Project{}).Return("", nil).Once()

	rec := f.Do(apitest.Owner, http.MethodGet, "/v1/recap", nil)

	answer := &rememberv1.GetRecapResponse{}
	apitest.Read(t, rec, answer)
	assert.Empty(t, answer.GetText(), "the memory holds nothing for it")
	assert.Equal(t, now, answer.GetBuiltAt().AsTime())
}

func TestGetStampsTheRecapWhenItBeginsToBuildIt(t *testing.T) {
	builder := recapmocks.NewBuilder(t)
	clock := now
	s := apitest.New(t, api.Routes(func() []api.Route {
		return recapapi.RoutesAt(builder, func() time.Time { return clock })
	}))
	builder.EXPECT().Build(mock.Anything, int64(3), project.Project{}).RunAndReturn(func(context.Context, int64, project.Project) (string, error) {
		clock = clock.Add(time.Second)
		return "", nil
	}).Once()

	rec := s.Do(apitest.Laptop, http.MethodGet, "/v1/recap", nil)

	answer := &rememberv1.GetRecapResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, now, answer.GetBuiltAt().AsTime(), "the instant before it read the memory, which holds nothing forgotten before")
}

func TestGetFailsWhenTheBuilderFails(t *testing.T) {
	f := newFixture(t)
	f.builder.EXPECT().Build(mock.Anything, int64(3), mock.Anything).Return("", assert.AnError).Once()

	rec := f.Do(apitest.Laptop, http.MethodGet, "/v1/recap", nil)

	apitest.Failed(t, rec, api.Internal)
}

func TestModuleServesTheRecapOnTheClockOfTheServer(t *testing.T) {
	builder := recapmocks.NewBuilder(t)
	s := apitest.New(t, recapapi.Module, fx.Provide(func() recap.Builder { return builder }))
	builder.EXPECT().Build(mock.Anything, int64(3), project.Project{}).Return("", nil).Once()
	before := time.Now().Truncate(time.Second)

	rec := s.Do(apitest.Laptop, http.MethodGet, "/v1/recap", nil)

	answer := &rememberv1.GetRecapResponse{}
	apitest.Read(t, rec, answer)
	built := answer.GetBuiltAt().AsTime()
	assert.False(t, built.Before(before), "built at %s, asked at %s", built, before)
	assert.False(t, built.After(time.Now()))
}
