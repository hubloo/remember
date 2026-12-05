package apitest_test

import (
	"context"
	"errors"
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/apitest"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// errForgotten is the sentinel of the service of the tests.
var errForgotten = errors.New("FORGOTTEN")

// forget answers the id it is given, for the person of the caller; errForgotten for 0.
func forget(_ context.Context, id transport.Identity, req *rememberv1.ForgetRequest) (*rememberv1.ForgetResponse, error) {
	if req.GetId() == 0 {
		return nil, errForgotten
	}
	return &rememberv1.ForgetResponse{Forgotten: req.GetId(), Rewritten: []uint64{uint64(id.Machine.PersonID)}}, nil
}

func newServer(t *testing.T) *apitest.Server {
	t.Helper()
	return apitest.New(t,
		api.Routes(func() []api.Route { return []api.Route{api.Handle(http.MethodPost, "/v1/forget", forget)} }),
		api.Errors(api.ErrorCode{Err: errForgotten, Code: api.NotFound, Message: "forgotten already"}),
	)
}

func TestDoServesEachCallerOnItsListener(t *testing.T) {
	s := newServer(t)

	for _, id := range []transport.Identity{apitest.Owner, apitest.Laptop} {
		rec := s.Do(id, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{Id: 88123})

		answer := &rememberv1.ForgetResponse{}
		apitest.Read(t, rec, answer)
		assert.Equal(t, uint64(88123), answer.GetForgotten())
		assert.Equal(t, []uint64{uint64(id.Machine.PersonID)}, answer.GetRewritten())
	}
}

func TestFailedReadsTheErrorOfAnAnswer(t *testing.T) {
	s := newServer(t)

	rec := s.Do(apitest.Laptop, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{})

	assert.Equal(t, "forgotten already", apitest.Failed(t, rec, api.NotFound).GetMessage())
	assert.Contains(t, s.Logs(), `"status":404`)
}

func TestDoSendsNoBodyForNone(t *testing.T) {
	s := newServer(t)

	rec := s.Do(apitest.Laptop, http.MethodGet, "/v1/version", nil)

	apitest.Read(t, rec, &rememberv1.GetVersionResponse{})
}

func TestDoOnServesACallerOnTheListenerItNames(t *testing.T) {
	s := newServer(t)

	rec := s.DoOn(apitest.Socket, apitest.Laptop, http.MethodPost, "/v1/forget", &rememberv1.ForgetRequest{Id: 88123})

	answer := &rememberv1.ForgetResponse{}
	apitest.Read(t, rec, answer)
	assert.Equal(t, []uint64{3}, answer.GetRewritten(), "the person of the caller")
}
