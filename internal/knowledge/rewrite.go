package knowledge

import (
	"context"
	"errors"
	"fmt"
	"maps"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func (m *memory) Rewrite(ctx context.Context, person, id int64) error {
	done, err := m.rewriteTurns.take(ctx, person)
	if err != nil {
		return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
	}
	defer done()
	var w Rewrite
	var texts []records.Text
	if err := m.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		if w, err = m.rewrites(tx).Get(ctx, person, id); err != nil {
			return err
		}
		texts, err = m.texts(ctx, tx, person, w.Records)
		return err
	}); err != nil {
		return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
	}
	var rewritten []records.Text
	if len(texts) > 0 {
		var answer rewritingAnswer
		if err := ask(ctx, m.model, rewriting, newRewritingInput(w.Forgotten, texts), &answer); err != nil {
			return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
		}
		if rewritten, err = changed(texts, answer); err != nil {
			return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
		}
	}
	if err := m.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		for _, t := range rewritten {
			keeper, err := m.keepers.Of(tx, t.Kind)
			if err != nil {
				return err
			}
			// A record forgotten since the model read it is left out.
			if err := keeper.Rewrite(ctx, person, t); err != nil && !errors.Is(err, records.ErrNotFound) {
				return err
			}
		}
		return m.rewrites(tx).Delete(ctx, person, id)
	}); err != nil {
		return fmt.Errorf("rewrite the records of a forgotten one: %w", err)
	}
	return nil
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

// changed returns the texts the answer of the rewrite rewrote, each with the fields of text the
// answer gives it; it leaves out a text the rewrite left as it was, whose document keeps its
// vector. An answer that leaves out a record given, or a field of one, is a failure: what the
// forgotten record said could stay in it. An id the prompt did not give is ignored.
func changed(texts []records.Text, answer rewritingAnswer) ([]records.Text, error) {
	byID := map[int64]map[string]string{}
	for _, r := range answer.Records {
		if id, ok := parseID(r["id"]); ok {
			byID[id] = r
		}
	}
	var out []records.Text
	for _, t := range texts {
		r, ok := byID[t.ID]
		if !ok {
			return nil, fmt.Errorf("%w: the answer leaves out a record", unfollowed(rewriting))
		}
		fields := make(map[string]string, len(t.Fields))
		for _, field := range records.TextFields(t.Kind) {
			value, ok := r[field]
			if !ok {
				return nil, fmt.Errorf("%w: the answer leaves out a field of a record", unfollowed(rewriting))
			}
			fields[field] = value
		}
		if maps.Equal(fields, t.Fields) {
			continue
		}
		t.Fields = fields
		out = append(out, t)
	}
	return out, nil
}
