package hook

import (
	"time"

	"github.com/hubloo/remember/internal/agent"
)

// Budgets bound the time of the hooks, each well under the time the agent gives its hook, which
// kills a hook that takes longer: the agent never waits for Remember longer than a budget, and a
// hook it does not wait for ends all the same.
type Budgets struct {
	// Hook bounds any hook, whatever it does, but the hook of a message that watches its recall.
	Hook time.Duration
	// Recap bounds the start of a session, from the start of its hook to the recap: the project
	// told and the server's answer. Past it, the hook prints the recap it keeps, and ends within
	// startSlack; the queues it sends once it printed the server's take what the budget left. It
	// bounds as well the recap the end of a turn or of a session asks for, to keep.
	Recap time.Duration
	// Recall bounds each call of the recall by a hook the agent waits for: each question whether it
	// is ready, and its start by a hook of a message an older setup installed.
	Recall time.Duration
	// Send bounds the sending of the queues at the end of a turn.
	Send time.Duration
	// End bounds the end of a session by a hook the agent waits for, which it gives a short time.
	End time.Duration
	// Async bounds, in place of Recall and End, each call of the hooks the agent runs without
	// waiting for them: the start of the recall of a message and each question whether it is
	// ready, and the end of a session. A server far away takes seconds to answer over a new
	// connection, which no hook the agent waits for can spend.
	Async time.Duration
	// Watch bounds the hook of a message that watches its recall: it asks the server whether the
	// recall is ready until it no longer is pending, Poll apart.
	Watch time.Duration
	Poll  time.Duration
	// Interrupted bounds the cleaning of the turn the user interrupted by the hook of the next
	// message the agent waits for, and the user with it: what it has no time to clean is dropped.
	Interrupted time.Duration
}

// The default budgets. The agent gives its hooks 10 seconds, 30 at the end of a turn, 60 to the
// recall of a message it does not wait for, and 1.5 at the end of a session it waits for.
const (
	defaultHook = 8 * time.Second
	// defaultRecap lets a server on another continent answer the start of a session: over a new
	// connection, the TCP and TLS handshakes and the request take three round trips, about a
	// second in all at a quarter of a second each, and more on a slow network. Half of it would
	// leave such a machine on the recap it keeps about one start in three.
	defaultRecap  = 3 * time.Second
	defaultRecall = 300 * time.Millisecond
	defaultSend   = 3 * time.Second
	defaultEnd    = time.Second
	defaultAsync  = 5 * time.Second
	defaultWatch  = 50 * time.Second
	defaultPoll   = 250 * time.Millisecond
	// defaultInterrupted holds the hook of a message well under the second the user feels.
	defaultInterrupted = time.Second
)

// startSlack is what the start of a session takes past the budget of the recap: reading the recap
// it keeps and printing it.
const startSlack = 50 * time.Millisecond

// appendBudget bounds the queuing of a record once it is built, past the budget of its hook when
// that ran out: a turn read is never lost to the time its hook took to clean it.
const appendBudget = 2 * time.Second

// withDefaults returns b, each budget left zero or less taking its default.
func (b Budgets) withDefaults() Budgets {
	for _, d := range []struct {
		budget   *time.Duration
		fallback time.Duration
	}{
		{&b.Hook, defaultHook},
		{&b.Recap, defaultRecap},
		{&b.Recall, defaultRecall},
		{&b.Send, defaultSend},
		{&b.End, defaultEnd},
		{&b.Async, defaultAsync},
		{&b.Watch, defaultWatch},
		{&b.Poll, defaultPoll},
		{&b.Interrupted, defaultInterrupted},
	} {
		if *d.budget <= 0 {
			*d.budget = d.fallback
		}
	}
	return b
}

// of returns the budget of the hook of a moment, which the agent waits for unless async, and which
// watches the recall of its message when watching.
func (b Budgets) of(moment agent.Moment, async, watching bool) time.Duration {
	switch moment {
	case agent.MomentSessionStart:
		return min(b.Recap+startSlack, b.Hook)
	case agent.MomentSessionEnd:
		if async {
			return min(b.Async, b.Hook)
		}
		return min(b.End, b.Hook)
	case agent.MomentUserMessage:
		if watching {
			return b.Watch
		}
	case agent.MomentAction, agent.MomentTurnEnd:
	}
	return b.Hook
}

// recallStart returns the budget of the start of a recall, by a hook the agent waits for unless
// async.
func (b Budgets) recallStart(async bool) time.Duration {
	if async {
		return b.Async
	}
	return b.Recall
}
