// Package recall serves RecallService (proto/remember/v1/recall.proto): the recall of the message
// of a turn, which the hook of the message starts and the hooks of the first actions ask for.
package recall

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/recall"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// MaxRequest is the most a request of POST /v1/recalls holds, in bytes (docs/api.md).
const MaxRequest = 256 << 10

// errNotFound is returned for a recall the server does not keep: never started, delivered
// already, or kept no longer.
var errNotFound = errors.New("RECALL_NOT_FOUND")

// states are the states of a recall the schema carries; recall.StateNotFound answers NOT_FOUND.
var states = map[recall.State]rememberv1.RecallState{
	recall.StatePending: rememberv1.RecallState_RECALL_STATE_PENDING,
	recall.StateReady:   rememberv1.RecallState_RECALL_STATE_READY,
	recall.StateEmpty:   rememberv1.RecallState_RECALL_STATE_EMPTY,
	recall.StateFailed:  rememberv1.RecallState_RECALL_STATE_FAILED,
}

// recalls serves RecallService.
type recalls struct {
	recalls recall.Recalls
}

// routes returns the routes of RecallService.
func routes(r recall.Recalls) []api.Route {
	s := &recalls{recalls: r}
	return []api.Route{
		api.Handle(http.MethodPost, "/v1/recalls", s.start, api.MaxBody(MaxRequest)),
		api.Handle(http.MethodGet, "/v1/recalls/{session_id}/{turn_index}", s.get),
	}
}

// start starts the recall of the message of a turn, with the last recall.SessionSoFar earlier
// messages of the session alone.
func (s *recalls) start(ctx context.Context, id transport.Identity, req *rememberv1.StartRecallRequest) (*rememberv1.StartRecallResponse, error) {
	earlier := req.GetSessionSoFar()
	if len(earlier) > recall.SessionSoFar {
		earlier = earlier[len(earlier)-recall.SessionSoFar:]
	}
	m := recall.Message{
		Session:      records.SessionKey{Agent: req.GetAgent(), ID: req.GetSessionId()},
		Turn:         int(req.GetTurnIndex()),
		Project:      convert.Project(req.GetProject()),
		Text:         req.GetMessage(),
		Previous:     req.GetPreviousMessage(),
		SessionSoFar: slices.Clone(earlier),
	}
	if err := s.recalls.Start(ctx, id.Machine.PersonID, m); err != nil {
		return nil, err
	}
	return &rememberv1.StartRecallResponse{}, nil
}

// get answers where the recall of a turn stands, and its items once ready.
func (s *recalls) get(ctx context.Context, id transport.Identity, req *rememberv1.GetRecallRequest) (*rememberv1.GetRecallResponse, error) {
	result, err := s.recalls.Get(ctx, id.Machine.PersonID, recall.Key{Session: req.GetSessionId(), Turn: int(req.GetTurnIndex())})
	if err != nil {
		return nil, err
	}
	if result.State == recall.StateNotFound {
		return nil, errNotFound
	}
	state, ok := states[result.State]
	if !ok {
		return nil, fmt.Errorf("a recall in the state %q, which the schema does not carry", result.State)
	}
	answer := &rememberv1.GetRecallResponse{State: state}
	for _, item := range result.Items {
		answer.Items = append(answer.Items, &rememberv1.RecallItem{
			Id:        convert.WireID(item.ID),
			Kind:      convert.Kinds.Wire(item.Kind),
			CreatedAt: convert.Timestamp(item.CreatedAt),
			FirstLine: item.FirstLine,
			Takeaway:  item.Takeaway,
		})
	}
	return answer, nil
}
