package api_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// routes are a route of each kind: of the machines, of the administration, the join.
type routes struct {
	recall *spy[*rememberv1.GetRecallRequest, *rememberv1.GetRecallResponse]
	people *spy[*rememberv1.ListPeopleRequest, *rememberv1.ListPeopleResponse]
	join   *spy[*rememberv1.JoinRequest, *rememberv1.JoinResponse]
}

func newRoutes() (routes, []api.Route) {
	r := routes{
		recall: &spy[*rememberv1.GetRecallRequest, *rememberv1.GetRecallResponse]{},
		people: &spy[*rememberv1.ListPeopleRequest, *rememberv1.ListPeopleResponse]{},
		join:   &spy[*rememberv1.JoinRequest, *rememberv1.JoinResponse]{},
	}
	return r, []api.Route{
		api.Handle(http.MethodGet, "/v1/recalls/{session_id}/{turn_index}", r.recall.handle),
		api.Handle(http.MethodGet, "/v1/admin/people", r.people.handle),
		api.Handle(http.MethodPost, "/v1/join", r.join.handle, api.MaxBody(64<<10)),
	}
}

func TestTheRoutesOfTheMachinesAreServedOnBothListeners(t *testing.T) {
	spies, all := newRoutes()
	s := newServer(t, all)

	for name, h := range map[string]struct {
		handler http.Handler
		id      transport.Identity
	}{"socket": {s.socket, local}, "network": {s.network, laptop}} {
		rec := serve(h.handler, h.id, request(http.MethodGet, "/v1/recalls/s1/3", ""))

		read(t, rec, &rememberv1.GetRecallResponse{})
		assert.Equal(t, h.id, spies.recall.id, name)
	}
	assert.Equal(t, 2, spies.recall.calls)
}

func TestTheAdministrationIsServedOnTheSocketAlone(t *testing.T) {
	spies, all := newRoutes()
	s := newServer(t, all)

	rec := serve(s.socket, local, request(http.MethodGet, "/v1/admin/people", ""))
	read(t, rec, &rememberv1.ListPeopleResponse{})

	rec = serve(s.network, laptop, request(http.MethodGet, "/v1/admin/people", ""))
	assert.Equal(t, http.StatusNotFound, rec.Code)
	assert.Equal(t, string(api.NotFound), apiError(t, rec).GetCode())
	assert.Equal(t, 1, spies.people.calls, "asked over the network, the administration is not found")
}

func TestTheJoinIsServedToTheMachinesJoiningAlone(t *testing.T) {
	spies, all := newRoutes()
	spies.join.answer = &rememberv1.JoinResponse{Machine: &rememberv1.Machine{Name: "laptop"}}
	s := newServer(t, all)

	rec := serve(s.join, joiner, request(http.MethodPost, "/v1/join", `{"code_id":"c1"}`))

	got := &rememberv1.JoinResponse{}
	read(t, rec, got)
	assert.Equal(t, "laptop", got.GetMachine().GetName())
	assert.Equal(t, "c1", spies.join.req.GetCodeId())
	assert.Equal(t, transport.Identity{Kind: transport.KindJoining, Key: joiner.Key}, spies.join.id,
		"the join is given the key the machine proved it holds")

	for name, h := range map[string]struct {
		handler http.Handler
		id      transport.Identity
		status  int
		code    api.Code
	}{
		"a paired machine":              {s.network, laptop, http.StatusUnauthorized, api.PairingRefused},
		"the socket, which never joins": {s.socket, local, http.StatusNotFound, api.NotFound},
	} {
		rec := serve(h.handler, h.id, request(http.MethodPost, "/v1/join", `{"code_id":"c2"}`))

		assert.Equal(t, h.status, rec.Code, name)
		assert.Equal(t, string(h.code), apiError(t, rec).GetCode(), name)
	}
	assert.Equal(t, 1, spies.join.calls)
}

