package hook

import (
	"time"

	"github.com/hubloo/remember/internal/agent"
)

// Budgets bound the time of the hooks, each well under the time the agent gives its hook, which
// kills a hook that takes longer and would wait for it all that time: the agent never waits for
// Remember longer than a budget.
type Budgets struct {
	// Hook bounds any hook, whatever it does.
	Hook time.Duration
	// Recap bounds the start of a session, from the start of its hook to the recap: the project
	// told and the server's answer. Past it, the hook prints the recap it keeps, and ends within
	// startSlack; the queues it sends once it printed the server's take what the budget left.
	Recap time.Duration
	// Recall bounds each call of the recall: its start, and each question whether it is ready.
	Recall time.Duration
	// Send bounds the sending of the queues at the end of a turn.
	Send time.Duration
	// End bounds the end of a session, which the agent gives a short time.
	End time.Duration
}

// The default budgets. The agent gives its hooks 10 seconds, 30 at the end of a turn, and 1.5 at
// the end of a session.
const (
	defaultHook   = 8 * time.Second
	defaultRecap  = 1500 * time.Millisecond
	defaultRecall = 300 * time.Millisecond
	defaultSend   = 3 * time.Second
	defaultEnd    = time.Second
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
	} {
		if *d.budget <= 0 {
			*d.budget = d.fallback
		}
	}
	return b
}

// of returns the budget of the hook of a moment.
func (b Budgets) of(moment agent.Moment) time.Duration {
	switch moment {
	case agent.MomentSessionStart:
		return min(b.Recap+startSlack, b.Hook)
	case agent.MomentSessionEnd:
		return min(b.End, b.Hook)
	case agent.MomentUserMessage, agent.MomentAction, agent.MomentTurnEnd:
	}
	return b.Hook
}
