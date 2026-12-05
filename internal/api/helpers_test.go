package api_test

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/rs/zerolog"
	"github.com/stretchr/testify/require"
	"google.golang.org/protobuf/encoding/protojson"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/transport"
	"github.com/hubloo/remember/internal/transport/mocks"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

var (
	// local is a process of the server's own account, over the socket.
	local = transport.Identity{Kind: transport.KindLocal, Machine: transport.Machine{ID: 1, PersonID: 1}}
	// laptop is a paired machine of the owner.
	laptop = transport.Identity{Kind: transport.KindMachine, Machine: transport.Machine{ID: 2, PersonID: 1}, Key: []byte("the key of the laptop")}
	// joiner is a machine joining with a code.
	joiner = transport.Identity{Kind: transport.KindJoining, Key: []byte("the key of a new machine")}
)

// spy is a handler that keeps what it is given and answers answer, or err.
type spy[Req, Resp proto.Message] struct {
	calls  int
	id     transport.Identity
	req    Req
	answer Resp
	err    error
}

func (s *spy[Req, Resp]) handle(_ context.Context, id transport.Identity, req Req) (Resp, error) {
	s.calls++
	s.id, s.req = id, req
	return s.answer, s.err
}

// turns is POST /v1/turns, bounded at limit bytes.
func turns(limit int64) (*spy[*rememberv1.SubmitTurnsRequest, *rememberv1.SubmitTurnsResponse], api.Route) {
	s := &spy[*rememberv1.SubmitTurnsRequest, *rememberv1.SubmitTurnsResponse]{}
	return s, api.Handle(http.MethodPost, "/v1/turns", s.handle, api.MaxBody(limit))
}

// recall is GET /v1/recalls/{session_id}/{turn_index}.
func recall() (*spy[*rememberv1.GetRecallRequest, *rememberv1.GetRecallResponse], api.Route) {
	s := &spy[*rememberv1.GetRecallRequest, *rememberv1.GetRecallResponse]{}
	return s, api.Handle(http.MethodGet, "/v1/recalls/{session_id}/{turn_index}", s.handle)
}

// server is the listeners of a test: socket, network and its join, and what they log.
type server struct {
	socket, network, join http.Handler
	refuse                func(http.ResponseWriter, *http.Request, error)
	logs                  *syncBuffer
	clock                 *time.Time
}

// newServer returns the listeners serving routes, which answer the errors of codes.
func newServer(t *testing.T, routes []api.Route, codes ...api.ErrorCode) *server {
	t.Helper()
	s := &server{logs: &syncBuffer{}, clock: new(time.Date(2026, 12, 5, 9, 30, 0, 0, time.UTC))}
	out, err := api.NewListenersAt(api.Params{
		Routes: routes, Errors: codes,
		Socket: mocks.NewTransport(t), Network: mocks.NewNetwork(t),
		Log: zerolog.New(s.logs).Level(zerolog.DebugLevel),
	}, func() time.Time { return *s.clock })
	require.NoError(t, err)
	require.Len(t, out.Listeners, 2)
	socket, network := out.Listeners[0], out.Listeners[1]
	require.Equal(t, "socket", socket.Name)
	require.Equal(t, "network", network.Name)
	s.socket, s.network, s.join, s.refuse = socket.Handler, network.Handler, network.Join, network.Refuse
	return s
}

// serve serves r with h for the caller id, and returns the answer.
func serve(h http.Handler, id transport.Identity, r *http.Request) *httptest.ResponseRecorder {
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r.WithContext(transport.WithIdentity(r.Context(), id)))
	return rec
}

// apiError reads the Error of an answer in JSON.
func apiError(t *testing.T, rec *httptest.ResponseRecorder) *rememberv1.Error {
	t.Helper()
	require.Equal(t, api.ContentTypeJSON, rec.Header().Get("Content-Type"))
	got := &rememberv1.Error{}
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), got), rec.Body.String())
	return got
}

// read reads a successful answer in JSON into msg.
func read(t *testing.T, rec *httptest.ResponseRecorder, msg proto.Message) {
	t.Helper()
	require.Equal(t, http.StatusOK, rec.Code, rec.Body.String())
	require.Equal(t, api.ContentTypeJSON, rec.Header().Get("Content-Type"))
	require.NoError(t, protojson.Unmarshal(rec.Body.Bytes(), msg), rec.Body.String())
}
