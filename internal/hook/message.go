package hook

import (
	"context"
	"errors"
	"fmt"
	"io"
	"slices"
	"strings"
	"time"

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

// userMessage keeps in the state of the session the turn the message of the user starts, for the
// actions that follow, then starts its recall and keeps it. The agent runs it as two hooks, told
// apart by their flags: the one it waits for keeps the turn (Local), before the end of the turn can
// run; the one it does not wait for starts the recall (Async), which a server far away takes
// seconds to, then watches it until it is ready (Watch). The hook told Async without Watch, as an
// older setup installed it, does not watch: its handler would kill it first. Without either flag,
// as a still older setup installed it, the hook does both but the watch. A recall the server does
// not start in its budget is one the turn goes without.
func (h *Hooks) userMessage(ctx context.Context, r *run, _ io.Writer) error {
	turn, err := h.agent.LastTurn(ctx, r.event)
	if err != nil {
		return fmt.Errorf("read the turn: %w", err)
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Int("turn", turn.Index) })
	if h.local || !h.async {
		h.keepTurn(ctx, r, turn)
	}
	if h.local {
		return nil
	}
	return h.recall(ctx, r, turn)
}

// keepTurn keeps the turn of the message in the state of the session, then queues the turn before
// it when the user interrupted that one. The turn is kept first, so that an action never takes the
// recall of the turn before for this one's; a hook of an earlier message that runs late keeps
// nothing, the turn of a session never going back. The turn stays the same for a message the user
// sends while the agent works, which joins the turn at work.
func (h *Hooks) keepTurn(ctx context.Context, r *run, turn agent.Turn) {
	err := h.updateState(ctx, r.event.SessionID, func(s *state) bool {
		if turn.Index < s.Turn {
			return false
		}
		s.Turn = turn.Index
		// The recall of the turn before is carried to this one, the older ones no longer.
		s.Recalls = slices.DeleteFunc(s.Recalls, func(p pendingRecall) bool { return p.Turn < turn.Index-1 })
		return true
	})
	if err != nil {
		r.warn(err, "keep the turn")
	}
	h.queueInterrupted(ctx, r, turn)
}

// recall starts the recall of the turn, and keeps it in the state of the session once the server
// started it. The hook told to watch then watches it; a server that took longer to start it than an
// action may wait is one the actions leave the questions to this hook.
func (h *Hooks) recall(ctx context.Context, r *run, turn agent.Turn) error {
	started, took := h.startRecall(ctx, r, turn, h.project(ctx, r))
	if !started {
		return nil
	}
	far := h.watching && took > h.budgets.Recall
	kept := false
	err := h.updateState(ctx, r.event.SessionID, func(s *state) bool {
		kept = keepRecall(s, turn.Index, far)
		return kept
	})
	if err != nil || !kept || !h.watching {
		return err
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Bool("far", far) })
	h.watch(ctx, r, turn.Index)
	return nil
}

// keepRecall keeps in s the recall of turn the server started, far or not, and says whether it
// did. It does not when s holds it already, or once an action delivered it, the recall started
// again by a message the user sent while the agent worked; nor once the session went on past the
// turn after, a recall being carried to that turn and no further; nor in a state that holds
// neither a turn nor a project, which the end of the session forgot: a recall kept there would
// outlive the session.
func keepRecall(s *state, turn int, far bool) bool {
	switch {
	case s.Turn == 0 && s.Folder == "",
		turn < s.Turn-1,
		turn <= s.Delivered,
		slices.ContainsFunc(s.Recalls, func(p pendingRecall) bool { return p.Turn == turn }):
		return false
	}
	s.Recalls = append(s.Recalls, pendingRecall{Turn: turn, Far: far})
	return true
}