func TestAMachineJoiningReachesNothingButTheJoin(t *testing.T) {
	spies, all := newRoutes()
	s := newServer(t, all)

	for _, r := range []*http.Request{
		request(http.MethodGet, "/v1/recalls/s1/3", ""),
		request(http.MethodGet, "/v1/admin/people", ""),
		request(http.MethodGet, "/v1/version", ""),
		request(http.MethodGet, "/nothing", ""),
	} {
		rec := serve(s.join, joiner, r)

		assert.Equal(t, http.StatusUnauthorized, rec.Code, r.URL.Path)
		assert.Equal(t, string(api.Unauthenticated), apiError(t, rec).GetCode())
		assert.Equal(t, "close", rec.Header().Get("Connection"))
	}

	rec := serve(s.network, joiner, request(http.MethodGet, "/v1/recalls/s1/3", ""))
	assert.Equal(t, http.StatusUnauthorized, rec.Code, "a machine joining is no one to the routes")
	assert.Zero(t, spies.recall.calls)
}

func TestARouteServesNoOneItsTransportDidNotIdentify(t *testing.T) {
	spies, all := newRoutes()
	s := newServer(t, all)

	for name, r := range map[string]*http.Request{
		"no identity":       request(http.MethodGet, "/v1/recalls/s1/3", ""),
		"a broken identity": request(http.MethodGet, "/v1/recalls/s1/3", "").WithContext(transport.WithIdentity(t.Context(), transport.Identity{Kind: transport.KindMachine})),
	} {
		rec := httptest.NewRecorder()
		s.network.ServeHTTP(rec, r)

		assert.Equal(t, http.StatusUnauthorized, rec.Code, name)
		assert.Equal(t, string(api.Unauthenticated), apiError(t, rec).GetCode(), name)
		assert.Equal(t, "close", rec.Header().Get("Connection"), name)
	}

	rec := httptest.NewRecorder()
	s.join.ServeHTTP(rec, request(http.MethodPost, "/v1/join", "{}"))
	assert.Equal(t, http.StatusUnauthorized, rec.Code)
	assert.Equal(t, string(api.PairingRefused), apiError(t, rec).GetCode())
	assert.Zero(t, spies.recall.calls+spies.join.calls)
}

func TestAPathNoRouteServesIsNotFound(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)

	rec := serve(s.socket, local, request(http.MethodGet, "/v1/nothing?secret=1", ""))

	assert.Equal(t, http.StatusNotFound, rec.Code)
	got := apiError(t, rec)
	assert.Equal(t, string(api.NotFound), got.GetCode())
	assert.NotContains(t, got.GetMessage(), "secret", "the answer never quotes the request")
}

func TestAMethodItsRouteDoesNotServeIsNotAllowed(t *testing.T) {
	spies, all := newRoutes()
	s := newServer(t, all)

	rec := serve(s.socket, local, request(http.MethodPost, "/v1/recalls/s1/3", "{}"))

	assert.Equal(t, http.StatusMethodNotAllowed, rec.Code)
	assert.Equal(t, string(api.MethodNotAllowed), apiError(t, rec).GetCode())
	assert.Equal(t, "GET", rec.Header().Get("Allow"))
	assert.Zero(t, spies.recall.calls)
}

func TestTheRefusalsOfTheTransportAreErrorsOfTheAPI(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)

	for name, refusal := range map[string]struct {
		request *http.Request
		reason  error
		status  int
		code    api.Code
	}{
		"no one":        {request(http.MethodGet, "/v1/version", ""), transport.ErrUnauthenticated, http.StatusUnauthorized, api.Unauthenticated},
		"cannot tell":   {request(http.MethodGet, "/v1/version", ""), transport.ErrUnavailable, http.StatusServiceUnavailable, api.Unavailable},
		"a join":        {request(http.MethodPost, "/v1/join", "{}"), transport.ErrUnauthenticated, http.StatusUnauthorized, api.PairingRefused},
		"a join, later": {request(http.MethodPost, "/v1/join", "{}"), transport.ErrUnavailable, http.StatusServiceUnavailable, api.Unavailable},
	} {
		rec := httptest.NewRecorder()
		s.refuse(rec, refusal.request, refusal.reason)

		assert.Equal(t, refusal.status, rec.Code, name)
		assert.Equal(t, string(refusal.code), apiError(t, rec).GetCode(), name)
	}
}

