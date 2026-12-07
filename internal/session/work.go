package session

import (
	"context"
	"errors"
	"fmt"
	"time"

	"go.uber.org/fx"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/journal"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

// endWorkers is how many ends of sessions the work runs at once.
const endWorkers = 2

// WorkParams are what the work of the ends needs.
type WorkParams struct {
	fx.In

	Store    store.Store
	Sessions store.Repository[Sessions]
	Traces   store.Repository[journal.Traces]
	Ender    Ender
}

// endWork is the work `session.end`: the ends due, each keyed by its records.Job.
type endWork struct {
	p   WorkParams
	now func() time.Time
}

// NewEndWork returns the work of the ends of the sessions, which the runner of internal/jobs runs.
func NewEndWork(p WorkParams) jobs.Work {
	return newEndWork(p, time.Now)
}

func newEndWork(p WorkParams, now func() time.Time) *endWork {
	return &endWork{p: p, now: now}
}

func (w *endWork) Name() string {
	return WorkName
}

// Due gives the ends due whose session has no trace pending: until then, the end would write
// nothing. It reads more of them while those it leaves out keep it below limit.
func (w *endWork) Due(ctx context.Context, limit int) ([]string, error) {
	if limit < 1 {
		return nil, nil
	}
	now := w.now()
	var keys []string
	err := w.p.Store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		sessions, traces := w.p.Sessions(tx), w.p.Traces(tx)
		read := 0
		for asked := limit; ; asked *= 2 {
			due, err := sessions.Due(ctx, now, asked)
			if err != nil {
				return err
			}
			for _, job := range due[read:] {
				held, err := heldBack(ctx, sessions, traces, job)
				if err != nil {
					return err
				}
				if !held {
					keys = append(keys, job.Key())
				}
				if len(keys) == limit {
					return nil
				}
			}
			if len(due) < asked {
				return nil
			}
			read = len(due)
		}
	})
	if err != nil {
		return nil, fmt.Errorf("find the ends due: %w", err)
	}
	return keys, nil
}

// heldBack tells whether a trace of the session of job is pending, which holds its end back.
func heldBack(ctx context.Context, sessions Sessions, traces journal.Traces, job records.Job) (bool, error) {
	s, err := sessions.Get(ctx, job.Person, job.ID)
	if err != nil {
		return false, err
	}
	pending, err := traces.Pending(ctx, job.Person, s.Key)
	return pending > 0, err
}

// Run ends the session of key, its call of the model with the priority of the ends of sessions. A
// session gone with its person is no failure; a model that cannot be reached is an outage, which
// the runner waits out without counting it, and one that cannot be reached with the credentials the
// work of the person runs with, theirs or the server's, holds the session, while the sessions that
// run with other credentials go on.
func (w *endWork) Run(ctx context.Context, key string) error {
	job, err := records.ParseJob(key)
	if err != nil {
		return err
	}
	err = w.p.Ender.End(jobs.WithPriority(ctx, jobs.PrioritySessionEnd), job.Person, job.ID)
	switch {
	case errors.Is(err, ErrSessionNotFound):
		return nil
	case errors.Is(err, model.ErrCredentialsUnavailable):
		return jobs.Held(job.Person, err)
	case errors.Is(err, model.ErrUnavailable):
		return fmt.Errorf("%w: %w", jobs.ErrLater, err)
	}
	return err
}
