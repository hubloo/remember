package knowledge

import (
	"context"
	"errors"
	"fmt"
	"slices"

	"github.com/hubloo/remember/internal/records"
	"github.com/hubloo/remember/internal/store"
)

func (m *memory) Merge(ctx context.Context, person, id int64) error {
	done, err := m.mergeTurns.take(ctx, person)
	if err != nil {
		return fmt.Errorf("merge a draft: %w", err)
	}
	defer done()
	var d Draft
	var held bool
	if err := m.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		if d, err = m.drafts(tx).Get(ctx, person, id); err != nil {
			return err
		}
		held, err = m.rewrites(tx).Holds(ctx, person, id)
		return err
	}); err != nil {
		return fmt.Errorf("merge a draft: %w", err)
	}
	if held {
		// It may still say what a forgotten entry said: the rewrite wakes the merges once done.
		return nil
	}
	if _, err := m.merge(ctx, person, d); err != nil {
		return fmt.Errorf("merge a draft: %w", err)
	}
	return nil
}

// errDraftChanged fails the merge of a draft rewritten while the model judged it, which the work
// in the background merges again.
var errDraftChanged = errors.New("the draft changed while the model judged it")

// merge merges d with the facts of its place, and writes what the verdict says in one unit of
// work, which deletes the draft d.ID when d has one. The caller holds the turn of the person.
func (m *memory) merge(ctx context.Context, person int64, d Draft) (Remembered, error) {
	verdict, target, err := m.judge(ctx, person, d)
	if err != nil {
		return Remembered{}, err
	}
	var done Remembered
	err = m.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		if d.ID != 0 {
			// The draft is read again: a forgotten entry may have left its sources, or the draft
			// may be gone, since the model judged it.
			current, err := m.drafts(tx).Get(ctx, person, d.ID)
			if err != nil {
				return err
			}
			if current.Statement != d.Statement || current.Why != d.Why {
				return errDraftChanged
			}
			d.Sources = current.Sources
			if err := m.drafts(tx).Delete(ctx, person, d.ID); err != nil {
				return err
			}
		}
		var err error
		done, err = m.apply(ctx, tx, person, d, verdict, target)
		return err
	})
	if err != nil {
		return Remembered{}, fmt.Errorf("write a merge: %w", err)
	}
	return done, nil
}

// judge returns the verdict of the merging of d, and the id of the fact it names. Without a
// candidate the fact is new, and the model is not asked; an id the model answers that names no
// candidate is ignored, and the fact is new.
func (m *memory) judge(ctx context.Context, person int64, d Draft) (Verdict, int64, error) {
	candidates, err := m.candidates(ctx, person, d)
	if err != nil {
		return "", 0, err
	}
	if len(candidates) == 0 {
		return VerdictNew, 0, nil
	}
	var answer mergingAnswer
	if err := ask(ctx, m.model, person, merging, newMergingInput(d, candidates), &answer); err != nil {
		return "", 0, err
	}
	verdict, err := ParseVerdict(answer.Outcome)
	if err != nil {
		return "", 0, unfollowed(merging)
	}
	id, ok := parseID(answer.ID)
	if verdict == VerdictNew || !ok || !slices.ContainsFunc(candidates, func(f Fact) bool { return f.ID == id }) {
		return VerdictNew, 0, nil
	}
	return verdict, id, nil
}

// candidates returns the facts of the place of d most similar to it, active or contested, the
// most similar first, Candidates at most.
func (m *memory) candidates(ctx context.Context, person int64, d Draft) ([]Fact, error) {
	hits, err := m.searcher.Similar(ctx, person, d.Place, d.Statement, Candidates)
	if err != nil {
		return nil, fmt.Errorf("find the facts similar to a draft: %w", err)
	}
	if len(hits) == 0 {
		return nil, nil
	}
	ids := make([]int64, len(hits))
	for i, h := range hits {
		ids[i] = h.ID
	}
	var found []Fact
	if err := m.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		var err error
		found, err = m.facts(tx).Get(ctx, person, ids)
		return err
	}); err != nil {
		return nil, fmt.Errorf("read the facts similar to a draft: %w", err)
	}
	var candidates []Fact
	for _, id := range ids {
		i := slices.IndexFunc(found, func(f Fact) bool { return f.ID == id })
		if i < 0 || found[i].Place != d.Place || !mergeable(found[i].State) || len(candidates) == Candidates ||
			slices.ContainsFunc(candidates, func(f Fact) bool { return f.ID == id }) {
			continue
		}
		candidates = append(candidates, found[i])
	}
	return candidates, nil
}

// mergeable tells whether a fact in state is one a new fact is compared with: active or
// contested, never replaced.
func mergeable(state records.State) bool {
	return state == records.StateActive || state == records.StateContested
}

