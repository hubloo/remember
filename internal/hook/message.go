package hook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"

	"github.com/rs/zerolog"

	"github.com/hubloo/remember/internal/agent"
	"github.com/hubloo/remember/internal/capture"
	"github.com/hubloo/remember/internal/client"
	"github.com/hubloo/remember/internal/project"
	rememberv1 "github.com/hubloo/remember/pkg/gen/remember/v1"
)

// The budgets of the messages a recall carries, in bytes: what tells the server what the message
// asks fits well within the 256 KiB of its request.
const (
	recallMessage  = 64 << 10
	recallPrevious = 16 << 10
	recallEarlier  = 8 << 10
	// maxRecallRequest is the most a request of a recall takes, its encoding included, under the
	// limit of its route.
	maxRecallRequest = 256<<10 - 16<<10
)

// userMessage starts the recall of the turn the message of the user starts, and keeps in the state
// of the session the turn and its recall for the actions that follow. It returns at once: a recall
// the server does not start in its budget is one the turn goes without.
func (h *Hooks) userMessage(ctx context.Context, r *run, _ io.Writer) error {
	turn, err := h.agent.LastTurn(ctx, r.event)
	if err != nil {
		return fmt.Errorf("read the turn: %w", err)
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Int("turn", turn.Index) })
	p := h.project(ctx, r)
	h.queueInterrupted(ctx, r, turn)
	started := h.startRecall(ctx, r, turn, p)
	return h.updateState(ctx, r.event.SessionID, func(s *state) bool {
		s.Turn = turn.Index
		// The recall of the turn before is carried to this one, the older ones no longer.
		s.Recalls = slices.DeleteFunc(s.Recalls, func(p pendingRecall) bool { return p.Turn != turn.Index-1 })
		if started {
			s.Recalls = append(s.Recalls, pendingRecall{Turn: turn.Index})
		}
		return true
	})
}

// queueInterrupted queues the turn before turn when no hook queued it: the user interrupted it, and
// the agent ran no hook at its end. It is queued before the recall of turn starts, so that the
// queue keeps the turns in their order.
func (h *Hooks) queueInterrupted(ctx context.Context, r *run, turn agent.Turn) {
	s, err := h.readState(r.event.SessionID)
	if err != nil {
		r.warn(err, "read the state")
		return
	}
	if turn.Index-1 <= s.Queued {
		return
	}
	ended := r.event
	ended.Moment = agent.MomentTurnEnd
	before, err := h.agent.LastTurn(ctx, ended)
	if err != nil {
		if !errors.Is(err, agent.ErrNoTurn) {
			r.warn(err, "read the turn before")
		}
		return
	}
	if before.Index <= s.Queued || before.Index >= turn.Index {
		return
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Int("interrupted", before.Index) })
	if err := h.queueTurn(ctx, r, before); err != nil {
		r.warn(err, "queue the turn before")
	}
}

// startRecall starts the recall of turn, and says whether the server may have started it.
func (h *Hooks) startRecall(ctx context.Context, r *run, turn agent.Turn, p project.Project) bool {
	if strings.TrimSpace(turn.Message) == "" {
		return false
	}
	req := h.recallRequest(r.event, turn, p)
	call, cancel := context.WithTimeout(ctx, h.budgets.recallStart(h.async))
	defer cancel()
	_, err := h.server.StartRecall(call, req)
	if err != nil {
		r.warn(err, "start the recall")
		return mayHaveDone(err)
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Bool("recall", true) })
	return true
}

// recallRequest returns the request of the recall of turn: its messages through the cleaner of
// capture, cut further until the request fits its route.
func (h *Hooks) recallRequest(event agent.Event, turn agent.Turn, p project.Project) *rememberv1.StartRecallRequest {
	share := 1
	req := h.recallTexts(h.filter, turn, share)
	req.Agent, req.SessionId, req.TurnIndex, req.Project = h.agent.Name(), event.SessionID, index(turn.Index), refOf(p)
	for size(req) > maxRecallRequest && recallEarlier/share > 64 {
		share *= 2
		// The texts are clean already: cutting them further needs no second look for secrets.
		cut := h.recallTexts(cleaned{}, agent.Turn{Message: req.GetMessage(), PreviousAnswer: req.GetPreviousMessage(), Earlier: req.GetSessionSoFar()}, share)
		req.Message, req.PreviousMessage, req.SessionSoFar = cut.GetMessage(), cut.GetPreviousMessage(), cut.GetSessionSoFar()
	}
	return req
}

// recallTexts returns the messages of turn a recall carries, each bound, then through the cleaner of
// filter, within a share of its budget.
func (h *Hooks) recallTexts(filter capture.SecretFilter, turn agent.Turn, share int) *rememberv1.StartRecallRequest {
	cleaner := capture.NewCleaner(filter, capture.Budgets{Message: recallMessage / share, Answer: recallPrevious / share})
	earlier := capture.NewCleaner(filter, capture.Budgets{Message: recallEarlier / share})
	req := &rememberv1.StartRecallRequest{
		Message:         cleaner.Message(bound(filter, turn.Message, recallMessage/share)),
		PreviousMessage: cleaner.Answer(bound(filter, turn.PreviousAnswer, recallPrevious/share)),
	}
	for _, e := range turn.Earlier[max(len(turn.Earlier)-agent.MaxEarlier, 0):] {
		req.SessionSoFar = append(req.SessionSoFar, earlier.Message(bound(filter, e, recallEarlier/share)))
	}
	return req
}

// mayHaveDone says whether the server may have done the work of a call that failed with err:
// unless nothing reached it, or it answered an error.
func mayHaveDone(err error) bool {
	if _, answered := errors.AsType[*client.Error](err); answered {
		return false
	}
	return !errors.Is(err, client.ErrUnreachable) && !errors.Is(err, client.ErrIncompatibleAPI)
}
