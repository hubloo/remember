package journal

import (
	"context"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// WorkName names the work in the background of the journal, its writer: the runner of
// internal/jobs keeps the attempts of each trace under it, by the key of its records.Job.
const WorkName = "journal.write"

// work is the work WorkName: the oldest pending traces of every person, each run writing the
// entry of one.
type work struct {
	store  store.Store
	traces store.Repository[Traces]
	writer Writer
}

// NewWork returns the work WorkName, which finds the pending traces with traces, in units of work
// of s, and writes the entry of each with w.
func NewWork(s store.Store, traces store.Repository[Traces], w Writer) jobs.Work {
	return &work{store: s, traces: traces, writer: w}
}

func (w *work) Name() string { return WorkName }

// Due gives each trace by the key of its records.Job: its person and its row, nothing it holds.
func (w *work) Due(ctx context.Context, limit int) ([]string, error) {
	var due []records.Job
	if err := w.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		due, err = w.traces(tx).Due(ctx, limit)
		return err
	}); err != nil {
		return nil, fmt.Errorf("find the pending traces: %w", err)
	}
	keys := make([]string, 0, len(due))
	for _, j := range due {
		keys = append(keys, j.Key())
	}
	return keys, nil
}

// Run writes the entry of the trace key names. A trace no longer pending was written already, a
// strong model that cannot be reached is an outage, not a failure of the trace, and one that cannot
// be reached with the credentials the work of the person runs with, theirs or the server's, holds
// the trace, while the traces that run with other credentials go on.
func (w *work) Run(ctx context.Context, key string) error {
	j, err := records.ParseJob(key)
	if err != nil {
		return err
	}
	err = w.writer.Write(ctx, j.Person, j.ID)
	switch {
	case errors.Is(err, ErrTraceNotFound):
		return nil
	case errors.Is(err, model.ErrCredentialsUnavailable):
		return jobs.Held(j.Person, err)
	case errors.Is(err, model.ErrUnavailable):
		return fmt.Errorf("%w: %w", jobs.ErrLater, err)
	default:
		return err
	}
}
