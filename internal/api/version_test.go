package api_test

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
)

// versionsHeader is the header every answer of the API names the versions it serves in.
const versionsHeader = "Remember-Api-Versions"

func TestEveryAnswerNamesTheVersionsOfTheAPI(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)
	failed := failing(t, errors.New("the database is gone"))
	_, all = newRoutes()
	limited := newServer(t, all)
	for range api.JoinLimit {
		serve(limited.join, joiner, request(http.MethodPost, "/v1/join", "{}"))
	}

	for name, answer := range map[string]struct {
		handler http.Handler
		id      transport.Identity
		request *http.Request
		status  int
	}{
		"a success on the socket":                     {s.socket, local, request(http.MethodGet, "/v1/recalls/s1/3", ""), http.StatusOK},
		"a success on the network":                    {s.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", ""), http.StatusOK},
		"a join":                                      {s.join, joiner, request(http.MethodPost, "/v1/join", "{}"), http.StatusOK},
		"a failure of the route":                      {failed.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", ""), http.StatusInternalServerError},
		"a body that does not read":                   {s.join, joiner, request(http.MethodPost, "/v1/join", "{"), http.StatusBadRequest},
		"a path no route serves":                      {s.socket, local, request(http.MethodGet, "/v1/nothing", ""), http.StatusNotFound},
		"a path outside the api":                      {s.network, laptop, request(http.MethodGet, "/", ""), http.StatusNotFound},
		"a method its route does not serve":           {s.socket, local, request(http.MethodPost, "/v1/recalls/s1/3", "{}"), http.StatusMethodNotAllowed},
		"the administration over the network":         {s.network, laptop, request(http.MethodGet, "/v1/admin/people", ""), http.StatusNotFound},
		"a machine joining asks another route":        {s.join, joiner, request(http.MethodGet, "/v1/recalls/s1/3", ""), http.StatusUnauthorized},
		"a caller the transport did not identify":     {s.network, transport.Identity{Kind: transport.KindMachine}, request(http.MethodGet, "/v1/recalls/s1/3", ""), http.StatusUnauthorized},
		"a machine paired already asks for a join":    {s.network, laptop, request(http.MethodPost, "/v1/join", "{}"), http.StatusUnauthorized},
		"a join without the key of a machine joining": {s.join, transport.Identity{Kind: transport.KindLocal}, request(http.MethodPost, "/v1/join", "{}"), http.StatusUnauthorized},
		"a body over the bound of its route":          {s.join, joiner, request(http.MethodPost, "/v1/join", strings.Repeat("a", 64<<10+1)), http.StatusRequestEntityTooLarge},
		"a join among too many":                       {limited.join, joiner, request(http.MethodPost, "/v1/join", "{}"), http.StatusTooManyRequests},
	} {
		rec := serve(answer.handler, answer.id, answer.request)

		assert.Equal(t, answer.status, rec.Code, name)
		assert.Equal(t, []string{"v1"}, rec.Header().Values(versionsHeader), name)
	}
}

func TestTheRefusalsOfTheTransportNameTheVersionsOfTheAPI(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)

	for _, reason := range []error{transport.ErrUnauthenticated, transport.ErrUnavailable} {
		rec := httptest.NewRecorder()
		s.refuse(rec, request(http.MethodGet, "/v1/recalls/s1/3", ""), reason)

		assert.Equal(t, []string{"v1"}, rec.Header().Values(versionsHeader), reason.Error())
	}
}

func TestARequestItsTransportCannotIdentifyNamesTheVersionsOfTheAPI(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)

	for reason, status := range map[error]int{
		transport.ErrUnauthenticated:              http.StatusUnauthorized,
		errors.New("the machines cannot be read"): http.StatusServiceUnavailable,
	} {
		refused := mocks.NewTransport(t)
		refused.EXPECT().Identify(mock.Anything).Return(transport.Identity{}, reason)
		h := transport.Handler(transport.Listener{Name: "network", Transport: refused, Handler: s.network, Refuse: s.refuse}, zerolog.Nop())

		rec := httptest.NewRecorder()
		h.ServeHTTP(rec, request(http.MethodGet, "/v1/recalls/s1/3", ""))

		assert.Equal(t, status, rec.Code, reason.Error())
		assert.Equal(t, []string{"v1"}, rec.Header().Values(versionsHeader), reason.Error())
	}
}

func TestTheVersionsOfTheAPIReachTheClientOverHTTP(t *testing.T) {
	_, route := recall()
	socket := mocks.NewTransport(t)
	socket.EXPECT().Identify(mock.Anything).Return(local, nil)
	out, err := api.NewListeners(api.Params{Routes: []api.Route{route}, Socket: socket, Log: zerolog.Nop()})
	require.NoError(t, err)
	srv := httptest.NewServer(transport.Handler(out.Listeners[0], zerolog.Nop()))
	defer srv.Close()

	for path, status := range map[string]int{"/v1/recalls/s1/3": http.StatusOK, "/v1/nothing": http.StatusNotFound} {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodGet, srv.URL+path, http.NoBody)
		require.NoError(t, err)
		resp, err := srv.Client().Do(r)
		require.NoError(t, err)
		_ = resp.Body.Close()

		assert.Equal(t, status, resp.StatusCode, path)
		assert.Equal(t, "v1", resp.Header.Get(versionsHeader), path)
	}
}

func TestTheVersionsOfTheAPINameEveryVersionTheServerServes(t *testing.T) {
	before := api.APIVersions
	api.APIVersions = []string{"v1", "v2"}
	t.Cleanup(func() { api.APIVersions = before })
	_, all := newRoutes()
	s := newServer(t, all)

	rec := serve(s.socket, local, request(http.MethodGet, "/v1/recalls/s1/3", ""))

	assert.Equal(t, "v1, v2", rec.Header().Get(versionsHeader))
}
