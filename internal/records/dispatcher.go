package records

import (
	"context"
	"errors"
	"fmt"

	"github.com/hubloo/remember/internal/store"
)

// dispatcher is the Records of the server: it asks store.IDs the kind of each id, and the Keeper of
// that kind its record.
type dispatcher struct {
	store   store.Store
	keepers Keepers
}

// NewRecords returns the Records that run their units of work on st and reach the records of each
// kind through keepers. It logs nothing: what fails is returned, and a record is never logged.
func NewRecords(st store.Store, keepers Keepers) Records {
	return &dispatcher{store: st, keepers: keepers}
}

func (d *dispatcher) Get(ctx context.Context, person int64, ids []int64) (Found, error) {
	if len(ids) > GetLimit {
		return Found{}, fmt.Errorf("%w: a get reads %d ids at most, not %d", ErrTooMany, GetLimit, len(ids))
	}
	ids = unique(ids)
	if len(ids) == 0 {
		return Found{}, nil
	}
	held := make(map[int64]Record, len(ids))
	err := d.store.Read(ctx, func(ctx context.Context, tx store.Tx) error {
		kinds, byKind, err := kindsOf(ctx, tx, person, ids)
		if err != nil {
			return err
		}
		for _, kind := range kinds {
			keeper, err := d.keepers.Of(tx, kind)
			if errors.Is(err, store.ErrUnknownKind) {
				// No domain keeps the kind: its ids are not found, as any other id the person
				// holds no record of.
				continue
			}
			if err != nil {
				return err
			}
			got, err := keeper.Get(ctx, person, byKind[kind])
			if err != nil {
				return fmt.Errorf("get the records of kind %q: %w", kind, err)
			}
			for _, r := range got {
				held[r.ID] = r
			}
		}
		return nil
	})
	if err != nil {
		return Found{}, err
	}
	var found Found
	for _, id := range ids {
		if r, ok := held[id]; ok {
			found.Records = append(found.Records, r)
		} else {
			found.NotFound = append(found.NotFound, id)
		}
	}
	return found, nil
}

// kindsOf returns the kinds of the ids the sequence gave the person, in the order of their first
// id, and the ids of each kind; an id it never gave the person is of none, not found.
func kindsOf(ctx context.Context, tx store.Tx, person int64, ids []int64) ([]store.Kind, map[store.Kind][]int64, error) {
	var kinds []store.Kind
	byKind := make(map[store.Kind][]int64)
	for _, id := range ids {
		kind, err := tx.IDs().Kind(ctx, person, id)
		if errors.Is(err, store.ErrIDNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("find the kind of a record: %w", err)
		}
		if _, seen := byKind[kind]; !seen {
			kinds = append(kinds, kind)
		}
		byKind[kind] = append(byKind[kind], id)
	}
	return kinds, byKind, nil
}

// unique returns ids, each at its first place.
func unique(ids []int64) []int64 {
	seen := make(map[int64]bool, len(ids))
	out := make([]int64, 0, len(ids))
	for _, id := range ids {
		if !seen[id] {
			seen[id] = true
			out = append(out, id)
		}
	}
	return out
}
