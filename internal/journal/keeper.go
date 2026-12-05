package journal

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/search"
	"github.com/hubloo/remember/internal/store"
)

// keeper is the records.Keeper of the journal entries, bound to a unit of work: each entry it
// writes, rewrites or deletes changes its document in the same unit of work.
type keeper struct {
	entries   Entries
	documents search.Documents
}

// NewKeeper returns the records.KindKeeper of the journal entries, which writes their documents
// with documents, both bound to the unit of work of the caller.
func NewKeeper(entries store.Repository[Entries], documents store.Repository[search.Documents]) records.KindKeeper {
	return records.KindKeeper{
		Kind: store.KindJournalEntry,
		Keeper: func(tx store.Tx) records.Keeper {
			return &keeper{entries: entries(tx), documents: documents(tx)}
		},
	}
}

func (k *keeper) Get(ctx context.Context, person int64, ids []int64) ([]records.Record, error) {
	found, err := k.entries.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	out := make([]records.Record, 0, len(found))
	for _, e := range found {
		out = append(out, record(e))
	}
	return out, nil
}

// Restore writes the entry without its turn, its machine or its files, which a restored record
// does not have.
func (k *keeper) Restore(ctx context.Context, person int64, r records.Restored) (int64, error) {
	if r.Kind != store.KindJournalEntry {
		return 0, fmt.Errorf("%w: a record of kind %q is not a journal entry", records.ErrInvalidRestore, r.Kind)
	}
	if err := r.Validate(); err != nil {
		return 0, err
	}
	id, found, err := k.entries.Find(ctx, person, r.Project.Key, r.CreatedAt, r.Text)
	if err != nil || found {
		return id, err
	}
	e := Entry{
		Session:   r.Session,
		Project:   r.Project,
		Genre:     r.Genre,
		Line:      r.Text,
		Why:       r.Why,
		CreatedAt: r.CreatedAt,
	}
	if e.ID, err = k.entries.Add(ctx, person, e); err != nil {
		return 0, err
	}
	if err := k.documents.Put(ctx, person, document(e)); err != nil {
		return 0, err
	}
	return e.ID, nil
}

func (k *keeper) Delete(ctx context.Context, person, id int64) (records.Text, error) {
	e, err := k.one(ctx, person, id)
	if err != nil {
		return records.Text{}, err
	}
	if err := k.entries.Delete(ctx, person, id); err != nil {
		return records.Text{}, err
	}
	if err := k.documents.Delete(ctx, person, id); err != nil {
		return records.Text{}, err
	}
	return text(e), nil
}

func (k *keeper) Texts(ctx context.Context, person int64, ids []int64) ([]records.Text, error) {
	found, err := k.entries.Get(ctx, person, ids)
	if err != nil {
		return nil, err
	}
	out := make([]records.Text, 0, len(found))
	for _, e := range found {
		out = append(out, text(e))
	}
	return out, nil
}

// Rewrite replaces the line and the why the text holds; a field it does not hold stays as it was.
func (k *keeper) Rewrite(ctx context.Context, person int64, t records.Text) error {
	e, err := k.one(ctx, person, t.ID)
	if err != nil {
		return err
	}
	if line, ok := t.Fields[records.FieldLine]; ok {
		e.Line = line
	}
	if why, ok := t.Fields[records.FieldWhy]; ok {
		e.Why = why
	}
	if err := k.entries.Update(ctx, person, e); err != nil {
		return err
	}
	return k.documents.Put(ctx, person, document(e))
}

func (k *keeper) OfSessions(ctx context.Context, person int64, sessions []records.SessionKey) ([]int64, error) {
	return k.entries.OfSessions(ctx, person, sessions)
}

// one returns the entry id; records.ErrNotFound when the person holds none.
func (k *keeper) one(ctx context.Context, person, id int64) (Entry, error) {
	found, err := k.entries.Get(ctx, person, []int64{id})
	if err != nil {
		return Entry{}, err
	}
	if len(found) == 0 {
		return Entry{}, records.ErrNotFound
	}
	return found[0], nil
}
