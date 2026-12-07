package hook

import (
	"context"
	"errors"
	"fmt"
	"io"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/project"
)

// turnEnd queues the trace of the turn that ended, then sends the queues within the budget of the
// sending: the trace survives a server that cannot be reached, for a later hook to send. A server
// that answered is asked for the recap of the project, which the folder of the recaps keeps for the
// next session: a request more on the connection the sending opened.
func (h *Hooks) turnEnd(ctx context.Context, r *run, _ io.Writer) error {
	turn, err := h.agent.LastTurn(ctx, r.event)
	if errors.Is(err, agent.ErrNoTurn) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the turn: %w", err)
	}
	r.note(func(c zerolog.Context) zerolog.Context {
		return c.Int("turn", turn.Index).Int("actions", len(turn.Actions))
	})
	p, err := h.queueTurn(ctx, r, turn)
	if err != nil {
		return err
	}
	send, cancel := context.WithTimeout(ctx, h.budgets.Send)
	defer cancel()
	// The project the turn was queued in: the end of the session may forget the state while the
	// queue is sent, and telling the project again would write it back.
	if h.send(send, r, r.event.SessionID) {
		h.refreshRecap(ctx, r, p)
	}
	return nil
}

// queueTurn queues the trace of turn, keeps in the state of the session that it did, and returns
// the project it queued it in. The trace is built within the budget of the hook, the texts it had
// no time to clean dropped, and queued even once that budget ran out, appendBudget more at most: a
// turn read is never lost to the time its hook took.
func (h *Hooks) queueTurn(ctx context.Context, r *run, turn agent.Turn) (project.Project, error) {
	p := h.project(ctx, r)
	trace, dropped := h.trace(ctx, r.event, turn, p, root(r.event.Folder, h.userHome))
	if dropped > 0 {
		r.note(func(c zerolog.Context) zerolog.Context { return c.Int("dropped", dropped) })
	}
	data, err := encode(turnRecord, trace)
	if err != nil {
		return p, err
	}
	queue, cancel := context.WithTimeout(context.WithoutCancel(ctx), appendBudget)
	defer cancel()
	if err := h.queue.Append(queue, r.event.SessionID, data); err != nil {
		return p, fmt.Errorf("queue the turn: %w", err)
	}
	err = h.updateState(queue, r.event.SessionID, func(s *state) bool {
		if s.Turn >= turn.Index && s.Queued >= turn.Index {
			return false
		}
		s.Turn, s.Queued = max(s.Turn, turn.Index), max(s.Queued, turn.Index)
		return true
	})
	if err != nil {
		r.warn(err, "keep the turn")
	}
	return p, nil
}
