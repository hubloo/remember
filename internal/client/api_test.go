package client_test

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/config"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	"github.com/hubloo/remember/internal/transport/unixsocket"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// errMissing is the sentinel of a domain of the tests, which the API answers NOT_FOUND.
var errMissing = errors.New("MISSING")

// apiServer is the API of the server on its socket and its network, through their transports: its
// routes answer what a test sets, and keep the request each read and who it came from; it keeps
// every request it was sent.
type apiServer struct {
	network *network

	mu     sync.Mutex
	answer proto.Message
	err    error
	read   proto.Message
	id     transport.Identity
	sent   []string
}

// newAPI serves the API on the socket of home and on a network of its own.
func newAPI(t *testing.T, home config.Home) *apiServer {
	t.Helper()
	s := &apiServer{}
	machines := mocks.NewMachines(t)
	machines.EXPECT().Local(mock.Anything).Return(transport.Machine{ID: 1, PersonID: 1}, nil).Maybe()
	socket := unixsocket.New(home.Socket(), machines)
	out, err := api.NewListeners(api.Params{
		Routes: s.routes(), Errors: []api.ErrorCode{{Err: errMissing, Code: api.NotFound}},
		Socket: socket, Network: mocks.NewNetwork(t), Log: zerolog.Nop(),
	})
	require.NoError(t, err)
	require.Len(t, out.Listeners, 2)
	ln, err := socket.Listen(t.Context())
	require.NoError(t, err)
	serve(t, ln, s.keep(transport.Handler(out.Listeners[0], zerolog.Nop())))
	l := out.Listeners[1]
	s.network = listen(t, transport.Listener{Handler: s.keep(l.Handler), Join: l.Join, Refuse: l.Refuse})
	return s
}

// keep returns next, which keeps the method and the path of each request.
func (s *apiServer) keep(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		s.sent = append(s.sent, r.Method+" "+r.URL.Path)
		s.mu.Unlock()
		next.ServeHTTP(w, r)
	})
}

// requests returns the method and the path of each request the API was sent, in turn.
func (s *apiServer) requests() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return slices.Clone(s.sent)
}

// routes are the routes of the schema, the version answering the versions of the API.
func (s *apiServer) routes() []api.Route {
	return []api.Route{
		api.Handle(http.MethodGet, "/v1/version", s.version),
		handle[*rememberv1.SubmitTurnsRequest, *rememberv1.SubmitTurnsResponse](s, http.MethodPost, "/v1/turns"),
		handle[*rememberv1.EndSessionRequest, *rememberv1.EndSessionResponse](s, http.MethodPost, "/v1/sessions/{session_id}/end"),
		handle[*rememberv1.StartRecallRequest, *rememberv1.StartRecallResponse](s, http.MethodPost, "/v1/recalls"),
		handle[*rememberv1.GetRecallRequest, *rememberv1.GetRecallResponse](s, http.MethodGet, "/v1/recalls/{session_id}/{turn_index}"),
		handle[*rememberv1.GetRecapRequest, *rememberv1.GetRecapResponse](s, http.MethodGet, "/v1/recap"),
		handle[*rememberv1.SearchRequest, *rememberv1.SearchResponse](s, http.MethodPost, "/v1/search"),
		handle[*rememberv1.GetRequest, *rememberv1.GetResponse](s, http.MethodPost, "/v1/get"),
		handle[*rememberv1.RememberRequest, *rememberv1.RememberResponse](s, http.MethodPost, "/v1/remember"),
		handle[*rememberv1.ForgetRequest, *rememberv1.ForgetResponse](s, http.MethodPost, "/v1/forget"),
		handle[*rememberv1.ListProjectsRequest, *rememberv1.ListProjectsResponse](s, http.MethodGet, "/v1/projects"),
		handle[*rememberv1.SetCredentialsRequest, *rememberv1.SetCredentialsResponse](s, http.MethodPut, "/v1/credentials/{type}"),
		handle[*rememberv1.RemoveCredentialsRequest, *rememberv1.RemoveCredentialsResponse](s, http.MethodDelete, "/v1/credentials/{type}"),
		handle[*rememberv1.ListCredentialsRequest, *rememberv1.ListCredentialsResponse](s, http.MethodGet, "/v1/credentials"),
		handle[*rememberv1.JoinRequest, *rememberv1.JoinResponse](s, http.MethodPost, "/v1/join"),
		handle[*rememberv1.CreatePairingRequest, *rememberv1.CreatePairingResponse](s, http.MethodPost, "/v1/admin/pairings"),
		handle[*rememberv1.ListPeopleRequest, *rememberv1.ListPeopleResponse](s, http.MethodGet, "/v1/admin/people"),
		handle[*rememberv1.RemoveMachineRequest, *rememberv1.RemoveMachineResponse](s, http.MethodDelete, "/v1/admin/machines/{machine_id}"),
		handle[*rememberv1.GetStatusRequest, *rememberv1.GetStatusResponse](s, http.MethodGet, "/v1/admin/status"),
		handle[*rememberv1.RestoreRequest, *rememberv1.RestoreResponse](s, http.MethodPost, "/v1/admin/restore"),
	}
}

