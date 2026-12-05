package records

import (
	"context"
	"fmt"

	"github.com/hubloo/remember/internal/store"
)

func (d *dispatcher) Restore(ctx context.Context, person int64, rs []Restored) ([]int64, error) {
	if len(rs) > RestoreLimit {
		return nil, fmt.Errorf("%w: a restore writes %d records at most, not %d", ErrTooMany, RestoreLimit, len(rs))
	}
	for i, r := range rs {
		if err := r.Validate(); err != nil {
			return nil, at(i, err)
		}
	}
	ids := make([]int64, len(rs))
	if len(rs) == 0 {
		return ids, nil
	}
	err := d.store.WithTx(ctx, func(ctx context.Context, tx store.Tx) error {
		keepers := make(map[store.Kind]Keeper)
		for i, r := range rs {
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

// at says which record of a restore err is about by its place in the restore, as the caller sent
// it: never by its text.
func at(i int, err error) error {
	return fmt.Errorf("records[%d]: %w", i, err)
}
