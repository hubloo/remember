// Package turn serves TurnService (proto/remember/v1/turn.proto): the turns the machines queued,
// which the journal keeps pending, and the end of their sessions.
package turn

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"github.com/rs/zerolog"
	"google.golang.org/protobuf/proto"

	"github.com/hubloo/remember/internal/api"
	"github.com/hubloo/remember/internal/api/convert"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/session"
	"github.com/hubloo/remember/internal/transport"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The limits of POST /v1/turns (docs/api.md).
const (
	// MaxRequest is the most a request holds, in bytes.
	MaxRequest = 4 << 20
	// MaxTurns is how many turns of a request the server reads: the others are sent again with the
	// next batch.
	MaxTurns = 100
	// MaxTurn is the most a turn holds, in bytes of its binary encoding: a turn over it is refused
	// alone.
	MaxTurn = 1 << 20
)

// turns serves TurnService.
type turns struct {
	journal journal.Journal
	ender   session.Ender
	log     zerolog.Logger
}

// routes returns the routes of TurnService.
func routes(j journal.Journal, e session.Ender, log zerolog.Logger) []api.Route {
	t := &turns{journal: j, ender: e, log: log.With().Str("module", "api.turn").Logger()}
	return []api.Route{
		api.Handle(http.MethodPost, "/v1/turns", t.submit, api.MaxBody(MaxRequest)),
		api.Handle(http.MethodPost, "/v1/sessions/{session_id}/end", t.end),
	}
}

// submit keeps the first MaxTurns turns of the request pending, in order, each in its own unit of
// work, and answers which the machine removes from its queue. A turn at fault never fails the
// request, so that the queue of a machine never stays blocked behind one: it is refused for good,
// or, of an agent a newer server may take, left in neither list. A failure of the server stops the
// batch where it is, the turn and those after it in neither list: the journal takes a turn at or
// below the highest of its session it received as one it holds already, so a turn kept after one
// that failed would make the one that failed lost when sent again.
func (t *turns) submit(ctx context.Context, id transport.Identity, req *rememberv1.SubmitTurnsRequest) (*rememberv1.SubmitTurnsResponse, error) {
	batch := req.GetTurns()
	if len(batch) > MaxTurns {
		batch = batch[:MaxTurns]
	}
	answer := &rememberv1.SubmitTurnsResponse{}
	for i, turn := range batch {
		key := &rememberv1.TurnKey{SessionId: turn.GetSessionId(), TurnIndex: turn.GetTurnIndex()}
		refuse := func(code api.Code) {
			answer.Refused = append(answer.Refused, &rememberv1.RefusedTurn{Turn: key, Code: string(code)})
		}
		if proto.Size(turn) > MaxTurn {
			refuse(api.PayloadTooLarge)
			continue
		}
		trace, err := traceOf(turn)
		if err == nil {
			err = t.journal.Store(ctx, id.Machine.PersonID, id.Machine.ID, trace)
		}
		switch {
		case err == nil:
			answer.Accepted = append(answer.Accepted, key)
		case errors.Is(err, journal.ErrUnknownAgent):
			// A newer server may take it: the machine keeps it.
		case errors.Is(err, journal.ErrInvalidTrace), errors.Is(err, api.ErrInvalidArgument):
			refuse(api.InvalidArgument)
		case ctx.Err() != nil:
			return nil, fmt.Errorf("submit the turns: %w", ctx.Err())
		default:
			// The machine sends them again; the error never holds what the turn does.
			t.log.Error().Err(err).Int("left", len(batch)-i).Msg("keep the turns of a batch")
			return answer, nil
		}
	}
	return answer, nil
}

// traceOf returns the trace of turn as the journal keeps it.
func traceOf(turn *rememberv1.TurnTrace) (journal.Trace, error) {
	started, err := convert.Time(turn.GetStartedAt(), "started_at")
	if err != nil {
		return journal.Trace{}, err
	}
	ended, err := convert.Time(turn.GetEndedAt(), "ended_at")
	if err != nil {
		return journal.Trace{}, err
	}
	var actions []journal.Action
	for _, a := range turn.GetActions() {
		actions = append(actions, journal.Action{Tool: a.GetTool(), Input: a.GetInput(), Output: a.GetOutput(), Failed: a.GetFailed()})
	}
	return journal.Trace{
		Session:         records.SessionKey{Agent: turn.GetAgent(), ID: turn.GetSessionId()},
		Turn:            int(turn.GetTurnIndex()),
		Project:         convert.Project(turn.GetProject()),
		StartedAt:       started,
		EndedAt:         ended,
		UserMessage:     turn.GetUserMessage(),
		PreviousMessage: turn.GetPreviousMessage(),
		Actions:         actions,
		Answer:          turn.GetAnswer(),
		FilesTouched:    slices.Clone(turn.GetFilesTouched()),
	}, nil
}

// end asks for the end of a session, which the server writes in the background.
func (t *turns) end(ctx context.Context, id transport.Identity, req *rememberv1.EndSessionRequest) (*rememberv1.EndSessionResponse, error) {
	e := session.End{
		Session:   records.SessionKey{Agent: req.GetAgent(), ID: req.GetSessionId()},
		TurnCount: int(req.GetTurnCount()),
	}
	if err := t.ender.AskEnd(ctx, id.Machine.PersonID, e); err != nil {
		return nil, err
	}
	return &rememberv1.EndSessionResponse{}, nil
}
