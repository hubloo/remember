// Package apitest serves the routes of the services in their tests as the server serves them:
// api.Module and the modules of the test, on the listeners of the Unix socket and of the network,
// for the callers the tests choose.
package apitest

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"go.uber.org/fx"
	"go.uber.org/fx/fxtest"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

var (
	// Owner is a process of the server's own account, over the Unix socket: the owner, from the
	// server's own machine.
	Owner = transport.Identity{Kind: transport.KindLocal, Machine: transport.Machine{ID: 1, PersonID: 1}}
	// Laptop is a machine paired for another person, over the network.
	Laptop = transport.Identity{
		Kind: transport.KindMachine, Machine: transport.Machine{ID: 7, PersonID: 3}, Key: []byte("the key of the laptop"),
	}
	// Joiner is a machine joining with a pairing code, over the network, with the key it proved.
	Joiner = transport.Identity{Kind: transport.KindJoining, Key: []byte("the key of a machine joining")}
)

// The listeners a request reaches the API through.
const (
	// Socket is the listener of the Unix socket, for the server's own account.
	Socket = "socket"
	// Network is the listener of the network, for the paired machines.
	Network = "network"
	// Join is the join of the listener of the network, for the machines joining.
	Join = "join"
)

// Server is the API serving the routes of the modules of a test.
type Server struct {
	t         *testing.T
	listeners map[string]http.Handler
	logs      *bytes.Buffer
}

// listeners are the listeners the modules provide, as transport.Module receives them.
type listeners struct {
	fx.In

	All []transport.Listener `group:"listeners"`
}

// New starts api.Module with options, the modules of the services under test and what they take,
// on a socket and a network that the tests never reach: they hand requests to the handlers of
// their listeners. It stops the application when the test ends.
func New(t *testing.T, options ...fx.Option) *Server {
	t.Helper()
	s := &Server{t: t, logs: &bytes.Buffer{}}
	var got listeners
	app := fxtest.New(t, append([]fx.Option{
		fx.NopLogger,
		api.Module,
		fx.Supply(zerolog.New(s.logs).Level(zerolog.DebugLevel)),
		fx.Provide(fx.Annotate(func() transport.Transport { return mocks.NewTransport(t) }, fx.ResultTags(`name:"socket"`))),
		fx.Provide(func() transport.Network { return mocks.NewNetwork(t) }),
		// The tests hand their requests to the handlers of the listeners, past the transports
		// that tell the sightings.
		fx.Provide(func() transport.Sightings { return mocks.NewSightings(t) }),
		fx.Populate(&got),
	}, options...)...)
	app.RequireStart()
	t.Cleanup(app.RequireStop)
	s.listeners = map[string]http.Handler{}
	for _, l := range got.All {
		s.listeners[l.Name] = l.Handler
		if l.Join != nil {
			s.listeners[Join] = l.Join
		}
	}
	return s
}

// Do serves the request of method on target for the caller id on the listener it comes through:
// the socket for the server's own account, the network for a machine, its join for a machine
// joining. A body other than nil goes in JSON.
func (s *Server) Do(id transport.Identity, method, target string, body proto.Message) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.DoOn(listenerOf(id), id, method, target, body)
}

// DoOn is Do on the listener of the name listener, whoever the caller: what a transport that let
// the wrong caller through would hand the API.
func (s *Server) DoOn(listener string, id transport.Identity, method, target string, body proto.Message) *httptest.ResponseRecorder {
	s.t.Helper()
	var payload []byte
	if body != nil {
		var err error
		payload, err = protojson.Marshal(body)
		require.NoError(s.t, err)
	}
	r := httptest.NewRequestWithContext(s.t.Context(), method, target, bytes.NewReader(payload))
	if body != nil {
		r.Header.Set("Content-Type", api.ContentTypeJSON)
	}
	return s.serveOn(listener, id, r)
}

// Serve serves r for the caller id on the listener it comes through, as Do.
func (s *Server) Serve(id transport.Identity, r *http.Request) *httptest.ResponseRecorder {
	s.t.Helper()
	return s.serveOn(listenerOf(id), id, r)
}

// serveOn serves r for the caller id on the listener of the name listener.
func (s *Server) serveOn(listener string, id transport.Identity, r *http.Request) *httptest.ResponseRecorder {
	s.t.Helper()
	h := s.listeners[listener]
	require.NotNil(s.t, h, "the API has no listener %s", listener)
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r.WithContext(transport.WithIdentity(r.Context(), id)))
	return rec
}

// listenerOf returns the listener a request of id comes through.
func listenerOf(id transport.Identity) string {
	switch id.Kind {
	case transport.KindLocal:
		return Socket
	case transport.KindJoining:
		return Join
	case transport.KindMachine, transport.KindNone:
		return Network
	}
	return Network
}

// Logs returns what the API logged.
func (s *Server) Logs() string {
	return s.logs.String()
}

// Read reads a successful answer in JSON into msg.
func Read(t *testing.T, rec *httptest.ResponseRecorder, msg proto.Message) {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), msg), rec.Body.String())
}

// Failed checks that an answer failed with the status of code, and returns its Error.
func Failed(t *testing.T, rec *httptest.ResponseRecorder, code api.Code) *rememberv1.Error {
	t.Helper()
	require.Equal(t, code.Status(), rec.Code, rec.Body.String())
	got := &rememberv1.Error{}
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), got), rec.Body.String())
	require.Equal(t, string(code), got.GetCode(), got.GetMessage())
	return got
}
