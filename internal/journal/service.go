package journal

import (
	"context"
	"fmt"
	"time"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/store"
)

// journal takes the traces the machines send, each in a unit of work that records its turn in its
// session.
type journal struct {
	store    store.Store
	traces   store.Repository[Traces]
	sessions store.Repository[Sessions]
	waker    jobs.Waker
	now      func() time.Time
}

// NewJournal returns the Journal that keeps the traces with traces and records their turns with
// sessions, both bound to the units of work of s, and wakes the work WorkName with waker for each
// trace it keeps.
func NewJournal(s store.Store, traces store.Repository[Traces], sessions store.Repository[Sessions], waker jobs.Waker) Journal {
	return &journal{store: s, traces: traces, sessions: sessions, waker: waker, now: time.Now}
}

// Store keeps the trace only when its session takes its turn: a turn at or below the turns the
// session received is held already, pending or journaled, and a trace journaled since is not kept
// again. Once the trace is kept, the writer is woken rather than left to its next poll.
func (j *journal) Store(ctx context.Context, person, machine int64, t Trace) error {
	if err := t.Validate(); err != nil {
		return err
	}
	var received bool
	err := j.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		received, err = j.sessions(tx).Receive(ctx, person, Turn{
			Session:    t.Session,
			Index:      t.Turn,
			Machine:    machine,
			Project:    t.Project,
			ReceivedAt: j.now(),
		})
		if err != nil || !received {
			return err
		}
		_, err = j.traces(tx).Add(ctx, person, machine, t)
		return err
	})
	if err != nil {
		return fmt.Errorf("store a trace: %w", err)
	}
	if received {
		j.waker.Wake(WorkName)
	}
	return nil
}