// handle is the route of method and path, which keeps what it reads and answers what the test set.
func handle[Req, Resp proto.Message](s *apiServer, method, path string) api.Route {
	return api.Handle(method, path, func(_ context.Context, id transport.Identity, req Req) (Resp, error) {
		s.mu.Lock()
		defer s.mu.Unlock()
		s.read, s.id = req, id
		answer, _ := s.answer.(Resp)
		return answer, s.err
	})
}

// version answers the version the test set, or the versions of the API.
func (s *apiServer) version(context.Context, transport.Identity, *rememberv1.GetVersionRequest) (*rememberv1.GetVersionResponse, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if answer, ok := s.answer.(*rememberv1.GetVersionResponse); ok {
		return answer, nil
	}
	return &rememberv1.GetVersionResponse{Version: "1.2.3", ApiVersions: api.APIVersions}, nil
}

// answers sets what the routes answer, and forgets what they read.
func (s *apiServer) answers(answer proto.Message, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.answer, s.err, s.read, s.id = answer, err, nil, transport.Identity{}
}

// last returns the request a route read last, and who it came from.
func (s *apiServer) last() (proto.Message, transport.Identity) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.read, s.id
}

func TestTheServerServesTheAPIOfTheClient(t *testing.T) {
	assert.Contains(t, api.APIVersions, client.APIVersion)
}

func TestEveryRouteReachesTheAPIOverTheSocket(t *testing.T) {
	for codecName, codec := range codecs {
		home := newHome(t)
		s := newAPI(t, home)
		c, err := client.New(home, machineKeys(home), codec.options...)
		require.NoError(t, err)
		admin := newAdmin(t, home, codec.options...)
		for _, route := range routes() {
			t.Run(codecName+"/"+route.name, func(t *testing.T) {
				s.answers(route.answer, nil)

				got, err := route.call(t.Context(), c, admin)

				require.NoError(t, err)
				assertMessage(t, route.answer, got)
				if route.path == "/v1/version" {
					return
				}
				read, id := s.last()
				assertMessage(t, cmp.Or(route.request, route.fields), read)
				assert.Equal(t, transport.KindLocal, id.Kind)
			})
		}
	}
}