// queueInterrupted queues the turn before turn when no hook queued it: the user interrupted it, and
// the agent ran no hook at its end. It is queued by the hook of the message the agent waits for,
// before the end of turn can run, so that the queue keeps the turns in their order; and cleaned
// within a budget of its own, short of the hook's, since the user waits for that hook: what it has
// no time to clean is dropped.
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
	queue, cancel := context.WithTimeout(ctx, h.budgets.Interrupted)
	defer cancel()
	if _, err := h.queueTurn(queue, r, before); err != nil {
		r.warn(err, "queue the turn before")
	}
}

// startRecall starts the recall of turn, and says whether the server may have started it, and how
// long its call took.
func (h *Hooks) startRecall(ctx context.Context, r *run, turn agent.Turn, p project.Project) (bool, time.Duration) {
	if strings.TrimSpace(turn.Message) == "" {
		return false, 0
	}
	// The messages are cleaned within the budget of the start, not of the watch that follows it: a
	// recall started late is of no use to the turn.
	clean, cancelClean := context.WithTimeout(ctx, h.budgets.recallStart(h.async))
	defer cancelClean()
	req := h.recallRequest(clean, r.event, turn, p)
	call, cancel := context.WithTimeout(ctx, h.budgets.recallStart(h.async))
	defer cancel()
	start := time.Now()
	_, err := h.server.StartRecall(call, req)
	took := time.Since(start)
	if err != nil {
		r.warn(err, "start the recall")
		return mayHaveDone(err), took
	}
	r.note(func(c zerolog.Context) zerolog.Context { return c.Bool("recall", true) })
	return true, took
}

// recallRequest returns the request of the recall of turn: its messages through the cleaner of
// capture within ctx, cut further until the request fits its route.
func (h *Hooks) recallRequest(ctx context.Context, event agent.Event, turn agent.Turn, p project.Project) *rememberv1.StartRecallRequest {
	share := 1
	req := h.recallTexts(ctx, h.filter, turn, share)
	req.Agent, req.SessionId, req.TurnIndex, req.Project = h.agent.Name(), event.SessionID, index(turn.Index), refOf(p)
	for size(req) > maxRecallRequest && recallEarlier/share > 64 {
		share *= 2
		// The texts are clean already: cutting them further needs no second look for secrets, and
		// takes no time the hook may have spent.
		cut := h.recallTexts(context.WithoutCancel(ctx), cleaned{}, agent.Turn{Message: req.GetMessage(), PreviousAnswer: req.GetPreviousMessage(), Earlier: req.GetSessionSoFar()}, share)
		req.Message, req.PreviousMessage, req.SessionSoFar = cut.GetMessage(), cut.GetPreviousMessage(), cut.GetSessionSoFar()
	}
	return req
}

// recallTexts returns the messages of turn a recall carries, each through the cleaner of filter,
// within a share of its budget. The cleaner reads each whole before it cuts it, as it does the
// texts of a trace: what tells a secret may lie anywhere in a message, as the kind of a Secret
// after its data. It cleans them within ctx, a text it has no time to clean sent empty: the hook
// that starts the recall is one the agent does not wait for.
func (h *Hooks) recallTexts(ctx context.Context, filter capture.SecretFilter, turn agent.Turn, share int) *rememberv1.StartRecallRequest {
	cleaner := capture.NewCleaner(filter, capture.Budgets{Message: recallMessage / share, Answer: recallPrevious / share})
	earlier := capture.NewCleaner(filter, capture.Budgets{Message: recallEarlier / share})
	text := func(clean func(string) string, text string) string {
		cleaned, _ := within(ctx, func() string { return clean(valid(text)) })
		return cleaned
	}
	req := &rememberv1.StartRecallRequest{
		Message:         text(cleaner.Message, turn.Message),
		PreviousMessage: text(cleaner.Answer, turn.PreviousAnswer),
	}
	for _, e := range turn.Earlier[max(len(turn.Earlier)-agent.MaxEarlier, 0):] {
		req.SessionSoFar = append(req.SessionSoFar, text(earlier.Message, e))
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
