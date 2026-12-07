// Package recap serves RecapService (proto/remember/v1/recap.proto): the recap of a project, which
// the hook of the start of a session prints for the agent.
package recap

import (
	"context"
	"net/http"
	"time"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/recap"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// recaps serves RecapService.
type recaps struct {
	builder recap.Builder
	now     func() time.Time
}

// routes returns the routes of RecapService.
func routes(b recap.Builder) []api.Route {
	return routesAt(b, time.Now)
}

// routesAt is routes on the clock now.
func routesAt(b recap.Builder, now func() time.Time) []api.Route {
	s := &recaps{builder: b, now: now}
	return []api.Route{api.Handle(http.MethodGet, "/v1/recap", s.get)}
}

// get builds the recap of the project of the query, and says when it began to: the recap holds no
// record forgotten before that instant, so that a machine never keeps in place of its recap one
// begun earlier, which may hold a record forgotten since; and a machine that serves it from its
// cache later says its age.
func (s *recaps) get(ctx context.Context, id transport.Identity, req *rememberv1.GetRecapRequest) (*rememberv1.GetRecapResponse, error) {
	began := s.now()
	text, err := s.builder.Build(ctx, id.Machine.PersonID, convert.Project(req.GetProject()))
	if err != nil {
		return nil, err
	}
	return &rememberv1.GetRecapResponse{Text: text, BuiltAt: convert.Timestamp(began)}, nil
}
