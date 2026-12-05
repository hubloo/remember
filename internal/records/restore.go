package records

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/store"
)

// none is the place of no record in a restore.
const none = -1

func (d *dispatcher) Restore(ctx context.Context, person int64, rs []Restored) ([]int64, error) {
	if len(rs) > RestoreLimit {
		return nil, fmt.Errorf("%w: a restore writes %d records at most, not %d", ErrTooMany, RestoreLimit, len(rs))
	}
	replacers, err := replacersOf(rs)
	if err != nil {
		return nil, err
	}
	order, err := writeOrder(replacers)
	if err != nil {
		return nil, err
	}
	ids := make([]int64, len(rs))
	if len(rs) == 0 {
		return ids, nil
	}
	err = d.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		keepers := make(map[store.Kind]Keeper)
		for _, i := range order {
			r := rs[i]
			keeper, ok := keepers[r.Kind]
			if !ok {
				var err error
				if keeper, err = d.keepers.Of(tx, r.Kind); err != nil {
					return at(i, err)
				}
				keepers[r.Kind] = keeper
			}
			// Only the restore names the fact that replaced another, so that a caller never
			// points one at an id of its choice.
			r.ReplacedBy = 0
			if j := replacers[i]; j != none {
				r.ReplacedBy = ids[j]
			}
			id, err := keeper.Restore(ctx, person, r)
			if err != nil {
				return at(i, err)
			}
			ids[i] = id
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	return ids, nil
}

// replacersOf validates rs and returns, for each, the place in rs of the fact that replaced it;
// none when none did.
func replacersOf(rs []Restored) ([]int, error) {
	refs := make(map[string]int, len(rs))
	for i, r := range rs {
		if err := r.Validate(); err != nil {
			return nil, at(i, err)
		}
		if r.Ref == "" {
			continue
		}
		if j, twice := refs[r.Ref]; twice {
			return nil, at(i, fmt.Errorf("%w: its ref %q is the ref of records[%d] already", ErrInvalidRestore, r.Ref, j))
		}
		refs[r.Ref] = i
	}
	replacers := make([]int, len(rs))
	for i, r := range rs {
		replacers[i] = none
		if r.ReplacedByRef == "" {
			continue
		}
		j, ok := refs[r.ReplacedByRef]
		switch {
		case !ok:
			return nil, at(i, fmt.Errorf("%w: the ref %q of the fact that replaced it is the ref of no record of the restore",
				ErrInvalidRestore, r.ReplacedByRef))
		case rs[j].Kind != store.KindFact:
			return nil, at(i, fmt.Errorf("%w: the ref %q of the fact that replaced it is the ref of records[%d], which is no fact",
				ErrInvalidRestore, r.ReplacedByRef, j))
		}
		replacers[i] = j
	}
	return replacers, nil
}

// writeOrder returns the places of the records in the order the restore writes them: each fact
// after the fact that replaced it, whose id it keeps, and otherwise in their order. Facts that
// replace one another in a circle cannot be, and are refused.
func writeOrder(replacers []int) ([]int, error) {
	const (
		waiting = iota
		walking
		placed
	)
	states := make([]int, len(replacers))
	order := make([]int, 0, len(replacers))
	for i := range replacers {
		// The facts from i to the first one placed, each replaced by the next.
		var chain []int
		j := i
		for j != none && states[j] == waiting {
			states[j] = walking
			chain = append(chain, j)
			j = replacers[j]
		}
		if j != none && states[j] == walking {
			return nil, at(j, fmt.Errorf("%w: the facts that replaced it lead back to it", ErrInvalidRestore))
		}
		for k := len(chain) - 1; k >= 0; k-- {
			states[chain[k]] = placed
			order = append(order, chain[k])
		}
	}
	return order, nil
}

// at says which record of a restore err is about by its place in the restore, as the caller sent
// it: never by its text.
func at(i int, err error) error {
	return fmt.Errorf("records[%d]: %w", i, err)
}