func TestEachListenerRefusesThroughItsTransport(t *testing.T) {
	_, all := newRoutes()
	s := newServer(t, all)
	refused := mocks.NewTransport(t)
	refused.EXPECT().Identify(mock.Anything).Return(transport.Identity{}, errors.New("the machines cannot be read"))
	h := transport.Handler(transport.Listener{Name: "network", Transport: refused, Handler: s.network, Refuse: s.refuse}, zerolog.Nop())

	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, request(http.MethodGet, "/v1/version", ""))

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, string(api.Unavailable), apiError(t, rec).GetCode())
	assert.Equal(t, "close", rec.Header().Get("Connection"))
}

func TestTheListenersOfAServerWithoutNetworkAreTheSocketAlone(t *testing.T) {
	out, err := api.NewListeners(api.Params{Socket: mocks.NewTransport(t), Log: zerolog.Nop()})

	require.NoError(t, err)
	require.Len(t, out.Listeners, 1)
	assert.Equal(t, "socket", out.Listeners[0].Name)
	assert.Nil(t, out.Listeners[0].Join)
	assert.NotNil(t, out.Listeners[0].Refuse)
}

func TestTheNetworkServesNoJoinWithoutItsRoute(t *testing.T) {
	out, err := api.NewListeners(api.Params{Socket: mocks.NewTransport(t), Network: mocks.NewNetwork(t), Log: zerolog.Nop()})

	require.NoError(t, err)
	require.Len(t, out.Listeners, 2)
	assert.Nil(t, out.Listeners[1].Join, "a machine joining is refused by its transport")
}

func TestBothListenersTellTheSightingsTheMachineOfTheirRequests(t *testing.T) {
	spies, all := newRoutes()
	spies.recall.answer = &rememberv1.GetRecallResponse{}
	socket, network := mocks.NewTransport(t), mocks.NewNetwork(t)
	socket.EXPECT().Identify(mock.Anything).Return(local, nil)
	network.EXPECT().Identify(mock.Anything).Return(laptop, nil)
	sightings := mocks.NewSightings(t)
	sightings.EXPECT().Seen(local.Machine).Once()
	sightings.EXPECT().Seen(laptop.Machine).Once()
	out, err := api.NewListeners(api.Params{Routes: all, Socket: socket, Network: network, Sightings: sightings, Log: zerolog.Nop()})
	require.NoError(t, err)
	require.Len(t, out.Listeners, 2)

	for _, l := range out.Listeners {
		rec := httptest.NewRecorder()
		transport.Handler(l, zerolog.Nop()).ServeHTTP(rec, request(http.MethodGet, "/v1/recalls/s1/3", ""))
		assert.Equal(t, http.StatusOK, rec.Code, l.Name)
	}
}

func TestTheWildcardsOfThePathAreFieldsOfTheRequest(t *testing.T) {
	spy, route := recall()
	s := newServer(t, []api.Route{route})

	rec := serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/s%2F1/3?turn_index=9&session_id=other", ""))

	read(t, rec, &rememberv1.GetRecallResponse{})
	assert.Equal(t, "s/1", spy.req.GetSessionId())
	assert.Equal(t, uint32(3), spy.req.GetTurnIndex(), "the path wins over the query")
}

