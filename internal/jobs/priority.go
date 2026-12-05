package jobs

import "context"

// Priority is how soon a call of a model is served among the calls that wait for the model of its
// role: the greater first. Its zero value is the priority of the rest.
type Priority int

// The priorities of the calls of the models, from the last served to the first (docs/memory.md).
const (
	// PriorityRest is the priority of a call no other names, the rewrites after a forget among
	// them, and of a call whose context carries none.
	PriorityRest Priority = iota
	// PrioritySessionEnd is the priority of the end of a session and of the merges of its facts.
	PrioritySessionEnd
	// PriorityJournal is the priority of the journal entry of a turn.
	PriorityJournal
	// PriorityRemember is the priority of a fact an agent asks to remember, which the agent waits
	// for.
	PriorityRemember
	// PriorityRecall is the priority of the recall of a message, which the agent waits for before
	// it acts.
	PriorityRecall
)

// interactive tells whether an agent waits for the calls of priority p: the recall and remember,
// whose share of each model the work in the background never takes.
func (p Priority) interactive() bool {
	return p >= PriorityRemember
}

type priorityKey struct{}

// WithPriority returns ctx, whose calls of a model are served with priority p.
func WithPriority(ctx context.Context, p Priority) context.Context {
	return context.WithValue(ctx, priorityKey{}, p)
}

// PriorityOf returns the priority ctx carries, PriorityRest when it carries none.
func PriorityOf(ctx context.Context) Priority {
	p, _ := ctx.Value(priorityKey{}).(Priority)
	return p
}
