package api_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// startWith returns why the listeners refuse to serve routes.
func startWith(t *testing.T, routes ...api.Route) error {
	t.Helper()
	_, err := api.NewListeners(api.Params{Routes: routes, Socket: mocks.NewTransport(t), Log: zerolog.Nop()})
	return err
}

func TestARouteServesTheRPCTheSchemaServesOnItsMethodAndPath(t *testing.T) {
	recallSpy, _ := recall()
	getRecall := recallSpy.handle
	recap := (&spy[*rememberv1.GetRecapRequest, *rememberv1.GetRecapResponse]{}).handle
	turnKey := func(context.Context, transport.Identity, *rememberv1.TurnKey) (*rememberv1.TurnKey, error) {
		return nil, nil
	}
	wrongAnswer := func(context.Context, transport.Identity, *rememberv1.GetRecallRequest) (*rememberv1.StartRecallResponse, error) {
		return nil, nil
	}

	for _, c := range []struct {
		route   api.Route
		refusal string
	}{
		{
			api.Handle(http.MethodOptions, "/v1/recalls/{session_id}/{turn_index}", getRecall),
			"the route OPTIONS /v1/recalls/{session_id}/{turn_index} has a method the API does not serve",
		},
		{
			api.Handle(http.MethodGet, "/v1/recalls/{session_id}/{turn_index}", getRecall, api.MaxBody(0)),
			"the route GET /v1/recalls/{session_id}/{turn_index} bounds its body at 0 bytes",
		},
		{
			api.Handle(http.MethodGet, "/v1/recalls/{session}/{turn_index}", getRecall),
			"the wildcard session of the route GET /v1/recalls/{session}/{turn_index} names no single value of remember.v1.GetRecallRequest",
		},
		{
			api.Handle(http.MethodGet, "/v1/recap/{project}", recap),
			"the wildcard project of the route GET /v1/recap/{project} names no single value of remember.v1.GetRecapRequest",
		},
		{
			api.Handle(http.MethodGet, "/v1/turn-keys", turnKey),
			"the route GET /v1/turn-keys: remember.v1.TurnKey is the request of no RPC of the schema",
		},
		{
			api.Handle(http.MethodGet, "/v1/recall/{session_id}/{turn_index}", getRecall),
			"the route GET /v1/recall/{session_id}/{turn_index} serves remember.v1.RecallService.GetRecall, " +
				"which the schema serves on GET /v1/recalls/{session_id}/{turn_index}",
		},
		{
			api.Handle(http.MethodPost, "/v1/recalls/{session_id}/{turn_index}", getRecall),
			"the route POST /v1/recalls/{session_id}/{turn_index} serves remember.v1.RecallService.GetRecall, " +
				"which the schema serves on GET /v1/recalls/{session_id}/{turn_index}",
		},
		{
			api.Handle(http.MethodGet, "/v1/recalls/{session_id}/{turn_index}", wrongAnswer),
			"the route GET /v1/recalls/{session_id}/{turn_index} answers remember.v1.StartRecallResponse, " +
				"where remember.v1.RecallService.GetRecall answers remember.v1.GetRecallResponse",
		},
		{api.Route{Method: http.MethodGet, Path: "/v1/version"}, "a route Handle did not make"},
	} {
		require.EqualError(t, startWith(t, c.route), c.refusal)
	}
}

func TestARouteIsServedOnce(t *testing.T) {
	_, route := recall()

	require.EqualError(t, startWith(t, route, route), "the route GET /v1/recalls/{session_id}/{turn_index} is given twice")
}

func TestTheMuxRefusesPathsItCannotOrder(t *testing.T) {
	_, err := api.Mux("/v1/{a}/x", "/v1/x/{b}")

	require.ErrorContains(t, err, "serve the routes")
}

func TestTheMuxServesEachPath(t *testing.T) {
	mux, err := api.Mux("/v1/{a}/x", "/v1/y")
	require.NoError(t, err)

	rec := serve(mux, local, request(http.MethodGet, "/v1/z/x", ""))

	assert.Equal(t, http.StatusNoContent, rec.Code)
}

func TestTheListenersRefuseAnErrorCodeTheyCannotAnswer(t *testing.T) {
	_, err := api.NewListeners(api.Params{
		Errors: []api.ErrorCode{{Err: errNoRecall, Code: "TEAPOT"}}, Socket: mocks.NewTransport(t), Log: zerolog.Nop(),
	})

	require.ErrorContains(t, err, `the sentinel "NO_RECALL" has the code "TEAPOT"`)
}
