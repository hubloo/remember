package api_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
	"github.com/hubloo/remember/pkg/version"
)

// listeners are the listeners the modules provide, as transport.Module receives them.
type listeners struct {
	fx.In

	All []transport.Listener `group:"listeners"`
}

// app returns the listeners api.Module provides with the socket, and the network when one is given,
// alongside the options of the modules of services.
func app(t *testing.T, network transport.Network, options ...fx.Option) []transport.Listener {
	t.Helper()
	var got listeners
	provided := []fx.Option{
		api.Module,
		fx.Supply(zerolog.Nop()),
		fx.Provide(fx.Annotate(func() transport.Transport { return mocks.NewTransport(t) }, fx.ResultTags(`name:"socket"`))),
		fx.Provide(func() transport.Sightings { return mocks.NewSightings(t) }),
		fx.Populate(&got),
	}
	if network != nil {
		provided = append(provided, fx.Provide(func() transport.Network { return network }))
	}
	fxtest.New(t, append(provided, options...)...).RequireStart().RequireStop()
	return got.All
}

func TestModuleServesTheVersionOfTheServerOnEveryListener(t *testing.T) {
	got := app(t, mocks.NewNetwork(t))

	require.Len(t, got, 2)
	build := version.Current()
	for _, l := range got {
		rec := serve(l.Handler, local, request(http.MethodGet, "/v1/version", ""))

		answer := &rememberv1.GetVersionResponse{}
		read(t, rec, answer)
		assert.Equal(t, build.Version, answer.GetVersion(), l.Name)
		assert.Equal(t, build.Commit, answer.GetCommit(), l.Name)
		assert.Equal(t, build.Go, answer.GetGo(), l.Name)
		assert.Equal(t, []string{"v1"}, answer.GetApiVersions(), l.Name)
		assert.Contains(t, rec.Body.String(), `"api_versions"`, "the names of the schema")
	}
}

func TestModuleProvidesTheSocketAloneWhileTheNetworkIsOff(t *testing.T) {
	got := app(t, nil)

	require.Len(t, got, 1)
	assert.Equal(t, "socket", got[0].Name)
}

// errForgotten is a sentinel of a service of the tests.
var errForgotten = errors.New("FORGOTTEN")

func TestModuleServesTheRoutesAndTheErrorsTheServicesGive(t *testing.T) {
	forget := func(context.Context, transport.Identity, *rememberv1.ForgetRequest) (*rememberv1.ForgetResponse, error) {
		return nil, errForgotten
	}

	got := app(t, mocks.NewNetwork(t),
		api.Routes(func() []api.Route { return []api.Route{api.Handle(http.MethodPost, "/v1/forget", forget)} }),
		api.Errors(api.ErrorCode{Err: errForgotten, Code: api.NotFound, Message: "the record is forgotten already"}),
		api.Errors(api.ErrorCode{Err: errNoRecall, Code: api.NotFound}),
	)

	for _, l := range got {
		rec := serve(l.Handler, laptop, request(http.MethodPost, "/v1/forget", `{"id":"88123"}`))

		assert.Equal(t, http.StatusNotFound, rec.Code, l.Name)
		assert.Equal(t, "the record is forgotten already", apiError(t, rec).GetMessage(), l.Name)
	}
}

func TestModuleRefusesToStartWithARouteItCannotServe(t *testing.T) {
	recap := func(context.Context, transport.Identity, *rememberv1.GetRecapRequest) (*rememberv1.GetRecapResponse, error) {
		return nil, nil
	}

	err := fx.New(
		api.Module,
		fx.Supply(zerolog.Nop()),
		fx.Provide(fx.Annotate(func() transport.Transport { return mocks.NewTransport(t) }, fx.ResultTags(`name:"socket"`))),
		fx.Provide(func() transport.Sightings { return mocks.NewSightings(t) }),
		api.Routes(func() []api.Route { return []api.Route{api.Handle(http.MethodGet, "/v1/recaps", recap)} }),
		fx.Invoke(func(listeners) {}),
		fx.NopLogger,
	).Err()

	require.ErrorContains(t, err, "which the schema serves on GET /v1/recap")
}
