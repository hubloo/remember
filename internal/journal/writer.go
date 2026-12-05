package journal

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/jobs"
	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// maxOutputTokens bounds the answer of the journal writer: an entry is three short fields, and the
// bound leaves the model room to think.
const maxOutputTokens = 4096

// writer writes the entry of each turn with the strong model.
type writer struct {
	store     store.Store
	traces    store.Repository[Traces]
	entries   store.Repository[Entries]
	documents store.Repository[search.Documents]
	model     model.Model
}

// NewWriter returns the Writer that asks the strong model of models for the entry of each turn,
// and writes it with entries and documents, deleting its trace with traces, in units of work of s.
func NewWriter(
	s store.Store,
	traces store.Repository[Traces],
	entries store.Repository[Entries],
	documents store.Repository[search.Documents],
	models model.Registry,
) (Writer, error) {
	strong, err := models.Model(model.Strong)
	if err != nil {
		return nil, fmt.Errorf("give the journal writer its model: %w", err)
	}
	return &writer{store: s, traces: traces, entries: entries, documents: documents, model: strong}, nil
}

// Write reads the trace, asks the model outside any unit of work, which would hold the writes of
// the server back for the whole call, then keeps what it answered.
func (w *writer) Write(ctx context.Context, person, id int64) error {
	var p Pending
	if err := w.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		p, err = w.traces(tx).Get(ctx, person, id)
		return err
	}); err != nil {
		return fmt.Errorf("read the trace of a turn: %w", err)
	}
	e, written, err := w.ask(ctx, p.Trace)
	if err != nil {
		return err
	}
	if written {
		e.Session, e.Turn, e.Project = p.Trace.Session, p.Trace.Turn, p.Trace.Project
		e.Machine, e.CreatedAt = p.Machine, p.Trace.EndedAt
	}
	if err := w.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		return w.keep(ctx, tx, person, p.ID, e, written)
	}); err != nil {
		return fmt.Errorf("keep the entry of a turn: %w", err)
	}
	return nil
}

// ask returns the entry the model writes for t, or false for a trivial turn.
func (w *writer) ask(ctx context.Context, t Trace) (Entry, bool, error) {
	input, err := prompt(t, promptBudget)
	if err != nil {
		return Entry{}, false, err
	}
	// The recall and remember, which an agent waits for, go before the journal; the ends of the
	// sessions, which wait for the journal of their turns, after it.
	resp, err := w.model.Complete(jobs.WithPriority(ctx, jobs.PriorityJournal), model.Request{
		System:          system,
		Prompt:          input,
		MaxOutputTokens: maxOutputTokens,
		Schema:          schema,
	})
	if err != nil {
		return Entry{}, false, fmt.Errorf("ask the journal writer: %w", err)
	}
	return parse(resp.Text, t)
}

// keep writes e and its document when written, and deletes the trace id, in the unit of work tx.
// A trace no longer pending was written by another run since it was read: nothing is written
// twice.
func (w *writer) keep(ctx context.Context, tx store.Tx, person, id int64, e Entry, written bool) error {
	traces := w.traces(tx)
	if _, err := traces.Get(ctx, person, id); err != nil {
		return err
	}
	if written {
		entryID, err := w.entries(tx).Add(ctx, person, e)
		if err != nil {
			return err
		}
		e.ID = entryID
		if err := w.documents(tx).Put(ctx, person, document(e)); err != nil {
			return err
		}
	}
	return traces.Delete(ctx, person, id)
}