func TestTheRoutesOfAMachineReachTheAPIOverTheNetwork(t *testing.T) {
	home := newHome(t)
	s := newAPI(t, home)
	s.network.pairHome(t, home)
	c, err := client.New(home, machineKeys(home), client.WithProtobuf())
	require.NoError(t, err)
	for _, route := range routes() {
		if strings.HasPrefix(route.path, "/v1/admin/") {
			continue
		}
		t.Run(route.name, func(t *testing.T) {
			s.answers(route.answer, nil)

			got, err := route.call(t.Context(), c, newAdmin(t, home))

			require.NoError(t, err)
			assertMessage(t, route.answer, got)
			if route.path == "/v1/version" {
				return
			}
			read, id := s.last()
			assertMessage(t, cmp.Or(route.request, route.fields), read)
			assert.Equal(t, transport.KindMachine, id.Kind)
			assert.Equal(t, laptop, id.Machine)
		})
	}
}

func TestTheErrorsOfTheAPIReachTheClient(t *testing.T) {
	home := newHome(t)
	s := newAPI(t, home)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	s.answers(nil, fmt.Errorf("no record 4: %w", errMissing))
	_, missing := c.Forget(t.Context(), &rememberv1.ForgetRequest{Id: 4})
	s.answers(nil, errors.New("the database is gone"))
	_, failed := c.Forget(t.Context(), &rememberv1.ForgetRequest{Id: 4})
	s.answers(nil, nil)
	_, tooLarge := c.Remember(t.Context(), &rememberv1.RememberRequest{Statement: strings.Repeat("a", api.DefaultMaxBody)})

	require.ErrorIs(t, missing, client.ErrNotFound)
	apiErr, ok := errors.AsType[*client.Error](missing)
	require.True(t, ok)
	assert.Equal(t, client.Error{Status: http.StatusNotFound, Code: "NOT_FOUND", Message: "no record 4"}, *apiErr)
	require.ErrorIs(t, failed, client.ErrInternal)
	assert.NotContains(t, failed.Error(), "database")
	require.ErrorIs(t, tooLarge, client.ErrPayloadTooLarge)
}

func TestAMachineTheNetworkDoesNotKnowIsRefused(t *testing.T) {
	home := newHome(t)
	s := newAPI(t, home)
	s.network.pairHome(t, home)
	s.network.paired.Store(nil)
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)

	_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})

	require.ErrorIs(t, err, client.ErrUnauthenticated)
	require.NotErrorIs(t, err, client.ErrUnreachable)
	read, _ := s.last()
	assert.Nil(t, read)
}

func TestJoinReachesTheJoinOfTheAPI(t *testing.T) {
	home := newHome(t)
	s := newAPI(t, home)
	s.network.pending.Store(true)
	code := encodeCode(t, aCode(s.network.url, s.network.pin(t)))
	s.answers(&rememberv1.JoinResponse{
		Person:  &rememberv1.Person{Id: 1, Name: "ada"},
		Machine: &rememberv1.Machine{Id: 2, Name: "laptop", JoinedAt: timestamppb.New(joinedAt)},
	}, nil)

	got, err := client.Join(t.Context(), home, machineKeys(home), code, "laptop", client.WithProtobuf())

	require.NoError(t, err)
	assert.Equal(t, client.Machine{ID: 2, Name: "laptop"}, got.Machine)
	key, err := machineKeys(home).PublicKey(t.Context())
	require.NoError(t, err)
	read, id := s.last()
	assertMessage(t, &rememberv1.JoinRequest{CodeId: "code-1", Secret: secret, PublicKey: key, MachineName: "laptop"}, read)
	assert.Equal(t, transport.KindJoining, id.Kind)
	assert.Equal(t, key, id.Key)

	// The machine reaches the join alone until the server knows it.
	c, err := client.New(home, machineKeys(home))
	require.NoError(t, err)
	_, err = c.Search(t.Context(), &rememberv1.SearchRequest{Query: "queue"})
	require.ErrorIs(t, err, client.ErrUnauthenticated)

	// Without a code pending, a join is refused.
	s.network.pending.Store(false)
	_, err = client.Join(t.Context(), home, machineKeys(home), code, "laptop")
	require.ErrorIs(t, err, client.ErrPairingRefused)
}