func TestAFieldOfThePathWinsOverTheBody(t *testing.T) {
	spy := &spy[*rememberv1.EndSessionRequest, *rememberv1.EndSessionResponse]{}
	s := newServer(t, []api.Route{api.Handle(http.MethodPost, "/v1/sessions/{session_id}/end", spy.handle)})

	rec := serve(s.network, laptop, request(http.MethodPost, "/v1/sessions/s1/end?turn_count=9", `{"session_id":"other","turn_count":4}`))

	read(t, rec, &rememberv1.EndSessionResponse{})
	assert.Equal(t, "s1", spy.req.GetSessionId())
	assert.Equal(t, uint32(4), spy.req.GetTurnCount(), "a route with a body reads no query")
}

func TestTheQueryGivesTheFieldsOfARouteWithoutBody(t *testing.T) {
	spy := &spy[*rememberv1.GetRecapRequest, *rememberv1.GetRecapResponse]{}
	s := newServer(t, []api.Route{api.Handle(http.MethodGet, "/v1/recap", spy.handle)})

	rec := serve(s.network, laptop, request(http.MethodGet,
		"/v1/recap?project.key=github.com/golang/go&project.organization=github.com%2Fgolang&project.name=go&project.stars=3&later=1", ""))

	read(t, rec, &rememberv1.GetRecapResponse{})
	assert.True(t, proto.Equal(&rememberv1.ProjectRef{
		Key: "github.com/golang/go", Organization: "github.com/golang", Name: "go",
	}, spy.req.GetProject()), "the names a newer client adds are ignored")
}

func TestAFieldOfThePathOrTheQueryThatDoesNotReadIsInvalid(t *testing.T) {
	recap := &spy[*rememberv1.GetRecapRequest, *rememberv1.GetRecapResponse]{}
	recalls, route := recall()
	s := newServer(t, []api.Route{route, api.Handle(http.MethodGet, "/v1/recap", recap.handle)})

	for target, message := range map[string]string{
		"/v1/recalls/s1/secret":                 "the field turn_index is not a valid uint32",
		"/v1/recalls/s1/4294967296":             "the field turn_index is not a valid uint32",
		"/v1/recap?project.key=a&project.key=b": "the field project.key takes one value",
		"/v1/recap?project=secret":              "the field project holds no value given as text",
		"/v1/recap?project.key=%zz":             "the query does not read",
	} {
		rec := serve(s.network, laptop, request(http.MethodGet, target, ""))

		assert.Equal(t, http.StatusBadRequest, rec.Code, target)
		got := apiError(t, rec)
		assert.Equal(t, string(api.InvalidArgument), got.GetCode(), target)
		assert.Equal(t, message, got.GetMessage(), target)
	}
	assert.Zero(t, recalls.calls+recap.calls)
}

func TestARouteServesItsRequestWithinItsBound(t *testing.T) {
	search := &spy[*rememberv1.SearchRequest, *rememberv1.SearchResponse]{}
	submitted, route := turns(16)
	s := newServer(t, []api.Route{route, api.Handle(http.MethodPost, "/v1/search", search.handle)})
	body := func(size int) string {
		prefix, suffix := `{"query":"`, `"}`
		return prefix + strings.Repeat("a", size-len(prefix)-len(suffix)) + suffix
	}

	rec := serve(s.socket, local, request(http.MethodPost, "/v1/turns", `{"turns":[{"a":1}]}`))
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code)
	got := apiError(t, rec)
	assert.Equal(t, string(api.PayloadTooLarge), got.GetCode())
	assert.Equal(t, "the body holds 19 bytes, over the 16 of its route", got.GetMessage())
	assert.Zero(t, submitted.calls)

	rec = serve(s.socket, local, request(http.MethodPost, "/v1/search", body(api.DefaultMaxBody)))
	read(t, rec, &rememberv1.SearchResponse{})
	rec = serve(s.socket, local, request(http.MethodPost, "/v1/search", body(api.DefaultMaxBody+1)))
	assert.Equal(t, http.StatusRequestEntityTooLarge, rec.Code, "a route that does not say is bounded by default")
	assert.Equal(t, 1, search.calls)
}

