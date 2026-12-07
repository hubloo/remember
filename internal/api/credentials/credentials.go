// Package credentials serves CredentialsService (proto/remember/v1/credentials.proto): the
// credentials a person gives the server for the calls of a model it makes for their work, which
// the routes set, remove and list for the person of the caller alone, each from the machine of the
// caller. No answer holds a key, nor a whole base URL.
package credentials

import (
	"context"
	"net/http"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/credential"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// MaxRequest is the most a request of PUT /v1/credentials/{type} holds, in bytes (docs/api.md):
// past the longest key and the longest base URL kept, in JSON.
const MaxRequest = 16 << 10

// credentials serves CredentialsService.
type credentials struct {
	keeper credential.Keeper
}

// routes returns the routes of CredentialsService.
func routes(k credential.Keeper) []api.Route {
	s := &credentials{keeper: k}
	return []api.Route{
		api.Handle(http.MethodPut, "/v1/credentials/{type}", s.set, api.MaxBody(MaxRequest)),
		api.Handle(http.MethodDelete, "/v1/credentials/{type}", s.remove),
		api.Handle(http.MethodGet, "/v1/credentials", s.list),
	}
}

// set keeps the credentials of the request for the person of the caller, given by the machine of
// the caller, and answers whether they changed.
func (s *credentials) set(ctx context.Context, id transport.Identity, req *rememberv1.SetCredentialsRequest) (*rememberv1.SetCredentialsResponse, error) {
	changed, err := s.keeper.Set(ctx, id.Machine.PersonID, id.Machine.ID, req.GetType(),
		credential.Credentials{Key: req.GetKey(), BaseURL: req.GetBaseUrl()})
	if err != nil {
		return nil, err
	}
	return &rememberv1.SetCredentialsResponse{Changed: changed}, nil
}

// remove forgets the credentials of the person of the caller for the type of the request, and
// answers whether there were some.
func (s *credentials) remove(ctx context.Context, id transport.Identity, req *rememberv1.RemoveCredentialsRequest) (*rememberv1.RemoveCredentialsResponse, error) {
	removed, err := s.keeper.Remove(ctx, id.Machine.PersonID, req.GetType())
	if err != nil {
		return nil, err
	}
	return &rememberv1.RemoveCredentialsResponse{Changed: removed}, nil
}

// list answers where the credentials of the person of the caller stand, for each type of agent the
// server takes credentials of.
func (s *credentials) list(ctx context.Context, id transport.Identity, _ *rememberv1.ListCredentialsRequest) (*rememberv1.ListCredentialsResponse, error) {
	statuses, err := s.keeper.List(ctx, id.Machine.PersonID)
	if err != nil {
		return nil, err
	}
	answer := &rememberv1.ListCredentialsResponse{Credentials: make([]*rememberv1.CredentialsStatus, 0, len(statuses))}
	for _, st := range statuses {
		answer.Credentials = append(answer.Credentials, &rememberv1.CredentialsStatus{
			Type:        st.Agent,
			Own:         st.Own,
			Since:       convert.Timestamp(st.SetAt),
			FailedAt:    convert.Timestamp(st.FailedAt),
			Failure:     string(st.Failure),
			BaseUrlHost: st.Host,
		})
	}
	return answer, nil
}
