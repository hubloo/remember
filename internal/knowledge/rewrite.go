package knowledge

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/hubloo/remember/internal/model"
	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func (m *memory) Rewrite(ctx context.Context, person, id int64) error {
	done, err := m.rewriteTurns.take(ctx, person)
	if err != nil {
		return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
	}
	defer done()
	if err := m.rewrite(ctx, person, id); err != nil {
		return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
	}
	return nil
}

// item is a record or a draft a rewrite gives the model.
type item struct {
	// key is its id in the prompt: the id of a record, or "draft-" and the row of a draft, which no
	// id of a record can be.
	key string
	// text is its fields of text; for a draft, its row and the kind of a fact.
	text  records.Text
	draft bool
}

// rewrite does the rewrite id of the person, whose turn the caller holds.
func (m *memory) rewrite(ctx context.Context, person, id int64) error {
	var w Rewrite
	var items []item
	if err := m.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		if w, err = m.rewrites(tx).Get(ctx, person, id); err != nil {
			return err
		}
		items, err = m.items(ctx, tx, person, w)
		return err
	}); err != nil {
		return err
	}
	var rewritten, missed []item
	if len(items) > 0 {
		var failure error
		if rewritten, missed, failure = m.answer(ctx, person, w.Forgotten, items); failure != nil {
			// An outage, credentials the work of the person runs with that fail, or the end of the
			// run, is no fault of the model.
			if errors.Is(failure, model.ErrUnavailable) || errors.Is(failure, model.ErrCredentialsUnavailable) ||
				ctx.Err() != nil {
				return failure
			}
			misses, err := m.miss(ctx, person, id)
			if err != nil {
				return errors.Join(failure, err)
			}
			if misses < RewriteMisses {
				return failure
			}
		}
	}
	if err := m.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		for _, it := range rewritten {
			if err := m.write(ctx, tx, person, it); err != nil {
				return err
			}
		}
		for _, it := range missed {
			if err := m.empty(ctx, tx, person, it); err != nil {
				return err
			}
		}
		// The end of the rewrite takes the last copies of what was forgotten out of the records and
		// their documents, and drops the forgotten text it kept: the purge of the index of the
		// forget, and of what the rewrite changed, waits for it, however it ends.
		if err := m.documents(tx).Forgotten(ctx, person); err != nil {
			return err
		}
		return m.rewrites(tx).Delete(ctx, person, id)
	}); err != nil {
		return err
	}
	if len(missed) > 0 {
		var emptied, deleted []int64
		for _, it := range missed {
			if it.draft {
				deleted = append(deleted, it.text.ID)
			} else {
				emptied = append(emptied, it.text.ID)
			}
		}
		m.log.Warn().Int64("person", person).Int64("rewrite", id).Ints64("records", emptied).
			Ints64("drafts", deleted).Msg("the model kept failing a rewrite: its records left out are emptied")
	}
	if len(w.Drafts) > 0 {
		m.waker.Wake(MergeWorkName)
	}
	return nil
}

