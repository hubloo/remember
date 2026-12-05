package records

import (
	"fmt"

	"github.com/hubloo/remember/internal/store"
)

// byKind is the Keepers of the server: the Keeper of each kind, as its domain gave it to Fx.
type byKind map[store.Kind]store.Repository[Keeper]

// NewKeepers returns the Keepers of all, the KindKeeper of every kind the domains gave Fx
// (KeepersGroup). Two keepers of one kind, a kind store.IDs never gives, or a KindKeeper without
// its Keeper are mistakes of the wiring of the server, which stop its start rather than a request.
func NewKeepers(all []KindKeeper) (Keepers, error) {
	keepers := make(byKind, len(all))
	for _, k := range all {
		switch _, twice := keepers[k.Kind]; {
		case !k.Kind.Known():
			return nil, fmt.Errorf("keep the records of kind %q: %w", k.Kind, store.ErrUnknownKind)
		case twice:
			return nil, fmt.Errorf("two keepers are for the records of kind %q", k.Kind)
		case k.Keeper == nil:
			return nil, fmt.Errorf("the keeper of the records of kind %q is missing", k.Kind)
		}
		keepers[k.Kind] = k.Keeper
	}
	return keepers, nil
}

func (b byKind) Of(tx store.Tx, kind store.Kind) (Keeper, error) {
	keeper, ok := b[kind]
	if !ok {
		return nil, fmt.Errorf("find the keeper of the records of kind %q: %w", kind, store.ErrUnknownKind)
	}
	return keeper(tx), nil
}
