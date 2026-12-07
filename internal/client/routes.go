package client

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"strconv"

	"google.golang.org/protobuf/proto"

	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The routes of the API (docs/api.md).
var (
	versionRoute           = route{http.MethodGet, "/v1/version"}
	turnsRoute             = route{http.MethodPost, "/v1/turns"}
	endRoute               = route{http.MethodPost, "/v1/sessions/{session_id}/end"}
	startRecallRoute       = route{http.MethodPost, "/v1/recalls"}
	getRecallRoute         = route{http.MethodGet, "/v1/recalls/{session_id}/{turn_index}"}
	recapRoute             = route{http.MethodGet, "/v1/recap"}
	searchRoute            = route{http.MethodPost, "/v1/search"}
	getRoute               = route{http.MethodPost, "/v1/get"}
	rememberRoute          = route{http.MethodPost, "/v1/remember"}
	forgetRoute            = route{http.MethodPost, "/v1/forget"}
	projectsRoute          = route{http.MethodGet, "/v1/projects"}
	setCredentialsRoute    = route{http.MethodPut, "/v1/credentials/{type}"}
	removeCredentialsRoute = route{http.MethodDelete, "/v1/credentials/{type}"}
	credentialsRoute       = route{http.MethodGet, "/v1/credentials"}
	joinRoute              = route{http.MethodPost, "/v1/join"}
	pairingsRoute          = route{http.MethodPost, "/v1/admin/pairings"}
	peopleRoute            = route{http.MethodGet, "/v1/admin/people"}
	removeMachineRoute     = route{http.MethodDelete, "/v1/admin/machines/{machine_id}"}
	statusRoute            = route{http.MethodGet, "/v1/admin/status"}
	restoreRoute           = route{http.MethodPost, "/v1/admin/restore"}
)

