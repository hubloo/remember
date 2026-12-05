package app

import (
	"context"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/session"
)

// endsFollowTheJournal wakes the work of the ends of the sessions after each trace the journal
// journals or finds trivial: the end of a session waits for its last pending trace, and would
// otherwise wait for the next poll of the runner once that trace is done. The work of the ends
// reads which ends are due, so that a wake with none due costs a read.
var endsFollowTheJournal = fx.Decorate(wakeEnds)

// wakeEnds returns w wrapped, so that it wakes the work of the ends with waker after each trace it
// journals or finds trivial.
func wakeEnds(w journal.Writer, waker jobs.Waker) journal.Writer {
	return endWaker{writer: w, waker: waker}
}

// endWaker is a journal.Writer that wakes the work of the ends after each trace it journals or
// finds trivial.
type endWaker struct {
	writer journal.Writer
	waker  jobs.Waker
}

func (e endWaker) Write(ctx context.Context, person, id int64) error {
	if err := e.writer.Write(ctx, person, id); err != nil {
		return err //nolint:wrapcheck // the error of the writer, as the work reads it
	}
	e.waker.Wake(session.WorkName)
	return nil
}
