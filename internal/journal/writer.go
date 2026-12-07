package journal

import (
	"context"
	"errors"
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
	e, written, err := w.ask(ctx, person, p.Trace)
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

// ask returns the entry the model writes for t, a turn of person, or false for a trivial turn. The
// budget of the prompt counts bytes and the model reads tokens: a turn the model finds too long
// anyway, dense in tokens, is asked again once, cut to half the budget.
func (w *writer) ask(ctx context.Context, person int64, t Trace) (Entry, bool, error) {
	resp, err := w.complete(ctx, person, t, promptBudget)
	if errors.Is(err, model.ErrPromptTooLong) {
		resp, err = w.complete(ctx, person, t, promptBudget/2)
	}
	if err != nil {
		return Entry{}, false, err
	}
	return parse(resp.Text, t)
}

// complete asks the model for the entry of t, a turn of person, its input budget bytes at most.
func (w *writer) complete(ctx context.Context, person int64, t Trace, budget int) (model.Response, error) {
	input, err := prompt(t, budget)
	if err != nil {
		return model.Response{}, err
	}
	// The recall and remember, which an agent waits for, go before the journal; the ends of the
	// sessions, which wait for the journal of their turns, after it.
	resp, err := w.model.Complete(jobs.WithPriority(ctx, jobs.PriorityJournal), model.Request{
		System:          system,
		Prompt:          input,
		MaxOutputTokens: maxOutputTokens,
		Schema:          schema,
		Person:          person,
	})
	if err != nil {
		return model.Response{}, fmt.Errorf("ask the journal writer: %w", err)
	}
	return resp, nil
}

// keep deletes the trace id, and writes e and its document when written, in the unit of work tx.
// A trace no longer pending was written by another run since it was read: nothing is written
// twice. Deleting first tells it without reading the trace again under the lock of the write.
func (w *writer) keep(ctx context.Context, tx store.Tx, person, id int64, e Entry, written bool) error {
	if err := w.traces(tx).Delete(ctx, person, id); err != nil {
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
	return nil
}