func TestARouteRefusesABodyThatDoesNotRead(t *testing.T) {
	spy, route := turns(1 << 20)
	s := newServer(t, []api.Route{route})

	rec := serve(s.socket, local, request(http.MethodPost, "/v1/turns", `{"turns":"the secret message of the user"}`))

	assert.Equal(t, http.StatusBadRequest, rec.Code)
	got := apiError(t, rec)
	assert.Equal(t, string(api.InvalidArgument), got.GetCode())
	assert.Equal(t, "the body is not a remember.v1.SubmitTurnsRequest in JSON", got.GetMessage())
	assert.NotContains(t, s.logs.String(), "secret")
	assert.Zero(t, spy.calls)
}

func TestARouteAnswersInTheEncodingTheRequestAccepts(t *testing.T) {
	spy, route := recall()
	spy.answer = &rememberv1.GetRecallResponse{State: rememberv1.RecallState_RECALL_STATE_READY}
	s := newServer(t, []api.Route{route})

	rec := serve(s.socket, local, request(http.MethodGet, "/v1/recalls/s1/3", "", "Accept", api.ContentTypeProtobuf))

	assert.Equal(t, api.ContentTypeProtobuf, rec.Header().Get("Content-Type"))
	got := &rememberv1.GetRecallResponse{}
	require.NoError(t, proto.Unmarshal(rec.Body.Bytes(), got))
	assert.Equal(t, rememberv1.RecallState_RECALL_STATE_READY, got.GetState())
}

func TestANilAnswerIsAnEmptyOne(t *testing.T) {
	_, route := recall()
	s := newServer(t, []api.Route{route})

	rec := serve(s.socket, local, request(http.MethodGet, "/v1/recalls/s1/3", ""))

	got := &rememberv1.GetRecallResponse{}
	read(t, rec, got)
	assert.Contains(t, rec.Body.String(), `"state"`, "every field, set or not")
	assert.Equal(t, rememberv1.RecallState_RECALL_STATE_UNSPECIFIED, got.GetState())
}

// failing returns the listeners whose GET /v1/recalls answers err, given codes.
func failing(t *testing.T, err error, codes ...api.ErrorCode) *server {
	t.Helper()
	spy, route := recall()
	spy.err = err
	return newServer(t, []api.Route{route}, codes...)
}

func TestAnErrorOfADomainIsAnsweredWithTheCodeItGave(t *testing.T) {
	s := failing(t, fmt.Errorf("make a code: %w", errNetworkOff), api.ErrorCode{Err: errNetworkOff, Code: api.NetworkOff})

	rec := serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", ""))

	assert.Equal(t, http.StatusConflict, rec.Code)
	got := apiError(t, rec)
	assert.Equal(t, string(api.NetworkOff), got.GetCode())
	assert.Equal(t, "make a code", got.GetMessage())
	assert.NotContains(t, s.logs.String(), "serve a request", "an error of a domain is no failure of the server")
}