// ask calls the route r at path with query and in, checking the server serves APIVersion, and
// returns its answer.
func ask[Out any, POut interface {
	*Out
	proto.Message
}](ctx context.Context, c *client, r route, path string, query url.Values, in proto.Message,
) (POut, error) {
	out := POut(new(Out))
	if err := c.call(ctx, r, path, query, in, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) GetVersion(ctx context.Context, _ *rememberv1.GetVersionRequest) (*rememberv1.GetVersionResponse, error) {
	out := &rememberv1.GetVersionResponse{}
	if _, err := c.send(ctx, versionRoute, versionRoute.pattern, nil, nil, out); err != nil {
		return nil, err
	}
	return out, nil
}

func (c *client) SubmitTurns(ctx context.Context, req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, error) {
	for i, turn := range req.GetTurns() {
		// The error of the encoder is left out: it may quote the text.
		if _, err := proto.Marshal(turn); err != nil {
			return nil, fmt.Errorf("%s: %w: the turn %d of the request holds a text that is not UTF-8", turnsRoute, ErrInvalidTurn, i)
		}
	}
	return ask[rememberv1.SubmitTurnsResponse](ctx, c, turnsRoute, turnsRoute.pattern, nil, req)
}

func (c *client) EndSession(ctx context.Context, req *rememberv1.EndSessionRequest) (*rememberv1.EndSessionResponse, error) {
	if req.GetSessionId() == "" {
		return nil, fmt.Errorf("%s: %w: a session without an id", endRoute, ErrInvalidArgument)
	}
	path := "/v1/sessions/" + url.PathEscape(req.GetSessionId()) + "/end"
	return ask[rememberv1.EndSessionResponse](ctx, c, endRoute, path, nil, req)
}

func (c *client) StartRecall(ctx context.Context, req *rememberv1.StartRecallRequest) (*rememberv1.StartRecallResponse, error) {
	return ask[rememberv1.StartRecallResponse](ctx, c, startRecallRoute, startRecallRoute.pattern, nil, req)
}

func (c *client) GetRecall(ctx context.Context, req *rememberv1.GetRecallRequest) (*rememberv1.GetRecallResponse, error) {
	if req.GetSessionId() == "" {
		return nil, fmt.Errorf("%s: %w: a session without an id", getRecallRoute, ErrInvalidArgument)
	}
	path := "/v1/recalls/" + url.PathEscape(req.GetSessionId()) + "/" + strconv.FormatUint(uint64(req.GetTurnIndex()), 10)
	return ask[rememberv1.GetRecallResponse](ctx, c, getRecallRoute, path, nil, nil)
}

func (c *client) GetRecap(ctx context.Context, req *rememberv1.GetRecapRequest) (*rememberv1.GetRecapResponse, error) {
	query := url.Values{}
	for name, value := range map[string]string{
		"project.key":          req.GetProject().GetKey(),
		"project.organization": req.GetProject().GetOrganization(),
		"project.name":         req.GetProject().GetName(),
	} {
		if value != "" {
			query.Set(name, value)
		}
	}
	return ask[rememberv1.GetRecapResponse](ctx, c, recapRoute, recapRoute.pattern, query, nil)
}

func (c *client) Search(ctx context.Context, req *rememberv1.SearchRequest) (*rememberv1.SearchResponse, error) {
	return ask[rememberv1.SearchResponse](ctx, c, searchRoute, searchRoute.pattern, nil, req)
}

func (c *client) Get(ctx context.Context, req *rememberv1.GetRequest) (*rememberv1.GetResponse, error) {
	return ask[rememberv1.GetResponse](ctx, c, getRoute, getRoute.pattern, nil, req)
}

func (c *client) Remember(ctx context.Context, req *rememberv1.RememberRequest) (*rememberv1.RememberResponse, error) {
	return ask[rememberv1.RememberResponse](ctx, c, rememberRoute, rememberRoute.pattern, nil, req)
}

func (c *client) Forget(ctx context.Context, req *rememberv1.ForgetRequest) (*rememberv1.ForgetResponse, error) {
	return ask[rememberv1.ForgetResponse](ctx, c, forgetRoute, forgetRoute.pattern, nil, req)
}

func (c *client) ListProjects(ctx context.Context, _ *rememberv1.ListProjectsRequest) (*rememberv1.ListProjectsResponse, error) {
	return ask[rememberv1.ListProjectsResponse](ctx, c, projectsRoute, projectsRoute.pattern, nil, nil)
}

func (c *client) SetCredentials(ctx context.Context, req *rememberv1.SetCredentialsRequest) (*rememberv1.SetCredentialsResponse, error) {
	if req.GetType() == "" {
		return nil, fmt.Errorf("%s: %w: credentials without the type of their agent", setCredentialsRoute, ErrInvalidArgument)
	}
	path := "/v1/credentials/" + url.PathEscape(req.GetType())
	return ask[rememberv1.SetCredentialsResponse](ctx, c, setCredentialsRoute, path, nil, req)
}

func (c *client) RemoveCredentials(ctx context.Context, req *rememberv1.RemoveCredentialsRequest) (*rememberv1.RemoveCredentialsResponse, error) {
	if req.GetType() == "" {
		return nil, fmt.Errorf("%s: %w: credentials without the type of their agent", removeCredentialsRoute, ErrInvalidArgument)
	}
	path := "/v1/credentials/" + url.PathEscape(req.GetType())
	return ask[rememberv1.RemoveCredentialsResponse](ctx, c, removeCredentialsRoute, path, nil, nil)
}

func (c *client) ListCredentials(ctx context.Context, _ *rememberv1.ListCredentialsRequest) (*rememberv1.ListCredentialsResponse, error) {
	return ask[rememberv1.ListCredentialsResponse](ctx, c, credentialsRoute, credentialsRoute.pattern, nil, nil)
}

func (c *client) CreatePairing(ctx context.Context, req *rememberv1.CreatePairingRequest) (*rememberv1.CreatePairingResponse, error) {
	return ask[rememberv1.CreatePairingResponse](ctx, c, pairingsRoute, pairingsRoute.pattern, nil, req)
}

func (c *client) ListPeople(ctx context.Context, _ *rememberv1.ListPeopleRequest) (*rememberv1.ListPeopleResponse, error) {
	return ask[rememberv1.ListPeopleResponse](ctx, c, peopleRoute, peopleRoute.pattern, nil, nil)
}

func (c *client) RemoveMachine(ctx context.Context, req *rememberv1.RemoveMachineRequest) (*rememberv1.RemoveMachineResponse, error) {
	path := "/v1/admin/machines/" + strconv.FormatUint(req.GetMachineId(), 10)
	return ask[rememberv1.RemoveMachineResponse](ctx, c, removeMachineRoute, path, nil, nil)
}

func (c *client) GetStatus(ctx context.Context, _ *rememberv1.GetStatusRequest) (*rememberv1.GetStatusResponse, error) {
	return ask[rememberv1.GetStatusResponse](ctx, c, statusRoute, statusRoute.pattern, nil, nil)
}

func (c *client) Restore(ctx context.Context, req *rememberv1.RestoreRequest) (*rememberv1.RestoreResponse, error) {
	return ask[rememberv1.RestoreResponse](ctx, c, restoreRoute, restoreRoute.pattern, nil, req)
}
