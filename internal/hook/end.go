package hook

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/agent"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// reasons are the reasons of the end of a session in the API.
var reasons = map[agent.EndReason]rememberv1.SessionEndReason{
	agent.EndExited:  rememberv1.SessionEndReason_SESSION_END_REASON_EXITED,
	agent.EndCleared: rememberv1.SessionEndReason_SESSION_END_REASON_CLEARED,
}

// sessionEnd queues the end of the session after its turns, then sends the queues: the end reaches
// the server once every turn before it did, by this hook or a later one. The last turn is queued
// first when no hook queued it, interrupted by the user; a session without a turn ends with
// nothing queued. A server that answered is asked for the recap of the project, to keep, as at the
// end of a turn: a record forgotten in a turn the user interrupted leaves it.
func (h *Hooks) sessionEnd(ctx context.Context, r *run, _ io.Writer) error {
	s, err := h.readState(r.event.SessionID)
	if err != nil {
		r.warn(err, "read the state")
	}
	count := s.Turn
	if count == 0 || s.Queued < count {
		// The transcript tells the last turn of a session whose hooks kept no state, such as one
		// that began before Remember was set up, or whose last turn ended without its hook.
		count = h.queueLast(ctx, r, s)
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Int("turns", count) })
	if count == 0 {
		if err := h.removeState(ctx, r.event.SessionID); err != nil {
			r.warn(err, "forget the state")
		}
		return nil
	}
	// The project is told before the state is forgotten: telling it after would write it back.
	p := h.project(ctx, r)
	end := &rememberv1.EndSessionRequest{
		SessionId: r.event.SessionID,
		Agent:     h.agent.Name(),
		Project:   refOf(p),
		Reason:    reasons[r.event.Reason],
		TurnCount: index(count),
	}
	data, err := encode(endRecord, end)
	if err != nil {
		return err
	}
	queue, cancel := context.WithTimeout(context.WithoutCancel(ctx), appendBudget)
	defer cancel()
	if err := h.queue.Append(queue, r.event.SessionID, data); err != nil {
		return fmt.Errorf("queue the end: %w", err)
	}
	if err := h.removeState(ctx, r.event.SessionID); err != nil {
		r.warn(err, "forget the state")
	}
	if h.send(ctx, r, r.event.SessionID) {
		h.refreshRecap(ctx, r, p)
	}
	return nil
}

// queueLast reads the last turn of the session from its transcript, queues it when no hook queued
// it, and returns its place, the number of turns of the session; s.Turn when the transcript does
// not tell.
func (h *Hooks) queueLast(ctx context.Context, r *run, s state) int {
	turn, err := h.agent.LastTurn(ctx, r.event)
	if err != nil {
		if !errors.Is(err, agent.ErrNoTurn) {
			r.warn(err, "read the turn")
		}
		return s.Turn
	}
	if turn.Index > s.Queued {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Int("interrupted", turn.Index) })
		if _, err := h.queueTurn(ctx, r, turn); err != nil {
			r.warn(err, "queue the last turn")
		}
	}
	return turn.Index
}