func TestAnErrorOfADomainNamesTheKindOfTheRecordARouteGaveIt(t *testing.T) {
	code := api.ErrorCode{Err: errNoRecall, Code: api.NotFound, Message: "no recall"}
	named := failing(t, &api.KindError{Kind: rememberv1.Kind_KIND_THREAD, Err: fmt.Errorf("read: %w", errNoRecall)}, code)
	plain := failing(t, fmt.Errorf("read: %w", errNoRecall), code)

	withKind := apiError(t, serve(named.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", "")))
	withoutKind := apiError(t, serve(plain.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", "")))

	assert.Equal(t, string(api.NotFound), withKind.GetCode())
	assert.Equal(t, "no recall", withKind.GetMessage())
	assert.Equal(t, rememberv1.Kind_KIND_THREAD, withKind.GetKind())
	assert.Equal(t, string(api.NotFound), withoutKind.GetCode())
	assert.Equal(t, rememberv1.Kind_KIND_UNSPECIFIED, withoutKind.GetKind())
}

func TestAnErrorNoDomainGaveIsInternalAndLogged(t *testing.T) {
	s := failing(t, fmt.Errorf("read the recall: %w", errNoRows), api.ErrorCode{Err: errNoRecall, Code: api.NotFound})

	rec := serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/the-secret-session/3?project=secret", ""))

	assert.Equal(t, http.StatusInternalServerError, rec.Code)
	got := apiError(t, rec)
	assert.Equal(t, string(api.Internal), got.GetCode())
	assert.Equal(t, "the server failed to answer", got.GetMessage(), "the answer says nothing of what failed")
	logs := s.logs.String()
	assert.Contains(t, logs, `"error":"read the recall: NO_ROWS"`)
	assert.Contains(t, logs, `"route":"/v1/recalls/{session_id}/{turn_index}"`)
	assert.NotContains(t, logs, "secret")
}

func TestAnErrorOfADomainAnsweredAsAProblemOfTheServerIsLogged(t *testing.T) {
	s := failing(t, fmt.Errorf("make a code: %w", errNoRows),
		api.ErrorCode{Err: errNoRows, Code: api.Unavailable, Message: "the server is starting"})

	rec := serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", ""))

	assert.Equal(t, http.StatusServiceUnavailable, rec.Code)
	assert.Equal(t, "the server is starting", apiError(t, rec).GetMessage())
	assert.Contains(t, s.logs.String(), `"error":"make a code: NO_ROWS"`)
}

func TestARequestWhoseCallerLeftIsAnsweredNothing(t *testing.T) {
	spy, route := recall()
	s := newServer(t, []api.Route{route})
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	spy.err = fmt.Errorf("read the recall: %w", context.Canceled)

	rec := serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", "").WithContext(ctx))

	assert.Equal(t, 499, rec.Code)
	assert.Empty(t, rec.Body.String())
	assert.Contains(t, s.logs.String(), "the caller left before its answer")

	spy.err = context.Canceled
	rec = serve(s.network, laptop, request(http.MethodGet, "/v1/recalls/s1/3", ""))
	assert.Equal(t, http.StatusInternalServerError, rec.Code, "a context of its own a route cancelled is a failure")
}

func TestTheListenersServeOverHTTP(t *testing.T) {
	spy, route := turns(1 << 10)
	socket := mocks.NewTransport(t)
	socket.EXPECT().Identify(mock.Anything).Return(local, nil)
	out, err := api.NewListeners(api.Params{Routes: []api.Route{route}, Socket: socket, Log: zerolog.Nop()})
	require.NoError(t, err)
	srv := httptest.NewServer(transport.Handler(out.Listeners[0], zerolog.Nop()))
	defer srv.Close()
	post := func(body io.Reader) *http.Response {
		r, err := http.NewRequestWithContext(t.Context(), http.MethodPost, srv.URL+"/v1/turns", body)
		require.NoError(t, err)
		resp, err := srv.Client().Do(r)
		require.NoError(t, err)
		t.Cleanup(func() { _ = resp.Body.Close() })
		return resp
	}

	resp := post(strings.NewReader(`{"turns":[{"session_id":"s1"}]}`))
	assert.Equal(t, http.StatusOK, resp.StatusCode)
	assert.Equal(t, "s1", spy.req.GetTurns()[0].GetSessionId())

	resp = post(io.MultiReader(strings.NewReader(`{"turns":[`), strings.NewReader(strings.Repeat(`{},`, 1<<10))))
	assert.Equal(t, http.StatusRequestEntityTooLarge, resp.StatusCode, "a body of no length, over its bound")
	assert.True(t, resp.Close, "the connection of a body read in part closes")
	assert.Equal(t, 1, spy.calls)
}