// apply writes in tx what verdict says of d and of the fact target. A target forgotten or replaced
// since the model judged makes the fact new.
func (m *memory) apply(ctx context.Context, tx store.Tx, person int64, d Draft, verdict Verdict, target int64) (Remembered, error) {
	var old Fact
	if verdict != VerdictNew {
		found, err := m.facts(tx).Get(ctx, person, []int64{target})
		if err != nil {
			return Remembered{}, err
		}
		if len(found) == 0 || !mergeable(found[0].State) {
			verdict = VerdictNew
		} else {
			old = found[0]
		}
	}
	switch verdict {
	case VerdictKnown:
		return m.know(ctx, tx, person, d, old)
	case VerdictReplaces, VerdictContradicts:
		// What the user said stands against what was observed or inferred: a fact said by the user
		// replaces the old one, and a guess against one said by the user is dropped, as known
		// without its sources, so that a rule of the user never leaves the recap for a guess.
		// Between two guesses, a contradiction leaves both contested until a later fact settles it.
		switch {
		case d.Origin == records.OriginSaidByUser:
			return m.replace(ctx, tx, person, d, old.ID)
		case old.Origin == records.OriginSaidByUser:
			return Remembered{Outcome: OutcomeKnown, ID: old.ID}, nil
		case verdict == VerdictReplaces:
			return m.replace(ctx, tx, person, d, old.ID)
		default:
			return m.contest(ctx, tx, person, d, old)
		}
	case VerdictNew:
	}
	id, err := m.add(ctx, tx, person, d, records.StateActive)
	if err != nil {
		return Remembered{}, err
	}
	return Remembered{Outcome: OutcomeNew, ID: id}, nil
}

// know gives the fact old, which says what d says, the sources of d, and makes it active again
// when it was contested: d is not written.
func (m *memory) know(ctx context.Context, tx store.Tx, person int64, d Draft, old Fact) (Remembered, error) {
	if len(d.Sources) > 0 {
		if err := m.facts(tx).AddSources(ctx, person, old.ID, d.Sources); err != nil {
			return Remembered{}, err
		}
	}
	if old.State == records.StateContested {
		if err := m.setState(ctx, tx, person, old.ID, records.StateActive, 0); err != nil {
			return Remembered{}, err
		}
	}
	return Remembered{Outcome: OutcomeKnown, ID: old.ID}, nil
}

// replace writes d, active, and makes the fact old replaced by it.
func (m *memory) replace(ctx context.Context, tx store.Tx, person int64, d Draft, old int64) (Remembered, error) {
	id, err := m.add(ctx, tx, person, d, records.StateActive)
	if err != nil {
		return Remembered{}, err
	}
	if err := m.setState(ctx, tx, person, old, records.StateReplaced, id); err != nil {
		return Remembered{}, err
	}
	return Remembered{Outcome: OutcomeReplaced, ID: id, Replaced: old}, nil
}

// contest writes d, and makes it and the fact old contested.
func (m *memory) contest(ctx context.Context, tx store.Tx, person int64, d Draft, old Fact) (Remembered, error) {
	id, err := m.add(ctx, tx, person, d, records.StateContested)
	if err != nil {
		return Remembered{}, err
	}
	if old.State != records.StateContested {
		if err := m.setState(ctx, tx, person, old.ID, records.StateContested, 0); err != nil {
			return Remembered{}, err
		}
	}
	return Remembered{Outcome: OutcomeNew, ID: id}, nil
}

// add writes the fact of d in state, and its document, and returns its id.
func (m *memory) add(ctx context.Context, tx store.Tx, person int64, d Draft, state records.State) (int64, error) {
	f := Fact{
		Statement: d.Statement,
		Place:     d.Place,
		Project:   d.Project,
		Nature:    d.Nature,
		Origin:    d.Origin,
		Why:       d.Why,
		Sources:   d.Sources,
		State:     state,
		CreatedAt: d.CreatedAt,
	}
	var err error
	if f.ID, err = m.facts(tx).Add(ctx, person, f); err != nil {
		return 0, err
	}
	if err := m.documents(tx).Put(ctx, person, document(f)); err != nil {
		return 0, fmt.Errorf("index a fact: %w", err)
	}
	return f.ID, nil
}

// setState sets the state of the fact id and the fact that replaced it, and its document in step.
func (m *memory) setState(ctx context.Context, tx store.Tx, person, id int64, state records.State, replacedBy int64) error {
	if err := m.facts(tx).SetState(ctx, person, id, state, replacedBy); err != nil {
		return err
	}
	if err := m.documents(tx).SetLive(ctx, person, id, state.Live(), state); err != nil {
		return fmt.Errorf("index the state of a fact: %w", err)
	}
	return nil
}
