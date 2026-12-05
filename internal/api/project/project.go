// Package project serves ProjectService (proto/remember/v1/project.proto): the projects the memory
// of a person knows, which the search tool of the agent lists for a project it cannot name.
package project

import (
	"context"
	"net/http"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// projects serves ProjectService.
type projects struct {
	index search.Index
}

// routes returns the routes of ProjectService.
func routes(index search.Index) []api.Route {
	p := &projects{index: index}
	return []api.Route{api.Handle(http.MethodGet, "/v1/projects", p.list)}
}

// list answers the projects the records of the person of the caller were written in, by key.
func (p *projects) list(ctx context.Context, id transport.Identity, _ *rememberv1.ListProjectsRequest) (*rememberv1.ListProjectsResponse, error) {
	found, err := p.index.Projects(ctx, id.Machine.PersonID)
	if err != nil {
		return nil, err
	}
	answer := &rememberv1.ListProjectsResponse{}
	for _, known := range found {
		answer.Projects = append(answer.Projects, convert.ProjectRef(known))
	}
	return answer, nil
}