// items returns the records and the drafts of w the person still holds, the records first, each in
// the order of w: a record forgotten since, or a draft deleted, is left out.
func (m *memory) items(ctx context.Context, tx store.Tx, person int64, w Rewrite) ([]item, error) {
	texts, err := m.texts(ctx, tx, person, w.Records)
	if err != nil {
		return nil, err
	}
	items := make([]item, 0, len(texts)+len(w.Drafts))
	for _, t := range texts {
		items = append(items, item{key: formatID(t.ID), text: t})
	}
	for _, row := range w.Drafts {
		d, err := m.drafts(tx).Get(ctx, person, row)
		if errors.Is(err, ErrDraftNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		items = append(items, item{key: "draft-" + formatID(row), draft: true, text: records.Text{
			ID: row, Kind: store.KindFact, Fields: map[string]string{records.FieldStatement: d.Statement, records.FieldWhy: d.Why},
		}})
	}
	return items, nil
}

// texts returns the texts of the records of ids the person still holds, in the order of ids: a
// record forgotten since is left out.
func (m *memory) texts(ctx context.Context, tx store.Tx, person int64, ids []int64) ([]records.Text, error) {
	var kinds []store.Kind
	byKind := map[store.Kind][]int64{}
	for _, id := range ids {
		kind, err := tx.IDs().Kind(ctx, person, id)
		if errors.Is(err, store.ErrIDNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		if _, seen := byKind[kind]; !seen {
			kinds = append(kinds, kind)
		}
		byKind[kind] = append(byKind[kind], id)
	}
	found := map[int64]records.Text{}
	for _, kind := range kinds {
		keeper, err := m.keepers.Of(tx, kind)
		if err != nil {
			return nil, err
		}
		texts, err := keeper.Texts(ctx, person, byKind[kind])
		if err != nil {
			return nil, err
		}
		for _, t := range texts {
			found[t.ID] = t
		}
	}
	var out []records.Text
	for _, id := range ids {
		if t, ok := found[id]; ok {
			out = append(out, t)
			delete(found, id)
		}
	}
	return out, nil
}

// answer asks the strong model for items of person without what forgotten said, and returns those
// it rewrote, each with the fields of text the answer gives it, and those it missed. It leaves out
// an item the answer left as it was, whose document keeps its vector. An answer that leaves out an
// item, or a field of one, fails: what the forgotten record said could stay in it. An answer that
// cannot be read misses every item. An id the prompt did not give is ignored.
func (m *memory) answer(ctx context.Context, person int64, forgotten records.Text, items []item) ([]item, []item, error) {
	var answer rewritingAnswer
	if err := ask(ctx, m.model, person, rewriting, newRewritingInput(forgotten, items), &answer); err != nil {
		return nil, items, err
	}
	byKey := map[string]map[string]string{}
	for _, r := range answer.Records {
		byKey[answeredID(r["id"])] = r
	}
	var rewritten, missed []item
	for _, it := range items {
		fields, whole := wholeFields(it.text.Kind, byKey[it.key])
		switch {
		case !whole:
			missed = append(missed, it)
		case !maps.Equal(fields, it.text.Fields):
			it.text.Fields = fields
			rewritten = append(rewritten, it)
		}
	}
	if len(missed) > 0 {
		return rewritten, missed, fmt.Errorf("%w: the answer leaves out a record or a field of one", unfollowed(rewriting))
	}
	return rewritten, nil, nil
}

// wholeFields returns the fields of text of kind the answer r gives, and whether it gives them
// all.
func wholeFields(kind store.Kind, r map[string]string) (map[string]string, bool) {
	if r == nil {
		return nil, false
	}
	fields := map[string]string{}
	for _, field := range records.TextFields(kind) {
		value, ok := r[field]
		if !ok {
			return nil, false
		}
		fields[field] = value
	}
	return fields, true
}

// miss counts a miss of the rewrite id, in a unit of work of its own, and returns its misses.
func (m *memory) miss(ctx context.Context, person, id int64) (int, error) {
	var misses int
	if err := m.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		misses, err = m.rewrites(tx).Miss(ctx, person, id)
		return err
	}); err != nil {
		return 0, err
	}
	return misses, nil
}

// write writes the fields of text it was rewritten with: a record through its records.Keeper, with
// its document, a draft in place. One forgotten or deleted since is left out.
func (m *memory) write(ctx context.Context, tx store.Tx, person int64, it item) error {
	if it.draft {
		err := m.drafts(tx).Update(ctx, person, Draft{
			ID: it.text.ID, Statement: it.text.Fields[records.FieldStatement], Why: it.text.Fields[records.FieldWhy],
		})
		if errors.Is(err, ErrDraftNotFound) {
			return nil
		}
		return err
	}
	keeper, err := m.keepers.Of(tx, it.text.Kind)
	if err != nil {
		return err
	}
	if err := keeper.Rewrite(ctx, person, it.text); err != nil && !errors.Is(err, records.ErrNotFound) {
		return err
	}
	return nil
}

// empty forgets more of an item the model missed for the last time: a record keeps its id with its
// fields of text empty and no document, so that no search finds it, and a draft is deleted. One
// forgotten or deleted since is left out.
func (m *memory) empty(ctx context.Context, tx store.Tx, person int64, it item) error {
	if it.draft {
		if err := m.drafts(tx).Delete(ctx, person, it.text.ID); err != nil && !errors.Is(err, ErrDraftNotFound) {
			return err
		}
		return nil
	}
	keeper, err := m.keepers.Of(tx, it.text.Kind)
	if err != nil {
		return err
	}
	empty := records.Text{ID: it.text.ID, Kind: it.text.Kind, Session: it.text.Session, Fields: map[string]string{}}
	for _, field := range records.TextFields(it.text.Kind) {
		empty.Fields[field] = ""
	}
	err = keeper.Rewrite(ctx, person, empty)
	if errors.Is(err, records.ErrNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	if err := m.documents(tx).Delete(ctx, person, it.text.ID); err != nil {
		return fmt.Errorf("drop the document of an emptied record: %w", err)
	}
	return nil
}
