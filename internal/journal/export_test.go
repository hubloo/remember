package journal

import (
	"time"
)

// WithClock returns j, a Journal of NewJournal, reading the time from now.
func WithClock(j Journal, now func() time.Time) Journal {
	j.(*journal).now = now
	return j
}

// PromptBudget is the most bytes of the input of the journal writer prompt.
const PromptBudget = promptBudget

// Prompt returns the input of the journal writer prompt for t, budget bytes at most.
func Prompt(t Trace, budget int) (string, error) {
	return prompt(t, budget)
}
