package knowledge

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func (m *memory) Forget(ctx context.Context, person, id int64) (Forgotten, error) {
	// No draft is merged as it is forgotten: the merge under way ends first, and those that follow
	// leave out the drafts the rewrite holds.
	release, err := m.mergeTurns.take(ctx, person)
	if err != nil {
		return Forgotten{}, fmt.Errorf("forget a record: %w", err)
	}
	var done Forgotten
	var queued bool
	err = m.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		kind, err := tx.IDs().Kind(ctx, person, id)
		if errors.Is(err, store.ErrIDNotFound) {
			return fmt.Errorf("the record %d: %w", id, records.ErrNotFound)
		}
		if err != nil {
			return err
		}
		keeper, err := m.keepers.Of(tx, kind)
		if err != nil {
			return err
		}
		// The sources of a fact are not among its fields of text: they are read before it goes.
		var sources []int64
		if kind == store.KindFact {
			found, err := m.facts(tx).Get(ctx, person, []int64{id})
			if err != nil {
				return err
			}
			for _, f := range found {
				sources = f.Sources
			}
		}
		forgotten, err := keeper.Delete(ctx, person, id)
		if err != nil {
			return err
		}
		rewritten, err := m.unlink(ctx, tx, person, forgotten, sources)
		if err != nil {
			return err
		}
		var drafts []int64
		if kind == store.KindJournalEntry {
			if drafts, err = m.unlinkDrafts(ctx, tx, person, id); err != nil {
				return err
			}
		}
		// The full-text index keeps the first letters of some of its words until a purge, asked for
		// with the forget so that no stop of the server loses it. A forget that queues a rewrite
		// leaves the ask to its end: until then the rewrite keeps the forgotten text, and the
		// records it rewrites hold it, which a purge would index again as they are.
		if len(rewritten) == 0 && len(drafts) == 0 {
			if err := m.documents(tx).Forgotten(ctx, person); err != nil {
				return err
			}
		} else {
			w := Rewrite{Forgotten: forgotten, Records: rewritten, Drafts: drafts}
			if _, err := m.rewrites(tx).Add(ctx, person, w); err != nil {
				return err
			}
			queued = true
		}
		done = Forgotten{ID: id, Rewritten: rewritten}
		return nil
	})
	release()
	if err != nil {
		return Forgotten{}, fmt.Errorf("forget a record: %w", err)
	}
	if queued {
		m.waker.Wake(RewriteWorkName)
	}
	var dropped []error
	for _, d := range m.droppers {
		if err := d.Drop(ctx, person, id); err != nil {
			dropped = append(dropped, err)
		}
	}
	if err := errors.Join(dropped...); err != nil {
		return Forgotten{}, fmt.Errorf("drop a forgotten record from memory: %w", err)
	}
	return done, nil
}

// unlink unties the records of the person from the record t, forgotten, and returns the ids of
// those it came from or produced, which the rewrite takes it out of (docs/memory.md, forgetting):
// for an entry, the facts it is a source of and the summaries of its session; for a summary, the
// entries of its session; for a thread, the entries and the summaries of its session; for a fact,
// the entries among its sources the person still holds, and the summaries of their sessions.
func (m *memory) unlink(ctx context.Context, tx store.Tx, person int64, t records.Text, sources []int64) ([]int64, error) {
	var ids []int64
	switch t.Kind {
	case store.KindJournalEntry:
		facts, err := m.facts(tx).SourcedBy(ctx, person, t.ID)
		if err != nil {
			return nil, err
		}
		summaries, err := m.ofSessions(ctx, tx, person, store.KindSessionSummary, t.Session)
		if err != nil {
			return nil, err
		}
		ids = append(ids, facts...)
		ids = append(ids, summaries...)
		if err := m.facts(tx).DropSource(ctx, person, t.ID); err != nil {
			return nil, err
		}
	case store.KindSessionSummary:
		entries, err := m.ofSessions(ctx, tx, person, store.KindJournalEntry, t.Session)
		if err != nil {
			return nil, err
		}
		ids = entries
	case store.KindThread:
		for _, kind := range []store.Kind{store.KindJournalEntry, store.KindSessionSummary} {
			of, err := m.ofSessions(ctx, tx, person, kind, t.Session)
			if err != nil {
				return nil, err
			}
			ids = append(ids, of...)
		}
	case store.KindFact:
		var err error
		if ids, err = m.sources(ctx, tx, person, sources); err != nil {
			return nil, err
		}
		if err := m.facts(tx).ClearReplacedBy(ctx, person, t.ID); err != nil {
			return nil, err
		}
	}
	slices.Sort(ids)
	ids = slices.DeleteFunc(slices.Compact(ids), func(id int64) bool { return id == t.ID })
	if len(ids) == 0 {
		return nil, nil
	}
	return ids, nil
}

// unlinkDrafts takes the forgotten entry out of the drafts it is a source of: it deletes those it
// was the only source of, and returns the rows of the others, which wait for the rewrite.
func (m *memory) unlinkDrafts(ctx context.Context, tx store.Tx, person, entry int64) ([]int64, error) {
	rows, err := m.drafts(tx).SourcedBy(ctx, person, entry)
	if err != nil {
		return nil, err
	}
	var held []int64
	for _, row := range rows {
		d, err := m.drafts(tx).Get(ctx, person, row)
		if err != nil {
			return nil, err
		}
		if slices.ContainsFunc(d.Sources, func(source int64) bool { return source != entry }) {
			held = append(held, row)
			continue
		}
		if err := m.drafts(tx).Delete(ctx, person, row); err != nil {
			return nil, err
		}
	}
	if err := m.drafts(tx).DropSource(ctx, person, entry); err != nil {
		return nil, err
	}
	return held, nil
}

// sources returns the entries among sources the person still holds, and the summaries of their
// sessions.
func (m *memory) sources(ctx context.Context, tx store.Tx, person int64, sources []int64) ([]int64, error) {
	if len(sources) == 0 {
		return nil, nil
	}
	keeper, err := m.keepers.Of(tx, store.KindJournalEntry)
	if err != nil {
		return nil, err
	}
	entries, err := keeper.Texts(ctx, person, sources)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, 0, len(entries))
	sessions := make([]records.SessionKey, 0, len(entries))
	for _, e := range entries {
		ids = append(ids, e.ID)
		sessions = append(sessions, e.Session)
	}
	summaries, err := m.ofSessions(ctx, tx, person, store.KindSessionSummary, sessions...)
	if err != nil {
		return nil, err
	}
	return append(ids, summaries...), nil
}

// ofSessions returns the ids of the records of kind the sessions wrote, a zero session left out.
func (m *memory) ofSessions(ctx context.Context, tx store.Tx, person int64, kind store.Kind, sessions ...records.SessionKey) ([]int64, error) {
	sessions = slices.DeleteFunc(slices.Clone(sessions), records.SessionKey.IsZero)
	slices.SortFunc(sessions, func(a, b records.SessionKey) int {
		return cmp.Or(cmp.Compare(a.Agent, b.Agent), cmp.Compare(a.ID, b.ID))
	})
	sessions = slices.Compact(sessions)
	if len(sessions) == 0 {
		return nil, nil
	}
	keeper, err := m.keepers.Of(tx, kind)
	if err != nil {
		return nil, err
	}
	return keeper.OfSessions(ctx, person, sessions)
}
